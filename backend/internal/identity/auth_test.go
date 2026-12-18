package identity

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/password"
)

type authFinderFunc func(context.Context, string) (*User, error)

func (f authFinderFunc) FindByEmail(ctx context.Context, email string) (*User, error) {
	return f(ctx, email)
}

type authVerifierFunc func(string, string) (bool, error)

func (f authVerifierFunc) Verify(p, h string) (bool, error) { return f(p, h) }

type authSessionFunc func(context.Context, uint64) (*IssuedSession, error)

func (f authSessionFunc) Create(ctx context.Context, id uint64) (*IssuedSession, error) {
	return f(ctx, id)
}

func TestAuthLogin(t *testing.T) {
	dbErr := errors.New("database unavailable")
	hashErr := errors.New("invalid hash")
	issued := &IssuedSession{Token: "test-token", ExpiresAt: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)}
	for _, tc := range []struct {
		name, email, pass                   string
		findErr, verifyErr, createErr, want error
		valid, canceled                     bool
		find, verify, create                int
	}{
		{
			name:   "success",
			email:  " USER@EXAMPLE.TEST ",
			pass:   " secret ",
			valid:  true,
			find:   1,
			verify: 1,
			create: 1,
		},
		{
			name: "empty email",
			pass: " secret ",
			want: ErrInvalidCredentials,
		},
		{
			name:  "blank email",
			email: "  ",
			pass:  " secret ",
			want:  ErrInvalidCredentials,
		},
		{
			name:  "empty password",
			email: "user@example.test",
			want:  ErrInvalidCredentials,
		},
		{
			name:    "unknown user",
			email:   "user@example.test",
			pass:    " secret ",
			findErr: fmt.Errorf("find: %w", ErrUserNotFound),
			want:    ErrInvalidCredentials,
			find:    1,
		},
		{
			name:    "lookup failure",
			email:   "user@example.test",
			pass:    " secret ",
			findErr: dbErr,
			want:    dbErr,
			find:    1,
		},
		{
			name:   "incorrect password",
			email:  "user@example.test",
			pass:   " secret ",
			want:   ErrInvalidCredentials,
			find:   1,
			verify: 1,
		},
		{
			name:      "too long",
			email:     "user@example.test",
			pass:      " secret ",
			verifyErr: password.ErrPasswordTooLong,
			want:      ErrInvalidCredentials,
			find:      1,
			verify:    1,
		},
		{
			name:      "corrupt hash",
			email:     "user@example.test",
			pass:      " secret ",
			verifyErr: hashErr,
			want:      hashErr,
			find:      1,
			verify:    1,
		},
		{
			name:      "session failure",
			email:     "user@example.test",
			pass:      " secret ",
			valid:     true,
			createErr: dbErr,
			want:      dbErr,
			find:      1,
			verify:    1,
			create:    1,
		},
		{
			name:     "canceled",
			email:    "user@example.test",
			pass:     " secret ",
			canceled: true,
			want:     context.Canceled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var find, verify, create int
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			s := NewAuthService(authFinderFunc(func(got context.Context, email string) (*User, error) {
				find++
				if got != ctx || email != "user@example.test" {
					t.Error("unexpected lookup parameters")
				}
				if tc.findErr != nil {
					return nil, tc.findErr
				}
				return &User{ID: 42, PasswordHash: "hash"}, nil
			}), authVerifierFunc(func(p, h string) (bool, error) {
				verify++
				if p != tc.pass || h != "hash" {
					t.Error("unexpected verification parameters")
				}
				return tc.valid, tc.verifyErr
			}), authSessionFunc(func(got context.Context, id uint64) (*IssuedSession, error) {
				create++
				if got != ctx || id != 42 {
					t.Error("unexpected session parameters")
				}
				if tc.createErr != nil {
					return nil, tc.createErr
				}
				return issued, nil
			}))
			got, err := s.Login(ctx, LoginParams{Email: tc.email, Password: tc.pass})
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if tc.want == nil && got != issued || tc.want != nil && got != nil {
				t.Error("unexpected issued session")
			}
			if find != tc.find || verify != tc.verify || create != tc.create {
				t.Errorf("calls = %d/%d/%d, want %d/%d/%d", find, verify, create, tc.find, tc.verify, tc.create)
			}
		})
	}
}
