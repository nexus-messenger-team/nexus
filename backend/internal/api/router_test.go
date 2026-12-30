package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/api"
	"github.com/iliaatmazhitov/nexus/internal/health"
	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

type unusedChats struct{ t *testing.T }

func (s unusedChats) GetOrCreateDirect(context.Context, uint64, uint64) (*messaging.DirectChat, bool, error) {
	s.t.Error("unexpected GetOrCreateDirect")
	return nil, false, errors.New("unexpected GetOrCreateDirect")
}

func (s unusedChats) ListChats(context.Context, uint64) ([]messaging.DirectChat, error) {
	s.t.Error("unexpected ListChats")
	return nil, errors.New("unexpected ListChats")
}

type unusedMessages struct{ t *testing.T }

func (s unusedMessages) SendMessage(context.Context, uint64, uint64, string) (*messaging.Message, error) {
	s.t.Error("unexpected SendMessage")
	return nil, errors.New("unexpected SendMessage")
}

func (s unusedMessages) ListMessages(context.Context, uint64, uint64, *string, int) (*messaging.MessagePage, error) {
	s.t.Error("unexpected ListMessages")
	return nil, errors.New("unexpected ListMessages")
}

func newTestDependencies(t *testing.T) api.Dependencies {
	t.Helper()
	return api.Dependencies{
		Health:       newTestHealth(t),
		Logger:       slog.New(slog.DiscardHandler),
		Registration: unusedRegistration(t),
		Login:        unusedLogin(t),
		Logout:       unusedLogout(t),
		Profile:      unusedProfile(t),
		Session:      unusedSession(t),
		Chats:        unusedChats{t},
		Messages:     unusedMessages{t},
	}
}

func newTestHealth(t *testing.T) *health.Health {
	t.Helper()

	h, err := health.New(time.Second)
	if err != nil {
		t.Fatalf("health.New: %v", err)
	}

	return h
}

type errorBody struct {
	Code string `json:"code"`
}

type errorResponse struct {
	Error errorBody `json:"error"`
}

func newTestRouter(t *testing.T) http.Handler {
	t.Helper()

	d := newTestDependencies(t)
	r, err := api.NewRouter(d)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	return r
}

func TestRouterErrors(t *testing.T) {
	tests := []struct {
		name               string
		method             string
		path               string
		expectedHTTPStatus int
		expectedErrCode    string
	}{
		{
			name:               "401 me without token",
			method:             http.MethodGet,
			path:               "/api/v1/me",
			expectedHTTPStatus: http.StatusUnauthorized,
			expectedErrCode:    "unauthenticated",
		},
		{
			name:               "404 wrong address",
			method:             http.MethodGet,
			path:               "/random",
			expectedHTTPStatus: http.StatusNotFound,
			expectedErrCode:    "not_found",
		},
		{
			name:               "404 wrong address in right route group",
			method:             http.MethodGet,
			path:               "/api/v1/addressForTest",
			expectedHTTPStatus: http.StatusNotFound,
			expectedErrCode:    "not_found",
		},
		{
			name:               "404 edge case of router settings",
			method:             http.MethodGet,
			path:               "/LIVEZ",
			expectedHTTPStatus: http.StatusNotFound,
			expectedErrCode:    "not_found",
		},
		{
			name:               "404 second edge case of router settings",
			method:             http.MethodGet,
			path:               "/livez/",
			expectedHTTPStatus: http.StatusNotFound,
			expectedErrCode:    "not_found",
		},
		{
			name:               "405 unsupported chat operation",
			method:             http.MethodDelete,
			path:               "/api/v1/chats",
			expectedHTTPStatus: http.StatusMethodNotAllowed,
			expectedErrCode:    "method_not_allowed",
		},
		{
			name:               "405 wrong method right address",
			method:             http.MethodPost,
			path:               "/livez",
			expectedHTTPStatus: http.StatusMethodNotAllowed,
			expectedErrCode:    "method_not_allowed",
		},
	}

	r := newTestRouter(t)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()

			r.ServeHTTP(rec, req)

			if rec.Code != tc.expectedHTTPStatus {
				t.Errorf("http status: got %d, want %d", rec.Code, tc.expectedHTTPStatus)
			}

			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("content-type: got %q, want %q", ct, "application/json")
			}

			var body errorResponse
			if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
				t.Fatalf("decode body: %v", err)
			}

			if body.Error.Code != tc.expectedErrCode {
				t.Errorf("error.code: got %q, want %q", body.Error.Code, tc.expectedErrCode)
			}
		})
	}
}

