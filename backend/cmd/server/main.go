package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/iliaatmazhitov/nexus/internal/api"
	"github.com/iliaatmazhitov/nexus/internal/config"
	"github.com/iliaatmazhitov/nexus/internal/health"
	"github.com/iliaatmazhitov/nexus/internal/identity"
	postgres2 "github.com/iliaatmazhitov/nexus/internal/identity/postgres"
	"github.com/iliaatmazhitov/nexus/internal/messaging"
	messagingpg "github.com/iliaatmazhitov/nexus/internal/messaging/postgres"
	"github.com/iliaatmazhitov/nexus/internal/password"
	"github.com/iliaatmazhitov/nexus/internal/platform/postgres"
)

var version = "dev"

// Запуск сервиса
func run(ctx context.Context, listen func(context.Context, string, string) (net.Listener, error)) error {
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

	poolRepository := postgres2.NewPoolRepository(pool)
	// TODO: обсудить DefaultCost
	hasher, err := password.NewHasher(bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("create password hasher: %w", err)
	}
	regService := identity.NewRegistrationService(poolRepository, hasher)

	h, err := health.New(time.Second, health.Check{
		Name: "postgres",
		Run:  pool.Ping,
	})
	if err != nil {
		return fmt.Errorf("create health checks: %w", err)
	}

	sessionRepo := postgres2.NewSessionRepository(pool)
	sessionService := identity.NewSessionService(sessionRepo, nil)
	authService := identity.NewAuthService(poolRepository, hasher, sessionService)
	profileService := identity.NewProfileService(poolRepository)
	chatRepo := messagingpg.NewChatRepository(pool)
	chatService := messaging.NewChatService(chatRepo, newPeerAdapter(profileService))
	messageRepo := messagingpg.NewMessageRepository(pool)
	messageService := messaging.NewMessageService(messageRepo, chatRepo)

	router, err := api.NewRouter(api.Dependencies{
		Health:       h,
		Logger:       logger,
		Registration: regService,
		Login:        authService,
		Logout:       sessionService,
		Profile:      profileService,
		Session:      sessionService,
		Chats:        chatService,
		Messages:     messageService,
	})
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

	listener, err := listen(ctx, "tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	return serveHTTP(ctx, server, listener, h, logger, cfg.ShutdownDrain, cfg.ShutdownTimeout)
}

func main() {
	ctx := context.Background()

	if err := run(ctx, (&net.ListenConfig{}).Listen); err != nil {
		slog.Error("service failed", "err", err)
		os.Exit(1)
	}
}
