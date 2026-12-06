//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPostgresReadinessRecoveryAndPoolShutdown(t *testing.T) {
	portReservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := portReservation.Addr().String()
	if err := portReservation.Close(); err != nil {
		t.Fatal(err)
	}

	container := postgresDocker(t, "run", "--detach",
		"--publish", address+":5432",
		"--env", "POSTGRES_PASSWORD=nexus-test",
		"postgres:16-alpine")
	t.Cleanup(func() {
		postgresDocker(t, "rm", "--force", "--volumes", container)
	})

	dsn := "postgres://postgres:nexus-test@" + address + "/postgres?sslmode=disable"
	waitForPostgresCondition(t, "PostgreSQL to accept connections", func(ctx context.Context) error {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			return err
		}
		return conn.Close(ctx)
	})

	const applicationName = "nexus-readiness-integration"
	t.Setenv("DATABASE_URL", dsn+"&application_name="+applicationName)
	t.Setenv("SHUTDOWN_DRAIN", "0s")
	t.Setenv("SHUTDOWN_TIMEOUT", "2s")

	logger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(logger) })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = run(ctx, func(context.Context, string, string) (net.Listener, error) {
			return listener, nil
		})
	}()
	t.Cleanup(func() {
		cancel()
		await(t, done)
	})

	readinessURL := "http://" + listener.Addr().String() + "/readyz"
	waitForReadiness(t, readinessURL, http.StatusOK, "")
	postgresDocker(t, "stop", container)
	waitForReadiness(t, readinessURL, http.StatusServiceUnavailable, "dependency_unavailable")

	livenessURL := "http://" + listener.Addr().String() + "/livez"
	assertHTTPStatus(t, livenessURL, http.StatusOK)

	postgresDocker(t, "start", container)
	waitForReadiness(t, readinessURL, http.StatusOK, "")

	observerCtx, stopObserver := context.WithTimeout(t.Context(), 5*time.Second)
	defer stopObserver()
	observer, err := pgx.Connect(observerCtx, dsn)
	if err != nil {
		t.Fatalf("connect PostgreSQL observer: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := observer.Close(ctx); err != nil {
			t.Errorf("close PostgreSQL observer: %v", err)
		}
	})
	const countSessions = "SELECT count(*) FROM pg_stat_activity WHERE application_name = $1"
	var sessions int
	if err := observer.QueryRow(observerCtx, countSessions, applicationName).Scan(&sessions); err != nil {
		t.Fatalf("inspect application sessions: %v", err)
	}
	if sessions == 0 {
		t.Fatal("expected an open PostgreSQL session owned by the application before shutdown")
	}

	cancel()
	await(t, done)
	if runErr != nil {
		t.Fatalf("run: %v", runErr)
	}
	waitForPostgresCondition(t, "application PostgreSQL sessions to close", func(ctx context.Context) error {
		var sessions int
		if err := observer.QueryRow(ctx, countSessions, applicationName).Scan(&sessions); err != nil {
			return err
		}
		if sessions != 0 {
			return fmt.Errorf("%d application sessions still open", sessions)
		}
		return nil
	})
}

func postgresDocker(t *testing.T, args ...string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker", args...)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	output, err := cmd.Output()
	if err != nil {
		t.Fatalf(
			"docker %s: %v\nstdout:\n%s\nstderr:\n%s",
			args[0], err, output, stderr.String(),
		)
	}

	return strings.TrimSpace(string(output))
}

func waitForReadiness(t *testing.T, url string, wantStatus int, wantCode string) {
	t.Helper()
	waitForPostgresCondition(t, fmt.Sprintf("readiness HTTP %d (%q)", wantStatus, wantCode), func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		var body struct {
			Status string `json:"status"`
			Error  struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			return err
		}
		if resp.StatusCode != wantStatus || body.Error.Code != wantCode ||
			(wantStatus == http.StatusOK && body.Status != "ready") {
			return fmt.Errorf("got HTTP %d, status %q, error code %q", resp.StatusCode, body.Status, body.Error.Code)
		}
		return nil
	})
}

func waitForPostgresCondition(t *testing.T, description string, check func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		attemptCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := check(attemptCtx)
		cancel()
		if err == nil {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v (last error: %v)", description, ctx.Err(), err)
		case <-ticker.C:
		}
	}
}
