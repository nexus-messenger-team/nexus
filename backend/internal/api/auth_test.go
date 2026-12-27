package api_test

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
	"time"

	"github.com/iliaatmazhitov/nexus/internal/api"
	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type loginFunc func(context.Context, identity.LoginParams) (*identity.IssuedSession, error)

func (f loginFunc) Login(ctx context.Context, p identity.LoginParams) (*identity.IssuedSession, error) {
	return f(ctx, p)
}

type logoutFunc func(context.Context, string) error

func (f logoutFunc) Revoke(ctx context.Context, token string) error { return f(ctx, token) }

func unusedLogin(t *testing.T) loginFunc {
	t.Helper()
	return func(context.Context, identity.LoginParams) (*identity.IssuedSession, error) {
		t.Error("unexpected login")
		return nil, errors.New("unexpected login")
	}
}

func unusedLogout(t *testing.T) logoutFunc {
	t.Helper()
	return func(context.Context, string) error {
		t.Error("unexpected logout")
		return errors.New("unexpected logout")
	}
}

func TestNewRouterRequiresAuth(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{
			name: "login",
			want: api.ErrLoginRequired,
		},
		{
			name: "logout",
			want: api.ErrLogoutRequired,
		},
		{
			name: "profile",
			want: api.ErrProfileRequired,
		},
		{
			name: "session",
			want: api.ErrSessionRequired,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := api.Dependencies{
				Health:       newTestHealth(t),
				Logger:       slog.New(slog.DiscardHandler),
				Registration: unusedRegistration(t),
				Login:        unusedLogin(t),
				Logout:       unusedLogout(t),
				Profile:      unusedProfile(t),
				Session:      unusedSession(t),
			}
			switch tc.name {
			case "login":
				d.Login = nil
			case "logout":
				d.Logout = nil
			case "profile":
				d.Profile = nil
			case "session":
				d.Session = nil
			}
			h, err := api.NewRouter(d)
			if h != nil || !errors.Is(err, tc.want) {
				t.Fatalf("NewRouter: got handler %v and error %v, want %v", h != nil, err, tc.want)
			}
		})
	}
}

func TestLoginHTTP(t *testing.T) {
	const body = `{"email":" USER@example.test ","password":" secret-password "}`
	const token = "private-session-token"
	const privateCause = "private storage failure"
	expiry := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, body string
		serviceErr error
		status     int
		code       string
		calls      int
		params     *identity.LoginParams
	}{
		{
			name:       "success",
			body:       body,
			serviceErr: nil,
			status:     200,
			code:       "",
			calls:      1,
		},
		{
			name:       "wrong credentials",
			body:       body,
			serviceErr: identity.ErrInvalidCredentials,
			status:     401,
			code:       "unauthenticated",
			calls:      1,
		},
		{
			name:       "internal",
			body:       body,
			serviceErr: errors.New(privateCause),
			status:     500,
			code:       "internal",
			calls:      1,
		},
		{
			name:       "empty",
			body:       "",
			serviceErr: nil,
			status:     400,
			code:       "invalid_request",
			calls:      0,
		},
		{
			name:       "malformed",
			body:       "{",
			serviceErr: nil,
			status:     400,
			code:       "invalid_request",
			calls:      0,
		},
		{
			name:       "oversized",
			body:       body + strings.Repeat(" ", 16<<10),
			serviceErr: nil,
			status:     400,
			code:       "invalid_request",
			calls:      0,
		},
		{
			name:       "second object",
			body:       body + "{}",
			serviceErr: nil,
			status:     400,
			code:       "invalid_request",
			calls:      0,
		},
		{
			name:       "wrong type",
			body:       `{"email":42}`,
			serviceErr: nil,
			status:     400,
			code:       "invalid_request",
			calls:      0,
		},
		{
			name:       "unknown field",
			body:       strings.TrimSuffix(body, "}") + `,"role":"admin"}`,
			serviceErr: nil,
			status:     400,
			code:       "invalid_request",
			calls:      0,
		},
		{
			name:   "null body",
			body:   `null`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "null email",
			body:   `{"email":null,"password":"secret"}`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "null password",
			body:   `{"email":"user@example.test","password":null}`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "both null",
			body:   `{"email":null,"password":null}`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "array body",
			body:   `[]`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "string body",
			body:   `"login"`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "boolean password",
			body:   `{"email":"user@example.test","password":true}`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "object email",
			body:   `{"email":{},"password":"secret"}`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "array password",
			body:   `{"email":"user@example.test","password":[]}`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "null before valid email",
			body:   `{"email":null,"email":"user@example.test","password":"secret"}`,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:       "missing email",
			body:       `{"password":"secret"}`,
			serviceErr: identity.ErrInvalidCredentials,
			status:     401,
			code:       "unauthenticated",
			calls:      1,
			params:     &identity.LoginParams{Password: "secret"},
		},
		{
			name:       "missing password",
			body:       `{"email":"user@example.test"}`,
			serviceErr: identity.ErrInvalidCredentials,
			status:     401,
			code:       "unauthenticated",
			calls:      1,
			params:     &identity.LoginParams{Email: "user@example.test"},
		},
		{
			name:       "empty email",
			body:       `{"email":"","password":"secret"}`,
			serviceErr: identity.ErrInvalidCredentials,
			status:     401,
			code:       "unauthenticated",
			calls:      1,
			params:     &identity.LoginParams{Password: "secret"},
		},
		{
			name:       "empty password",
			body:       `{"email":"user@example.test","password":""}`,
			serviceErr: identity.ErrInvalidCredentials,
			status:     401,
			code:       "unauthenticated",
			calls:      1,
			params:     &identity.LoginParams{Email: "user@example.test"},
		},
		{
			name:       "empty object",
			body:       `{}`,
			serviceErr: identity.ErrInvalidCredentials,
			status:     401,
			code:       "unauthenticated",
			calls:      1,
			params:     &identity.LoginParams{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			calls := 0
			service := loginFunc(func(_ context.Context, p identity.LoginParams) (*identity.IssuedSession, error) {
				calls++
				wantParams := identity.LoginParams{Email: " USER@example.test ", Password: " secret-password "}
				if tc.params != nil {
					wantParams = *tc.params
				}
				if p != wantParams {
					t.Error("login fields changed")
				}
				if tc.serviceErr != nil {
					return nil, fmt.Errorf("login: %w", tc.serviceErr)
				}
				return &identity.IssuedSession{Token: token, ExpiresAt: expiry}, nil
			})
			router, err := api.NewRouter(api.Dependencies{
				Health:       newTestHealth(t),
				Logger:       slog.New(slog.NewJSONHandler(&logs, nil)),
				Registration: unusedRegistration(t),
				Login:        service,
				Logout:       unusedLogout(t),
				Profile:      unusedProfile(t),
				Session:      unusedSession(t),
			})
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(tc.body)))
			if rec.Code != tc.status || calls != tc.calls {
				t.Fatalf("status/calls = %d/%d, want %d/%d", rec.Code, calls, tc.status, tc.calls)
			}
			if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), "secret-password") || strings.Contains(logs.String(), privateCause) {
				t.Error("secret in logs")
			}
			if tc.status == 200 {
				var got map[string]string
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if len(got) != 3 || got["access_token"] != token || got["token_type"] != "Bearer" || got["expires_at"] != expiry.Format(time.RFC3339) {
					t.Error("invalid token response")
				}
				if rec.Header().Get("Cache-Control") != "no-store" {
					t.Error("token response must not be cached")
				}
			} else {
				assertAuthError(t, rec, tc.code)
				if strings.Contains(rec.Body.String(), privateCause) || strings.Contains(rec.Body.String(), "secret-password") {
					t.Error("secret in error response")
				}
			}
		})
	}
}

