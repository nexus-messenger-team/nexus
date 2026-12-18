//go:build integration

package postgres_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/identity"
	identitypg "github.com/iliaatmazhitov/nexus/internal/identity/postgres"
)

func TestSessionsLifecycle(t *testing.T) {
	ctx, users, pool, prefix := newUsersTestRepository(t)
	user, err := users.Create(ctx, usersTestParams(prefix, "sessions"))
	if err != nil {
		t.Fatal("create session owner failed")
	}

	repo := identitypg.NewSessionRepository(pool)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	service := identity.NewSessionService(repo, func() time.Time { return now })

	first, err := service.Create(ctx, user.ID)
	if err != nil {
		t.Fatal("create first session failed")
	}
	second, err := service.Create(ctx, user.ID)
	if err != nil {
		t.Fatal("create second session failed")
	}
	if first.Token == second.Token {
		t.Fatal("session tokens must be different")
	}

	activeFirst, err := service.FindActive(ctx, first.Token)
	if err != nil || activeFirst == nil {
		t.Fatal("find first active session failed")
	}
	activeSecond, err := service.FindActive(ctx, second.Token)
	if err != nil || activeSecond == nil {
		t.Fatal("find second active session failed")
	}
	if activeFirst.ID == activeSecond.ID || activeFirst.UserID != user.ID || activeSecond.UserID != user.ID {
		t.Error("sessions must have different IDs and the same owner")
	}
	if !first.ExpiresAt.Equal(now.Add(24*time.Hour)) || !activeFirst.ExpiresAt.Equal(first.ExpiresAt) {
		t.Error("stored expiration must match the issued session TTL")
	}

	// Проверяем содержимое БД: там должен находиться только хеш токена.
	var storedHash []byte
	var revokedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT token_hash, revoked_at FROM sessions WHERE id = $1`, activeFirst.ID).
		Scan(&storedHash, &revokedAt); err != nil {
		t.Fatal("read stored session failed")
	}
	wantHash := sha256.Sum256([]byte(first.Token))
	if !bytes.Equal(storedHash, wantHash[:]) || bytes.Equal(storedHash, []byte(first.Token)) || revokedAt != nil {
		t.Error("new session must store only the token hash and be unrevoked")
	}

	if duplicate, err := repo.Create(ctx, identity.SessionParams{
		UserID: user.ID, TokenHash: wantHash, ExpiresAt: first.ExpiresAt,
	}); duplicate != nil || !errors.Is(err, identity.ErrSessionStorage) {
		t.Error("duplicate token hash must be rejected")
	}

	if _, err := service.FindActive(ctx, strings.Repeat("a", len(first.Token))); !errors.Is(err, identity.ErrSessionNotFound) {
		t.Error("unknown token must be rejected")
	}

	now = now.Add(time.Hour)
	if err := service.Revoke(ctx, first.Token); err != nil {
		t.Fatal("revoke first session failed")
	}
	if _, err := service.FindActive(ctx, first.Token); !errors.Is(err, identity.ErrSessionNotFound) {
		t.Error("revoked session must be inactive")
	}
	if err := service.Revoke(ctx, first.Token); !errors.Is(err, identity.ErrSessionNotFound) {
		t.Error("repeated logout must be rejected")
	}
	if revoked, err := repo.Revoke(ctx, activeFirst.ID, now.Add(time.Minute)); err != nil || revoked {
		t.Error("repeated repository revoke must be a successful no-op")
	}
	var storedRevokedAt time.Time
	if err := pool.QueryRow(ctx, `SELECT revoked_at FROM sessions WHERE id = $1`, activeFirst.ID).Scan(&storedRevokedAt); err != nil {
		t.Fatal("read revocation time failed")
	}
	if !storedRevokedAt.Equal(now) {
		t.Error("repeated revoke must preserve the initial revocation time")
	}
	if _, err := service.FindActive(ctx, second.Token); err != nil {
		t.Fatal("revoking one session must not affect another session of the same user")
	}

	// Проверяем точную границу TTL без пауз и зависимости от системных часов.
	now = second.ExpiresAt.Add(-time.Microsecond)
	if _, err := service.FindActive(ctx, second.Token); err != nil {
		t.Error("session must be active just before expiration")
	}
	now = second.ExpiresAt
	if _, err := service.FindActive(ctx, second.Token); !errors.Is(err, identity.ErrSessionNotFound) {
		t.Error("session must be inactive exactly at expires_at")
	}
	now = now.Add(time.Microsecond)
	if _, err := service.FindActive(ctx, second.Token); !errors.Is(err, identity.ErrSessionNotFound) {
		t.Error("expired session must be inactive")
	}
	if err := service.Revoke(ctx, second.Token); !errors.Is(err, identity.ErrSessionNotFound) {
		t.Error("logout with an expired session must be rejected")
	}
}
