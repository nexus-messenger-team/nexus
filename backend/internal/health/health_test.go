package health_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/health"
	"github.com/iliaatmazhitov/nexus/internal/httpx"
)

func TestNew(t *testing.T) {
	check := health.Check{
		Name: "postgres",
		Run: func(context.Context) error {
			t.Error("constructor must not execute checks")
			return nil
		},
	}

	tests := []struct {
		name    string
		timeout time.Duration
		checks  []health.Check
		wantErr error
	}{
		{
			name:    "zero timeout",
			wantErr: health.ErrInvalidTimeout,
		},
		{
			name:    "negative timeout",
			timeout: -time.Second,
			wantErr: health.ErrInvalidTimeout,
		},
		{
			name:    "empty check name",
			timeout: time.Second,
			checks:  []health.Check{{Run: check.Run}},
			wantErr: health.ErrInvalidCheck,
		},
		{
			name:    "nil check function",
			timeout: time.Second,
			checks:  []health.Check{{Name: "postgres"}},
			wantErr: health.ErrInvalidCheck,
		},
		{
			name:    "duplicate check names",
			timeout: time.Second,
			checks:  []health.Check{check, check},
			wantErr: health.ErrInvalidCheck,
		},
		{
			name:    "valid check",
			timeout: time.Second,
			checks:  []health.Check{check},
		},
		{
			name:    "no checks",
			timeout: time.Second,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, err := health.New(tc.timeout, tc.checks...)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error: got %v, want %v", err, tc.wantErr)
			}

			if tc.wantErr != nil {
				if h != nil {
					t.Error("health: got non-nil, want nil")
				}
				return
			}

			if h == nil {
				t.Fatal("health: got nil, want non-nil")
			}

			rec := requestReady(h, context.Background())
			assertReady(t, rec, "not_ready")
		})
	}
}

