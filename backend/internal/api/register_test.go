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

type registrationFunc func(context.Context, identity.RegisterParams) (*identity.User, error)

func (f registrationFunc) RegisterUser(ctx context.Context, p identity.RegisterParams) (*identity.User, error) {
	return f(ctx, p)
}

func unusedRegistration(t *testing.T) registrationFunc {
	t.Helper()
	return func(context.Context, identity.RegisterParams) (*identity.User, error) {
		t.Error("unexpected registration call")
		return nil, errors.New("unexpected registration call")
	}
}

const validRegistration = `{"first_name":" Марина ","last_name":"Орлова","email":" Marina@EXAMPLE.test ","password":" example-password "}`

func TestRegisterHTTP(t *testing.T) {
	const (
		missingPassword = `{"first_name":" Марина ","last_name":"Орлова","email":" Marina@EXAMPLE.test "}`
		secretHash      = "private-password-hash"
		dbError         = "private database failure"
		safeLogError    = "registration: failed to create user"
	)
	tests := []struct {
		name      string
		body      string
		err       error
		want      int
		code      string
		wantCalls int
	}{
		{name: "created", body: validRegistration, want: 201, wantCalls: 1},
		{name: "malformed JSON", body: "{", want: 400, code: "invalid_request"},
		{name: "empty body", want: 400, code: "invalid_request"},
		{name: "oversized body", body: validRegistration + strings.Repeat(" ", 16<<10), want: 400, code: "invalid_request"},
		{name: "second JSON object", body: validRegistration + "{}", want: 400, code: "invalid_request"},
		{name: "wrong field type", body: `{"first_name":42}`, want: 400, code: "invalid_request"},
		{name: "unknown field", body: strings.TrimSuffix(validRegistration, "}") + `,"role":"admin"}`, want: 400, code: "invalid_request"},
		{name: "missing password", body: missingPassword, err: identity.ErrInvalidRegistration, want: 400, code: "invalid_request", wantCalls: 1},
		{name: "duplicate email", body: validRegistration, err: identity.ErrEmailTaken, want: 409, code: "email_taken", wantCalls: 1},
		{name: "exhausted usernames", body: validRegistration, err: identity.ErrUsernameCandidatesExhausted, want: 409, code: "username_taken", wantCalls: 1},
		{name: "internal error", body: validRegistration, err: errors.New(dbError), want: 500, code: "internal", wantCalls: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			service := registrationFunc(func(_ context.Context, p identity.RegisterParams) (*identity.User, error) {
				calls++
				wantParams := identity.RegisterParams{
					FirstName: " Марина ",
					LastName:  "Орлова",
					Email:     " Marina@EXAMPLE.test ",
					Password:  " example-password ",
				}
				if tc.body == missingPassword {
					wantParams.Password = ""
				}
				if p != wantParams {
					t.Error("HTTP handler changed registration fields before calling the service")
				}
				if tc.err != nil {
					return nil, fmt.Errorf("registration failed: %w", tc.err)
				}
				return &identity.User{
					ID: 101, FirstName: "Марина", LastName: "Орлова",
					Email: "marina@example.test", Username: "m.orlova", PasswordHash: secretHash,
				}, nil
			})
			var logs bytes.Buffer
			r, err := api.NewRouter(api.Dependencies{
				Health:       newTestHealth(t),
				Logger:       slog.New(slog.NewJSONHandler(&logs, nil)),
				Registration: service,
				Login:        unusedLogin(t),
				Logout:       unusedLogout(t),
				Profile:      unusedProfile(t),
				Session:      unusedSession(t),
			})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/register", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != tc.want {
				t.Errorf("status: got %d, want %d", rec.Code, tc.want)
			}
			if calls != tc.wantCalls {
				t.Errorf("service calls: got %d, want %d", calls, tc.wantCalls)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("content type: got %q, want application/json", got)
			}
			for _, secret := range []string{"example-password", secretHash, dbError} {
				if strings.Contains(rec.Body.String(), secret) || strings.Contains(logs.String(), secret) {
					t.Error("registration exposed a secret in the response or access log")
				}
			}

			var entry map[string]any
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatal("decode registration access log:", err)
			}
			if cause, exists := entry["error"]; tc.want == http.StatusInternalServerError {
				if cause != safeLogError || entry["error_code"] != tc.code {
					t.Errorf("access log: got error %q and code %q, want %q and %q", cause, entry["error_code"], safeLogError, tc.code)
				}
			} else if exists {
				t.Error("access log unexpectedly contains an error cause")
			}

			if tc.code == "" {
				var got map[string]string
				want := map[string]string{
					"id": "101", "first_name": "Марина", "last_name": "Орлова",
					"email": "marina@example.test", "username": "m.orlova",
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatal("decode registration response:", err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Error("expected exactly the documented profile fields and values")
				}
				return
			}

			var body struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal("decode registration error:", err)
			}
			if body.Error.Code != tc.code || body.Error.Message == "" {
				t.Errorf("got error code %q, want %q and a nonempty message", body.Error.Code, tc.code)
			}
			if tc.want == http.StatusInternalServerError && body.Error.Message != "internal error" {
				t.Error("HTTP 500 must return the public message without the access-log cause")
			}
		})
	}
}
