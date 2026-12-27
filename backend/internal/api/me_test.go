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
	"reflect"
	"strings"
	"testing"

	"github.com/iliaatmazhitov/nexus/internal/api"
	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type profileFunc func(context.Context, uint64) (*identity.Profile, error)

func (f profileFunc) GetProfile(ctx context.Context, id uint64) (*identity.Profile, error) {
	return f(ctx, id)
}

type resolverFunc func(context.Context, string) (*identity.Session, error)

func (f resolverFunc) FindActive(ctx context.Context, token string) (*identity.Session, error) {
	return f(ctx, token)
}

func unusedProfile(t *testing.T) profileFunc {
	t.Helper()
	return func(context.Context, uint64) (*identity.Profile, error) {
		t.Error("unexpected profile lookup")
		return nil, errors.New("unexpected profile lookup")
	}
}

func unusedSession(t *testing.T) resolverFunc {
	t.Helper()
	return func(context.Context, string) (*identity.Session, error) {
		t.Error("unexpected session lookup")
		return nil, errors.New("unexpected session lookup")
	}
}

func TestMeHTTP(t *testing.T) {
	const token = "private-profile-token"
	const privateCause = "private profile storage failure"
	for _, tc := range []struct {
		name         string
		header       string
		sessionErr   error
		profileErr   error
		status       int
		code         string
		sessionCalls int
		profileCalls int
	}{
		{
			name:         "success",
			header:       "Bearer " + token,
			status:       http.StatusOK,
			sessionCalls: 1,
			profileCalls: 1,
		},
		{
			name:   "missing token",
			status: http.StatusUnauthorized,
			code:   "unauthenticated",
		},
		{
			name:         "invalid session",
			header:       "Bearer " + token,
			sessionErr:   identity.ErrSessionNotFound,
			status:       http.StatusUnauthorized,
			code:         "unauthenticated",
			sessionCalls: 1,
		},
		{
			name:         "session storage failure",
			header:       "Bearer " + token,
			sessionErr:   errors.New(privateCause),
			status:       http.StatusInternalServerError,
			code:         "internal",
			sessionCalls: 1,
		},
		{
			name:         "user removed after session lookup",
			header:       "Bearer " + token,
			profileErr:   fmt.Errorf("find profile: %w", identity.ErrUserNotFound),
			status:       http.StatusUnauthorized,
			code:         "unauthenticated",
			sessionCalls: 1,
			profileCalls: 1,
		},
		{
			name:         "profile storage failure",
			header:       "Bearer " + token,
			profileErr:   errors.New(privateCause),
			status:       http.StatusInternalServerError,
			code:         "internal",
			sessionCalls: 1,
			profileCalls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			sessionCalls, profileCalls := 0, 0
			resolver := resolverFunc(func(_ context.Context, got string) (*identity.Session, error) {
				sessionCalls++
				if got != token {
					t.Error("unexpected token")
				}
				if tc.sessionErr != nil {
					return nil, tc.sessionErr
				}
				return &identity.Session{ID: 7, UserID: 101}, nil
			})
			profile := profileFunc(func(_ context.Context, id uint64) (*identity.Profile, error) {
				profileCalls++
				if id != 101 {
					t.Errorf("profile user ID = %d, want 101", id)
				}
				if tc.profileErr != nil {
					return nil, tc.profileErr
				}
				return &identity.Profile{
					ID:        101,
					FirstName: "Марина",
					LastName:  "Орлова",
					Email:     "marina@example.test",
					Username:  "m.orlova",
				}, nil
			})
			router, err := api.NewRouter(api.Dependencies{
				Health:       newTestHealth(t),
				Logger:       slog.New(slog.NewJSONHandler(&logs, nil)),
				Registration: unusedRegistration(t),
				Login:        unusedLogin(t),
				Logout:       unusedLogout(t),
				Profile:      profile,
				Session:      resolver,
			})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/me?user_id=202", nil)
			req.Header.Set("X-User-ID", "202")
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status || sessionCalls != tc.sessionCalls || profileCalls != tc.profileCalls {
				t.Fatalf("status/session/profile calls = %d/%d/%d, want %d/%d/%d",
					rec.Code, sessionCalls, profileCalls, tc.status, tc.sessionCalls, tc.profileCalls)
			}
			if rec.Header().Get("Content-Type") != "application/json" {
				t.Error("expected JSON response")
			}
			challenge := ""
			if tc.status == http.StatusUnauthorized {
				challenge = "Bearer"
			}
			if rec.Header().Get("WWW-Authenticate") != challenge {
				t.Error("unexpected authentication challenge")
			}
			if tc.status == http.StatusOK {
				want := map[string]string{
					"id":         "101",
					"first_name": "Марина",
					"last_name":  "Орлова",
					"email":      "marina@example.test",
					"username":   "m.orlova",
				}
				var got map[string]string
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("profile response = %v, want %v", got, want)
				}
			} else {
				assertAuthError(t, rec, tc.code)
			}
			for _, output := range []string{logs.String(), rec.Body.String()} {
				if strings.Contains(output, token) || strings.Contains(output, privateCause) {
					t.Error("private data leaked")
				}
			}
			var entry struct {
				Status    int    `json:"status"`
				Level     string `json:"level"`
				Route     string `json:"route"`
				ErrorCode string `json:"error_code"`
				Error     string `json:"error"`
			}
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatal(err)
			}
			level := "INFO"
			if tc.status == http.StatusInternalServerError {
				level = "ERROR"
				if entry.Error == "" {
					t.Error("missing safe diagnostic")
				}
			}
			if entry.Status != tc.status || entry.Level != level || entry.Route != "/api/v1/me" || entry.ErrorCode != tc.code {
				t.Errorf("unexpected access log: %+v", entry)
			}
		})
	}
}
