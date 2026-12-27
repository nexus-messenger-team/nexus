package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type sessionResolverFunc func(context.Context, string) (*identity.Session, error)

func (f sessionResolverFunc) FindActive(ctx context.Context, token string) (*identity.Session, error) {
	return f(ctx, token)
}

func TestRequireSession(t *testing.T) {
	const token = "Test-Token_AbC"
	const secret = "private database error " + token
	valid := []string{"Bearer " + token}

	for _, tc := range []struct {
		name    string
		headers []string
		err     error
		status  int
		calls   int
	}{
		{
			name:   "missing header",
			status: 401,
		},
		{
			name:    "empty header",
			headers: []string{""},
			status:  401,
		},
		{
			name:    "wrong scheme",
			headers: []string{"Basic " + token},
			status:  401,
		},
		{
			name:    "missing token",
			headers: []string{"Bearer"},
			status:  401,
		},
		{
			name:    "extra token",
			headers: []string{"Bearer " + token + " extra"},
			status:  401,
		},
		{
			name:    "duplicate headers",
			headers: []string{valid[0], valid[0]},
			status:  401,
		},
		{
			name:    "combined headers",
			headers: []string{valid[0] + ", " + valid[0]},
			status:  401,
		},
		{
			name:    "unknown session",
			headers: valid,
			err:     identity.ErrSessionNotFound,
			status:  401,
			calls:   1,
		},
		{
			name:    "expired session",
			headers: valid,
			err:     fmt.Errorf("expired: %w", identity.ErrSessionNotFound),
			status:  401,
			calls:   1,
		},
		{
			name:    "revoked session",
			headers: valid,
			err:     fmt.Errorf("revoked: %w", identity.ErrSessionNotFound),
			status:  401,
			calls:   1,
		},
		{
			name:    "storage failure",
			headers: valid,
			err:     errors.New(secret),
			status:  500,
			calls:   1,
		},
		{
			name:    "success",
			headers: valid,
			status:  204,
			calls:   1,
		},
		{
			name:    "case insensitive scheme",
			headers: []string{"bEaReR " + token},
			status:  204,
			calls:   1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			resolverCalls, nextCalls := 0, 0
			var requestID string
			resolver := sessionResolverFunc(func(ctx context.Context, got string) (*identity.Session, error) {
				resolverCalls++
				if got != token {
					t.Error("resolver must receive the original token without the Bearer scheme")
				}
				requestID = middleware.GetReqID(ctx)
				if requestID == "" {
					t.Error("resolver must receive the request ID")
				}
				if tc.err != nil {
					return nil, tc.err
				}
				return &identity.Session{ID: 7, UserID: 101}, nil
			})

			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalls++
				if id, ok := userIDFromContext(r.Context()); !ok || id != 101 {
					t.Errorf("next user ID = (%d, %t), want (101, true)", id, ok)
				}
				if middleware.GetReqID(r.Context()) != requestID || requestID == "" {
					t.Error("request ID lost")
				}
				w.WriteHeader(http.StatusNoContent)
			})

			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			handler := middleware.RequestID(httpx.AccessLog(logger)(requireSession(resolver)(next)))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/me?user_id=202", nil)
			for _, value := range tc.headers {
				req.Header.Add("Authorization", value)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.status || resolverCalls != tc.calls {
				t.Fatalf("status/resolver calls = %d/%d, want %d/%d", rec.Code, resolverCalls, tc.status, tc.calls)
			}
			if _, ok := userIDFromContext(req.Context()); ok {
				t.Error("original request context must not be modified")
			}

			wantNext, wantCode, wantMessage, wantChallenge, wantLevel := 0, "unauthenticated", "missing or invalid token", "Bearer", "INFO"
			switch tc.status {
			case http.StatusNoContent:
				wantNext, wantCode, wantMessage, wantChallenge = 1, "", "", ""
			case http.StatusInternalServerError:
				wantCode, wantMessage, wantChallenge, wantLevel = "internal", "internal error", "", "ERROR"
			}
			if nextCalls != wantNext {
				t.Errorf("next called %d times, want %d", nextCalls, wantNext)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != wantChallenge {
				t.Errorf("WWW-Authenticate = %q, want %q", got, wantChallenge)
			}

			if tc.status == http.StatusNoContent {
				if rec.Body.Len() != 0 {
					t.Error("unexpected response body")
				}
			} else {
				var response struct {
					Error httpx.ErrorBody `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if response.Error.Code != wantCode || response.Error.Message != wantMessage {
					t.Errorf("unexpected response error: %+v", response.Error)
				}
			}

			var entry struct {
				Status    int    `json:"status"`
				Level     string `json:"level"`
				ErrorCode string `json:"error_code"`
				Error     string `json:"error"`
			}
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Status != tc.status || entry.Level != wantLevel || entry.ErrorCode != wantCode {
				t.Errorf("unexpected access log: %+v", entry)
			}
			if tc.status == http.StatusInternalServerError && entry.Error == "" {
				t.Error("internal failure must have a safe diagnostic message")
			}
			for _, output := range []string{logs.String(), rec.Body.String()} {
				if strings.Contains(output, token) || strings.Contains(output, secret) {
					t.Error("secret leaked")
				}
			}
		})
	}
}
