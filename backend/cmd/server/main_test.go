package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/health"
)

type testServer struct {
	url    string
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func startTestServer(t *testing.T, h *health.Health, handler http.Handler, drain, timeout time.Duration) *testServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	running := &testServer{url: "http://" + listener.Addr().String(), cancel: cancel, done: make(chan struct{})}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}

	go func() {
		running.err = serveHTTP(ctx, server, listener, h, slog.New(slog.DiscardHandler), drain, timeout)
		close(running.done)
	}()

	t.Cleanup(func() {
		cancel()
		await(t, running.done)
	})
	return running
}

func await(t *testing.T, done <-chan struct{}) {
	t.Helper()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("server or handler did not finish")
	}
}

func testHealth(t *testing.T) *health.Health {
	t.Helper()

	h, err := health.New(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func assertHTTPStatus(t *testing.T, url string, want int) {
	t.Helper()

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}

	defer resp.Body.Close()
	if resp.StatusCode != want {
		t.Errorf("GET %s: got %d, want %d", url, resp.StatusCode, want)
	}
}

func TestServeHTTPDrainsBeforeShutdown(t *testing.T) {
	h := testHealth(t)
	entered, release := make(chan struct{}), make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", h.Ready)
	mux.HandleFunc("GET /livez", h.Live)
	mux.HandleFunc("GET /work", func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
			w.WriteHeader(http.StatusAccepted)
		case <-r.Context().Done():
		}
	})

	running := startTestServer(t, h, mux, time.Second, time.Second)
	assertHTTPStatus(t, running.url+"/readyz", http.StatusOK)
	requestDone := make(chan struct{})

	go func() {
		defer close(requestDone)
		assertHTTPStatus(t, running.url+"/work", http.StatusAccepted)
	}()
	await(t, entered)
	running.cancel()

	deadline := time.Now().Add(2 * time.Second)
	for {
		rec := httptest.NewRecorder()
		h.Ready(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code == http.StatusServiceUnavailable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("readiness was not cleared")
		}
		time.Sleep(time.Millisecond)
	}
	assertHTTPStatus(t, running.url+"/readyz", http.StatusServiceUnavailable)
	assertHTTPStatus(t, running.url+"/livez", http.StatusOK)
	select {
	case <-running.done:
		t.Fatal("server stopped before drain finished")
	default:
	}
	close(release)
	await(t, requestDone)
	await(t, running.done)
	if running.err != nil {
		t.Fatalf("graceful shutdown: %v", running.err)
	}
}

func TestServeHTTPTimeoutCancelsActiveRequests(t *testing.T) {
	h := testHealth(t)

	entered, canceled := make(chan struct{}), make(chan struct{})
	running := startTestServer(t, h, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}), 0, 20*time.Millisecond)

	requestDone := make(chan struct{})

	go func() {
		defer close(requestDone)
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get(running.url)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()

	await(t, entered)
	running.cancel()
	await(t, running.done)

	if !errors.Is(running.err, context.DeadlineExceeded) {
		t.Errorf("shutdown error: got %v, want deadline exceeded", running.err)
	}

	await(t, canceled)
	await(t, requestDone)
}

type failingListener struct {
	err error
}

func (l failingListener) Accept() (net.Conn, error) { return nil, l.err }
func (l failingListener) Close() error              { return nil }
func (l failingListener) Addr() net.Addr            { return &net.TCPAddr{} }

func TestServeHTTPListenerFailureSkipsDrain(t *testing.T) {
	h := testHealth(t)
	want := errors.New("accept failed")
	done := make(chan struct{})

	var got error
	go func() {
		got = serveHTTP(context.Background(), &http.Server{ReadHeaderTimeout: time.Second}, failingListener{want}, h, slog.New(slog.DiscardHandler), time.Minute, time.Second)
		close(done)
	}()

	await(t, done)
	if !errors.Is(got, want) {
		t.Fatalf("serve error: got %v, want %v", got, want)
	}
	rec := httptest.NewRecorder()
	h.Ready(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Error("failed server is still ready")
	}
}

func TestServeHTTPClosedServerSkipsDrain(t *testing.T) {
	server := &http.Server{ReadHeaderTimeout: time.Second}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}

	h := testHealth(t)
	done := make(chan struct{})
	var got error
	go func() {
		got = serveHTTP(context.Background(), server, failingListener{errors.New("unexpected accept")}, h, slog.New(slog.DiscardHandler), time.Minute, time.Second)
		close(done)
	}()

	await(t, done)
	if got != nil {
		t.Fatalf("closed server: %v", got)
	}
	rec := httptest.NewRecorder()
	h.Ready(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Error("closed server is still ready")
	}
}
