//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/platform/postgres"
)

func testDatabaseURL(t *testing.T) string {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL must be set for integration tests")
	}

	return dsn
}

func TestNewPoolSuccess(t *testing.T) {
	pool, err := postgres.NewPool(
		context.Background(),
		testDatabaseURL(t),
		5*time.Second,
	)
	if pool != nil {
		t.Cleanup(pool.Close)
	}
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	if pool == nil {
		t.Fatal("pool: got nil, want non-nil")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("returned pool is not usable: %v", err)
	}
}

func TestNewPoolCanceledContext(t *testing.T) {
	dsn := testDatabaseURL(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	pool, err := postgres.NewPool(ctx, dsn, 5*time.Second)
	if pool != nil {
		pool.Close()
		t.Error("pool: got non-nil, want nil")
	}
	if !errors.Is(err, postgres.ErrPing) {
		t.Errorf("error: got %v, want %v", err, postgres.ErrPing)
	}
}
