package postgres_test

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/platform/postgres"
)

func TestNewPoolStalledHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		listener.Close()
	})

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = io.Copy(io.Discard, conn)
	}()
	started := time.Now()
	pool, err := postgres.NewPool(context.Background(), "postgres://nexus@"+listener.Addr().String()+"/nexus?sslmode=disable", 100*time.Millisecond)

	if pool != nil {
		pool.Close()
		t.Error("stalled server returned a pool")
	}
	if !errors.Is(err, postgres.ErrPing) {
		t.Errorf("error: got %v, want ErrPing", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("connection timeout was not respected: %s", elapsed)
	}

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Error("failed pool did not close the stalled connection")
	}
}

func TestNewPoolInvalidTimeout(t *testing.T) {
	for _, timeout := range []time.Duration{0, -time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			pool, err := postgres.NewPool(context.Background(), "", timeout)

			if pool != nil {
				pool.Close()
				t.Error("pool: got non-nil, want nil")
			}
			if !errors.Is(err, postgres.ErrInvalidTimeout) {
				t.Errorf("error: got %v, want %v", err, postgres.ErrInvalidTimeout)
			}
		})
	}
}

func TestNewPoolInvalidDSN(t *testing.T) {
	const (
		secret = "password_must_not_leak"
		dsn    = "postgres://nexus:" + secret + "@localhost:invalid/nexus"
	)

	pool, err := postgres.NewPool(context.Background(), dsn, time.Second)
	if pool != nil {
		pool.Close()
		t.Error("pool: got non-nil, want nil")
	}
	if !errors.Is(err, postgres.ErrCreatePool) {
		t.Fatalf("error: got %v, want %v", err, postgres.ErrCreatePool)
	}
	if strings.Contains(err.Error(), secret) ||
		strings.Contains(err.Error(), dsn) {
		t.Error("error contains database credentials")
	}
}
