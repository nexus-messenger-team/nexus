package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/iliaatmazhitov/nexus/internal/api"
	"github.com/iliaatmazhitov/nexus/internal/config"
	"github.com/iliaatmazhitov/nexus/internal/health"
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

	h := health.New()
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

	g, gctx := errgroup.WithContext(ctx)

	// Задача: сервер
	g.Go(func() error {
		h.SetReady(true)
		logger.Info("server started", "addr", server.Addr)
		err := server.ListenAndServe()
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("listen: %w", err)
		}

		return nil
	})

	// Задача: остановка
	g.Go(func() error {
		<-gctx.Done()
		h.SetReady(false)
		logger.Info("not ready, draining", "drain", cfg.ShutdownDrain)
		time.Sleep(cfg.ShutdownDrain)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		logger.Info("shutting down")
		err := server.Shutdown(shutdownCtx)
		if err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		return err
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