func assertAuthError(t *testing.T, rec *httptest.ResponseRecorder, code string) {
	t.Helper()
	var got struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error.Code != code || got.Error.Message == "" {
		t.Errorf("unexpected error code/message: %q", got.Error.Code)
	}
	if code == "internal" && got.Error.Message != "internal error" {
		t.Error("unsafe internal error")
	}
}

func TestLogoutHTTP(t *testing.T) {
	const token = "private-session-token"
	for _, tc := range []struct {
		name, header, body string
		err                error
		status             int
		code               string
		calls              int
	}{
		{
			name:   "success",
			header: "Bearer " + token,
			body:   "",
			err:    nil,
			status: 204,
			code:   "",
			calls:  1,
		},
		{
			name:   "case insensitive",
			header: "bEaReR " + token,
			body:   "",
			err:    nil,
			status: 204,
			code:   "",
			calls:  1,
		},
		{
			name:   "missing",
			header: "",
			body:   "",
			err:    nil,
			status: 401,
			code:   "unauthenticated",
			calls:  0,
		},
		{
			name:   "wrong scheme",
			header: "Basic " + token,
			body:   "",
			err:    nil,
			status: 401,
			code:   "unauthenticated",
			calls:  0,
		},
		{
			name:   "missing token",
			header: "Bearer",
			body:   "",
			err:    nil,
			status: 401,
			code:   "unauthenticated",
			calls:  0,
		},
		{
			name:   "extra token",
			header: "Bearer " + token + " extra",
			body:   "",
			err:    nil,
			status: 401,
			code:   "unauthenticated",
			calls:  0,
		},
		{
			name:   "nonempty body",
			header: "Bearer " + token,
			body:   "{}",
			err:    nil,
			status: 400,
			code:   "invalid_request",
			calls:  0,
		},
		{
			name:   "revoked",
			header: "Bearer " + token,
			body:   "",
			err:    identity.ErrSessionNotFound,
			status: 401,
			code:   "unauthenticated",
			calls:  1,
		},
		{
			name:   "internal",
			header: "Bearer " + token,
			body:   "",
			err:    errors.New("private storage failure"),
			status: 500,
			code:   "internal",
			calls:  1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			calls := 0
			service := logoutFunc(func(_ context.Context, got string) error {
				calls++
				if got != token {
					t.Error("unexpected token")
				}
				return tc.err
			})
			router, err := api.NewRouter(api.Dependencies{
				Health:       newTestHealth(t),
				Logger:       slog.New(slog.NewJSONHandler(&logs, nil)),
				Registration: unusedRegistration(t),
				Login:        unusedLogin(t),
				Logout:       service,
				Profile:      unusedProfile(t),
				Session:      unusedSession(t),
			})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/logout", strings.NewReader(tc.body))
			req.Header.Set("Authorization", tc.header)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status || calls != tc.calls {
				t.Fatalf("status/calls = %d/%d, want %d/%d", rec.Code, calls, tc.status, tc.calls)
			}
			if strings.Contains(logs.String(), token) || strings.Contains(rec.Body.String(), token) || strings.Contains(logs.String(), "private storage failure") {
				t.Error("secret leaked")
			}
			if tc.status == 204 {
				if rec.Body.Len() != 0 {
					t.Error("logout body must be empty")
				}
			} else {
				assertAuthError(t, rec, tc.code)
			}
			if tc.status == 401 && rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("missing Bearer challenge")
			}
		})
	}
}
