package identity

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

type sessionRepositoryStub struct {
	params    []SessionParams
	createErr error
}

func (r *sessionRepositoryStub) Create(_ context.Context, p SessionParams) (*Session, error) {
	if r.createErr != nil {
		return nil, r.createErr
	}
	r.params = append(r.params, p)
	return &Session{UserID: p.UserID, ExpiresAt: p.ExpiresAt}, nil
}

func (*sessionRepositoryStub) FindActive(context.Context, [sha256.Size]byte, time.Time) (*Session, error) {
	return nil, ErrSessionNotFound
}

func (*sessionRepositoryStub) Revoke(context.Context, uint64, time.Time) (bool, error) {
	return false, nil
}

func TestSessionServiceCreate(t *testing.T) {
	repo := &sessionRepositoryStub{}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	service := NewSessionService(repo, func() time.Time { return now })

	first, err := service.Create(t.Context(), 42)
	if err != nil {
		t.Fatal("create first session failed")
	}
	second, err := service.Create(t.Context(), 42)
	if err != nil {
		t.Fatal("create second session failed")
	}
	if first.Token == second.Token {
		t.Error("session tokens must be independent")
	}
	if len(repo.params) != 2 {
		t.Fatal("repository must receive both sessions")
	}

	for i, issued := range []*IssuedSession{first, second} {
		decoded, err := base64.RawURLEncoding.DecodeString(issued.Token)
		if err != nil || len(decoded) != 32 {
			t.Error("token must encode 32 random bytes")
		}
		if repo.params[i].UserID != 42 || repo.params[i].TokenHash != sha256.Sum256([]byte(issued.Token)) {
			t.Error("repository must receive the user ID and token hash")
		}
		wantExpiry := now.Add(24 * time.Hour)
		if !issued.ExpiresAt.Equal(wantExpiry) || !repo.params[i].ExpiresAt.Equal(wantExpiry) {
			t.Error("session TTL must be 24 hours")
		}
	}
}

func TestSessionServiceCreateError(t *testing.T) {
	repo := &sessionRepositoryStub{createErr: ErrSessionStorage}
	service := NewSessionService(repo, time.Now)

	issued, err := service.Create(t.Context(), 42)
	if issued != nil || !errors.Is(err, ErrSessionStorage) {
		t.Error("failed creation must not return a token")
	}
}

func TestSessionServiceCanceledContext(t *testing.T) {
	service := NewSessionService(&sessionRepositoryStub{}, time.Now)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := service.Create(ctx, 42); !errors.Is(err, context.Canceled) {
		t.Error("Create must respect the canceled context")
	}
	if _, err := service.FindActive(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Error("FindActive must respect the canceled context")
	}
	if err := service.Revoke(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Error("Revoke must respect the canceled context")
	}
}
