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
		t.Fatal("open migration test database failed")
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error("close migration test database failed")
		}
	})

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		t.Fatal("connect to migration test database failed")
	}

	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("set Goose dialect: %v", err)
	}
	goose.SetBaseFS(migrations.Files)

	version, err := goose.GetDBVersionContext(ctx, db)
	if err != nil {
		t.Fatal("read initial migration version failed")
	}
	if version != 0 {
		t.Fatalf(
			"migration test database must have version 0; got %d",
			version,
		)
	}

	// Выполняется раньше db.Close, даже если проверка завершилась ошибкой.
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(
			context.Background(),
			10*time.Second,
		)
		defer cleanupCancel()

		if err := goose.DownToContext(cleanupCtx, db, ".", 0); err != nil {
			t.Error("roll back migration test database failed")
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

	if err := goose.UpToContext(ctx, db, ".", 1); err != nil {
		t.Fatalf("apply baseline migration after rollback: %v", err)
	}
	assertMigrationVersion(t, ctx, db, 1)
}

func assertMigrationVersion(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	want int64,
) {
	t.Helper()

	got, err := goose.GetDBVersionContext(ctx, db)
	if err != nil {
		t.Fatal("read migration version failed")
	}
	if got != want {
		t.Fatalf("migration version = %d, want %d", got, want)
	}
}
