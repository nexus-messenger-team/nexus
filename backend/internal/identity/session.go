package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"time"
)

const (
	SessionTTL       = 24 * time.Hour
	sessionTokenSize = 32
)

type Session struct {
	ID        uint64
	UserID    uint64
	ExpiresAt time.Time
}

type SessionParams struct {
	UserID    uint64
	TokenHash [sha256.Size]byte
	ExpiresAt time.Time
}

// IssuedSession содержит исходный токен, который выдаётся только при входе.
type IssuedSession struct {
	Token     string
	ExpiresAt time.Time
}

type SessionRepository interface {
	Create(ctx context.Context, p SessionParams) (*Session, error)
	FindActive(ctx context.Context, tokenHash [sha256.Size]byte, now time.Time) (*Session, error)
	Revoke(ctx context.Context, id uint64, now time.Time) (bool, error)
}

type SessionService struct {
	sessions SessionRepository
	now      func() time.Time
}

// Переданная функция времени позволяет проверять TTL без ожидания в тестах.
func NewSessionService(sessions SessionRepository, now func() time.Time) *SessionService {
	if now == nil {
		now = time.Now
	}
	return &SessionService{sessions: sessions, now: now}
}

func (s *SessionService) Create(ctx context.Context, userID uint64) (*IssuedSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var random [sessionTokenSize]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, fmt.Errorf("identity: generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])

	session, err := s.sessions.Create(ctx, SessionParams{
		UserID:    userID,
		TokenHash: sha256.Sum256([]byte(token)),
		ExpiresAt: s.currentTime().Add(SessionTTL),
	})
	if err != nil {
		return nil, fmt.Errorf("identity: create session: %w", err)
	}

	return &IssuedSession{Token: token, ExpiresAt: session.ExpiresAt.UTC()}, nil
}

func (s *SessionService) FindActive(ctx context.Context, token string) (*Session, error) {
	return s.findActive(ctx, token, s.currentTime())
}

// Revoke проверяет текущую сессию так же, как защищённые маршруты.
func (s *SessionService) Revoke(ctx context.Context, token string) error {
	now := s.currentTime()
	session, err := s.findActive(ctx, token, now)
	if err != nil {
		return err
	}

	revoked, err := s.sessions.Revoke(ctx, session.ID, now)
	if err != nil {
		return fmt.Errorf("identity: revoke session: %w", err)
	}
	if !revoked {
		return ErrSessionNotFound
	}
	return nil
}

func (s *SessionService) findActive(ctx context.Context, token string, now time.Time) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(token) != base64.RawURLEncoding.EncodedLen(sessionTokenSize) {
		return nil, ErrSessionNotFound
	}
	return s.sessions.FindActive(ctx, sha256.Sum256([]byte(token)), now)
}

func (s *SessionService) currentTime() time.Time {
	// PostgreSQL хранит временные метки с точностью до микросекунды.
	return s.now().UTC().Truncate(time.Microsecond)
}
