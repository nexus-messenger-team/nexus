//go:build integration

package main

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/platform/postgres"
)

func TestShutdownReleasesPostgresConnection(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")

	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL must be set for integration tests")
	}
	pool, err := postgres.NewPool(context.Background(), dsn, 5*time.Second)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}

	t.Cleanup(pool.Close)
	acquired, released := make(chan struct{}), make(chan struct{})
	running := startTestServer(t, testHealth(t), http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		defer close(released)
		conn, err := pool.Acquire(r.Context())
		if err != nil {
			t.Errorf("Acquire: %v", err)
			return
		}
		defer conn.Release()
		close(acquired)
		_, _ = conn.Exec(r.Context(), "SELECT pg_sleep(30)")
	}), 0, 20*time.Millisecond)

	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get(running.url)
		if err == nil {
			resp.Body.Close()
		}
	}()

	await(t, acquired)
	running.cancel()
	await(t, running.done)
	await(t, released)
	await(t, clientDone)
	closed := make(chan struct{})

	go func() {
		pool.Close()
		close(closed)
	}()
	await(t, closed)

	if pool.Stat().TotalConns() != 0 {
		t.Error("pool still has connections after shutdown")
	}
}
