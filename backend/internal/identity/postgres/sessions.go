package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type SessionRepository struct {
	pool *pgxpool.Pool
}

func NewSessionRepository(pool *pgxpool.Pool) *SessionRepository {
	return &SessionRepository{pool: pool}
}

func (r *SessionRepository) Create(ctx context.Context, p identity.SessionParams) (*identity.Session, error) {
	const q = `
		INSERT INTO sessions (user_id, token_hash, expires_at)
		VALUES ($1, $2, $3)
		RETURNING id, user_id, expires_at`

	var session identity.Session
	err := r.pool.QueryRow(ctx, q, p.UserID, p.TokenHash[:], p.ExpiresAt).
		Scan(&session.ID, &session.UserID, &session.ExpiresAt)
	if err != nil {
		return nil, sessionQueryError(ctx, "create")
	}
	return &session, nil
}

func (r *SessionRepository) FindActive(ctx context.Context, tokenHash [sha256.Size]byte, now time.Time) (*identity.Session, error) {
	const q = `
		SELECT id, user_id, expires_at
		FROM sessions
		WHERE token_hash = $1 AND expires_at > $2 AND revoked_at IS NULL`

	var session identity.Session
	err := r.pool.QueryRow(ctx, q, tokenHash[:], now).
		Scan(&session.ID, &session.UserID, &session.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, identity.ErrSessionNotFound
	}
	if err != nil {
		return nil, sessionQueryError(ctx, "find active")
	}
	return &session, nil
}

// Повторный отзыв не меняет время первого отзыва и не возвращает ошибку.
func (r *SessionRepository) Revoke(ctx context.Context, id uint64, now time.Time) (bool, error) {
	const q = `
		UPDATE sessions SET revoked_at = $2
		WHERE id = $1 AND revoked_at IS NULL`

	result, err := r.pool.Exec(ctx, q, id, now)
	if err != nil {
		return false, sessionQueryError(ctx, "revoke")
	}
	return result.RowsAffected() == 1, nil
}

// Ошибка PostgreSQL может содержать значения полей, включая хеш токена.
func sessionQueryError(ctx context.Context, operation string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("postgres: %s session: %w", operation, err)
	}
	return fmt.Errorf("postgres: %s session: %w", operation, identity.ErrSessionStorage)
}
