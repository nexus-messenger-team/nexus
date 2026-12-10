//go:build integration

package main

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/iliaatmazhitov/nexus/migrations"
)

func TestBaselineMigrationUpDown(t *testing.T) {
	dsn := os.Getenv("TEST_MIGRATIONS_DATABASE_URL")
	if dsn == "" {
		t.Fatal("TEST_MIGRATIONS_DATABASE_URL must point to a dedicated empty test database")
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("set Goose dialect: %v", err)
	}
	goose.SetBaseFS(migrations.Files)

	version, err := goose.GetDBVersionContext(ctx, db)
	if err != nil {
		t.Fatalf("read initial migration version: %v", err)
	}
	if version != 0 {
		t.Fatalf("test database must be empty; initial migration version = %d, want 0", version)
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if err := goose.DownToContext(cleanupCtx, db, ".", 0); err != nil {
			t.Errorf("roll back test migration: %v", err)
		}
	})

	if err := goose.UpToContext(ctx, db, ".", 1); err != nil {
		t.Fatalf("apply baseline migration: %v", err)
	}
	assertMigrationVersion(t, ctx, db, 1)

	if err := goose.UpToContext(ctx, db, ".", 1); err != nil {
		t.Fatalf("reapply baseline migration: %v", err)
	}
	assertMigrationVersion(t, ctx, db, 1)

	if err := goose.DownToContext(ctx, db, ".", 0); err != nil {
		t.Fatalf("roll back baseline migration: %v", err)
	}
	assertMigrationVersion(t, ctx, db, 0)
}

func assertMigrationVersion(t *testing.T, ctx context.Context, db *sql.DB, want int64) {
	t.Helper()

	got, err := goose.GetDBVersionContext(ctx, db)
	if err != nil {
		t.Fatalf("read migration version: %v", err)
	}
	if got != want {
		t.Fatalf("migration version = %d, want %d", got, want)
	}
}
