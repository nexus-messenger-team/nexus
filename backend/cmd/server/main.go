package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/api"
	"github.com/iliaatmazhitov/nexus/internal/config"
	"github.com/iliaatmazhitov/nexus/internal/health"
	"github.com/iliaatmazhitov/nexus/internal/platform/postgres"
)

var version = "dev"

// Запуск сервиса
func run(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	env := cfg.AppEnv

	var handler slog.Handler
	var level slog.Level

	err = level.UnmarshalText([]byte(cfg.LogLevel))
	if err != nil {
		return fmt.Errorf("parse LOG_LEVEL: %w", err)
	}

	if cfg.LogFormat == "text" {
		handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	} else {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	}

	logger := slog.New(handler).With("service", "nexus", "env", env, "version", version)
	slog.SetDefault(logger)

	pool, err := postgres.NewPool(ctx, cfg.DatabaseURL, 5*time.Second)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	h, err := health.New(time.Second, health.Check{
		Name: "postgres",
		Run:  pool.Ping,
	})
	if err != nil {
		return fmt.Errorf("create health checks: %w", err)
	}
	router, err := api.NewRouter(api.Dependencies{Health: h, Logger: logger})
	if err != nil {
		return fmt.Errorf("build router: %w", err)
	}

	// TODO: проанализировать таймауты, продумать более точные значения
	// Пока так:
	// * ReadHeaderTimeout - 5 секунд, в целом заголовки проходят достаточно быстро, 5 секунд возможно даже излишне много
	// * IdleTimeout - 60 секунд, компромисс между переиспользованием соединений и тем, что каждое открытое соединение
	//   занимает память и файловый дескриптор. Чутка подумал за будущий балансировщик, пока 60 вроде норм, но возможно увеличим.
	// ReadTimeout, WriteTimeout не ставлю, потому что ReadTimeout может поломать загрузку файлов, которая у нас будет
	// в будущем, а WriteTimeout может поломать WebSocket
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,  // защита от Slowloris
		IdleTimeout:       60 * time.Second, // не держим простаивающие соединения вечно
		Addr:              ":8080",
		Handler:           router,
	}

	// Сначала занимаем порт: ошибка bind не должна объявлять сервис готовым
	// или запускать ожидание drain.
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	return serveHTTP(ctx, server, listener, h, logger, cfg.ShutdownDrain, cfg.ShutdownTimeout)
}

// serveHTTP владеет listener. Пул закрывается вызывающим run после остановки HTTP.
func serveHTTP(ctx context.Context, server *http.Server, listener net.Listener, h *health.Health, logger *slog.Logger, drain, timeout time.Duration) error {
	defer listener.Close()
	defer h.SetReady(false)
	// Shutdown по таймауту оставляет активные соединения открытыми.
	// Close отменяет контексты запросов, позволяя им освободить соединения БД.
	defer server.Close()
	if err := ctx.Err(); err != nil {
		return err
	}

	h.SetReady(true)
	logger.Info("server started", "addr", listener.Addr().String())
	served := make(chan error, 1)

	go func() {
		served <- server.Serve(listener)
	}()

	select {
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	h.SetReady(false)
	logger.Info("not ready, draining", "drain", drain)
	time.Sleep(drain)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	logger.Info("shutting down")
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}

	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	logger.Info("stopped")
	return nil
}

func main() {
	ctx := context.Background()

	if err := run(ctx); err != nil {
		slog.Error("service failed", "err", err)
		os.Exit(1)
	}
}