func TestMeSetsWWWAuthenticate(t *testing.T) {
	r := newTestRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	want := "Bearer"
	if got := rec.Header().Get("WWW-Authenticate"); got != want {
		t.Errorf("WWW-Authenticate: got %q, want %q", got, want)
	}
}

func TestRouterErrorAccessLog(t *testing.T) {
	tests := []struct {
		name      string
		method    string
		target    string
		status    int
		code      string
		wantRoute string
		wantLevel string
	}{
		{
			name:      "unauthenticated",
			method:    http.MethodGet,
			target:    "/api/v1/me",
			status:    401,
			code:      "unauthenticated",
			wantRoute: "/api/v1/me",
			wantLevel: "INFO",
		},
		{
			name:      "chat list requires session",
			method:    http.MethodGet,
			target:    "/api/v1/chats?user_id=101",
			status:    http.StatusUnauthorized,
			code:      "unauthenticated",
			wantRoute: "/api/v1/chats",
			wantLevel: "INFO",
		},
		{
			name:      "chat creation requires session",
			method:    http.MethodPost,
			target:    "/api/v1/chats",
			status:    http.StatusUnauthorized,
			code:      "unauthenticated",
			wantRoute: "/api/v1/chats",
			wantLevel: "INFO",
		},
		{
			name:      "not found",
			method:    http.MethodGet,
			target:    "/random?token=query-secret",
			status:    404,
			code:      "not_found",
			wantRoute: "UNMATCHED",
			wantLevel: "INFO",
		},
		{
			name:      "method not allowed",
			method:    http.MethodPost,
			target:    "/livez",
			status:    405,
			code:      "method_not_allowed",
			wantRoute: "UNMATCHED",
			wantLevel: "DEBUG",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			d := newTestDependencies(t)
			d.Logger = logger
			router, err := api.NewRouter(d)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.target, nil)
			req.RemoteAddr = "192.0.2.10:1234"
			req.Header.Set("X-Forwarded-For", "198.51.100.99")
			req.Header.Set("X-Real-IP", "198.51.100.98")
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Errorf("http status: got %d, want %d", rec.Code, tc.status)
			}
			var body errorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if body.Error.Code != tc.code {
				t.Errorf("response error.code: got %q, want %q", body.Error.Code, tc.code)
			}
			var entry map[string]any
			if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
				t.Fatalf("decode log: %v (raw: %s)", err, buf.String())
			}
			for key, want := range map[string]any{
				"status": float64(tc.status), "error_code": body.Error.Code,
				"path": req.URL.Path, "route": tc.wantRoute, "level": tc.wantLevel,
				"bytes":     float64(rec.Body.Len()),
				"client_ip": "192.0.2.10",
			} {
				if entry[key] != want {
					t.Errorf("%s: got %v, want %v", key, entry[key], want)
				}
			}
			if id, ok := entry["request_id"].(string); !ok || id == "" {
				t.Errorf("request_id: got %v, want non-empty string", entry["request_id"])
			}
			if reason, ok := entry["error"]; ok {
				t.Errorf("error must be absent without internal cause: got %v", reason)
			}
			if bytes.Contains(buf.Bytes(), []byte("query-secret")) {
				t.Error("query secret appeared in log")
			}
		})
	}
}
