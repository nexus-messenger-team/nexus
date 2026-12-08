package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/iliaatmazhitov/nexus/internal/config"
	"github.com/iliaatmazhitov/nexus/migrations"
)

const connectTimeout = 5 * time.Second

func parseCommand(args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New("usage: go run ./cmd/migrate <up|down|status>")
	}
	switch args[0] {
	case "up", "down", "status":
		return args[0], nil
	default:
		return "", errors.New("unknown command; use up, down, or status")
	}
}

func run(ctx context.Context, args []string) error {
	command, err := parseCommand(args)
	if err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return errors.New("invalid configuration; check DATABASE_URL")
	}

	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return errors.New("could not configure PostgreSQL connection")
	}
	defer db.Close()

	connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := db.PingContext(connectCtx); err != nil {
		return errors.New("could not connect to PostgreSQL; check DATABASE_URL and database availability")
	}

	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("could not configure migration tool: %w", err)
	}
	goose.SetBaseFS(migrations.Files)

	switch command {
	case "up":
		err = goose.UpContext(ctx, db, ".")
	case "down":
		err = goose.DownContext(ctx, db, ".")
	case "status":
		err = goose.StatusContext(ctx, db, ".")
	}
	if err != nil {
		return fmt.Errorf("migration %s failed: %w", command, err)
	}
	return nil
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