func TestReady(t *testing.T) {
	tests := []struct {
		name      string
		ready     bool
		checkErr  error
		wantCalls int
		wantCode  string
	}{
		{
			name:     "not ready",
			wantCode: "not_ready",
		},
		{
			name:      "dependency available",
			ready:     true,
			wantCalls: 1,
		},
		{
			name:      "dependency unavailable",
			ready:     true,
			checkErr:  errors.New("database unavailable"),
			wantCalls: 1,
			wantCode:  "dependency_unavailable",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			h := newTestHealth(t, time.Second, health.Check{
				Name: "postgres",
				Run: func(context.Context) error {
					calls++
					return tc.checkErr
				},
			})
			h.SetReady(tc.ready)

			rec := requestReady(h, context.Background())
			assertReady(t, rec, tc.wantCode)

			if calls != tc.wantCalls {
				t.Errorf("check calls: got %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}

func TestReadyCheckTimeout(t *testing.T) {
	tests := []struct {
		name      string
		returnNil bool
	}{
		{
			name: "check returns context error",
		},
		{
			name:      "check returns nil after deadline",
			returnNil: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var observedErr error

			h := newTestHealth(t, 20*time.Millisecond, health.Check{
				Name: "postgres",
				Run: func(ctx context.Context) error {
					select {
					case <-ctx.Done():
						observedErr = ctx.Err()
						if tc.returnNil {
							return nil
						}
						return observedErr
					case <-time.After(2 * time.Second):
						return errors.New("check did not receive a deadline")
					}
				},
			})
			h.SetReady(true)

			rec := requestReady(h, context.Background())
			assertReady(t, rec, "dependency_unavailable")

			if !errors.Is(observedErr, context.DeadlineExceeded) {
				t.Errorf(
					"check context error: got %v, want %v",
					observedErr,
					context.DeadlineExceeded,
				)
			}
		})
	}
}

func TestReadyCanceledRequest(t *testing.T) {
	called := false
	h := newTestHealth(t, time.Second, health.Check{
		Name: "postgres",
		Run: func(context.Context) error {
			called = true
			return nil
		},
	})
	h.SetReady(true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rec := requestReady(h, ctx)
	assertReady(t, rec, "dependency_unavailable")

	if called {
		t.Error("dependency was called after request cancellation")
	}
}

func TestReadyPropagatesRequestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var observedErr error
	h := newTestHealth(t, time.Second, health.Check{
		Name: "postgres",
		Run: func(checkCtx context.Context) error {
			cancel()

			select {
			case <-checkCtx.Done():
				observedErr = checkCtx.Err()
				return observedErr
			case <-time.After(2 * time.Second):
				return errors.New("request cancellation was not propagated")
			}
		},
	})
	h.SetReady(true)

	rec := requestReady(h, ctx)
	assertReady(t, rec, "dependency_unavailable")

	if !errors.Is(observedErr, context.Canceled) {
		t.Errorf("check context error: got %v, want %v", observedErr, context.Canceled)
	}
}

func TestReadyDrainDuringCheck(t *testing.T) {
	tests := []struct {
		name     string
		checkErr error
	}{
		{
			name: "successful check",
		},
		{
			name:     "failed check",
			checkErr: errors.New("database unavailable"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var h *health.Health
			h = newTestHealth(t, time.Second, health.Check{
				Name: "postgres",
				Run: func(context.Context) error {
					h.SetReady(false)
					return tc.checkErr
				},
			})
			h.SetReady(true)

			rec := requestReady(h, context.Background())
			assertReady(t, rec, "not_ready")
		})
	}
}

func TestReadyDrainWhileWritingBody(t *testing.T) {
	h := newTestHealth(t, time.Second)
	h.SetReady(true)

	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	rec := httptest.NewRecorder()
	w := &blockingBodyWriter{ResponseWriter: rec, started: started, release: release}
	go func() {
		defer close(done)
		h.Ready(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("response body write did not start")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("committed status: got %d, want 200", rec.Code)
	}

	drained := make(chan struct{})
	go func() {
		defer close(drained)
		h.SetReady(false)
	}()
	select {
	case <-drained:
	case <-time.After(2 * time.Second):
		t.Fatal("response body write blocked drain")
	}
	assertReady(t, requestReady(h, context.Background()), "not_ready")
	select {
	case <-done:
		t.Fatal("response finished before the body writer was released")
	default:
	}
}

type blockingBodyWriter struct {
	http.ResponseWriter
	started chan<- struct{}
	release <-chan struct{}
}

func (w *blockingBodyWriter) Write(body []byte) (int, error) {
	close(w.started)
	<-w.release
	return w.ResponseWriter.Write(body)
}

func TestReadyUsesSharedDeadline(t *testing.T) {
	var deadlines []time.Time

	run := func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Error("check context has no deadline")
		}
		deadlines = append(deadlines, deadline)
		return nil
	}

	h := newTestHealth(t, time.Second,
		health.Check{Name: "first", Run: run},
		health.Check{Name: "second", Run: run},
	)
	h.SetReady(true)

	rec := requestReady(h, context.Background())
	assertReady(t, rec, "")

	if len(deadlines) != 2 {
		t.Fatalf("checks called: got %d, want 2", len(deadlines))
	}
	if !deadlines[0].Equal(deadlines[1]) {
		t.Error("checks received different deadlines")
	}
}

func TestNewCopiesChecks(t *testing.T) {
	checks := []health.Check{
		{
			Name: "postgres",
			Run:  func(context.Context) error { return nil },
		},
	}

	h := newTestHealth(t, time.Second, checks...)

	checks[0].Run = func(context.Context) error {
		return errors.New("caller changed the original slice")
	}

	h.SetReady(true)
	rec := requestReady(h, context.Background())
	assertReady(t, rec, "")
}

func TestLiveDoesNotCheckDependencies(t *testing.T) {
	h := newTestHealth(t, time.Second, health.Check{
		Name: "postgres",
		Run: func(context.Context) error {
			t.Error("liveness must not call dependencies")
			return errors.New("database unavailable")
		},
	})

	for _, ready := range []bool{false, true} {
		h.SetReady(ready)

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/livez", nil)
		h.Live(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("status: got %d, want %d", rec.Code, http.StatusOK)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("content-type: got %q, want application/json", got)
		}

		var body struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if body.Status != "ok" {
			t.Errorf("status: got %q, want ok", body.Status)
		}
	}
}

func TestReadyDoesNotLeakDependencyError(t *testing.T) {
	const secret = "postgres://nexus:secret-password@localhost/nexus"

	h := newTestHealth(t, time.Second, health.Check{
		Name: "postgres",
		Run: func(context.Context) error {
			return errors.New(secret)
		},
	})
	h.SetReady(true)

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	handler := httpx.AccessLog(logger)(http.HandlerFunc(h.Ready))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	assertReady(t, rec, "dependency_unavailable")

	if strings.Contains(rec.Body.String(), secret) {
		t.Error("dependency secret appeared in response")
	}
	if strings.Contains(logs.String(), secret) {
		t.Error("dependency secret appeared in access log")
	}

	var entry map[string]any
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatalf("decode access log: %v", err)
	}
	if entry["error_code"] != "dependency_unavailable" {
		t.Errorf("logged error_code: got %v, want dependency_unavailable", entry["error_code"])
	}
	if entry["level"] != "DEBUG" {
		t.Errorf("logged level: got %v, want DEBUG", entry["level"])
	}
}

func TestReadyConcurrent(t *testing.T) {
	h := newTestHealth(t, time.Second, health.Check{
		Name: "postgres",
		Run:  func(context.Context) error { return nil },
	})
	h.SetReady(true)

	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			h.SetReady(i%2 == 0)
		}
	}()

	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				rec := requestReady(h, context.Background())
				if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
					t.Errorf("unexpected readiness status: %d", rec.Code)
				}
			}
		}()
	}

	wg.Wait()
}

func newTestHealth(t *testing.T, timeout time.Duration, checks ...health.Check) *health.Health {
	t.Helper()

	h, err := health.New(timeout, checks...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h
}

func requestReady(h *health.Health, ctx context.Context) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil).WithContext(ctx)
	h.Ready(rec, req)
	return rec
}

func assertReady(t *testing.T, rec *httptest.ResponseRecorder, wantCode string) {
	t.Helper()

	wantStatus := http.StatusOK
	if wantCode != "" {
		wantStatus = http.StatusServiceUnavailable
	}
	if rec.Code != wantStatus {
		t.Errorf("http status: got %d, want %d", rec.Code, wantStatus)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("content-type: got %q, want application/json", got)
	}

	var body struct {
		Status string `json:"status"`
		Error  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Error.Code != wantCode {
		t.Errorf("error.code: got %q, want %q", body.Error.Code, wantCode)
	}

	if wantCode == "" {
		if body.Status != "ready" {
			t.Errorf("status: got %q, want ready", body.Status)
		}
	} else if body.Error.Message == "" {
		t.Error("error.message is empty")
	}
}
