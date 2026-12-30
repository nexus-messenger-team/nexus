package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type PoolRepository struct {
	pgxpool *pgxpool.Pool
}

func NewPoolRepository(pgxpool *pgxpool.Pool) *PoolRepository {
	return &PoolRepository{
		pgxpool: pgxpool,
	}
}

//nolint:gocritic
func (r *PoolRepository) Create(ctx context.Context, p identity.UserParams) (*identity.User, error) {
	const q = `
        INSERT INTO users (first_name, last_name, email, username, password_hash)
        VALUES ($1, $2, $3, $4, $5)
        ON CONFLICT ON CONSTRAINT users_username_key DO NOTHING
        RETURNING id, created_at`

	user := identity.User{
		FirstName:    p.FirstName,
		LastName:     p.LastName,
		Email:        p.Email,
		Username:     p.Username,
		PasswordHash: p.PasswordHash,
	}

	err := r.pgxpool.QueryRow(ctx, q, p.FirstName, p.LastName, p.Email, p.Username, p.PasswordHash).Scan(&user.ID, &user.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var emailTaken bool
			const checkEmail = `SELECT EXISTS (SELECT 1 FROM users WHERE email = $1)`
			if err := r.pgxpool.QueryRow(ctx, checkEmail, p.Email).Scan(&emailTaken); err != nil {
				return nil, fmt.Errorf("postgres: check user email after username conflict: %w", err)
			}
			if emailTaken {
				return nil, fmt.Errorf("postgres: insert user: %w", identity.ErrEmailTaken)
			}
			return nil, fmt.Errorf("postgres: insert user: %w", identity.ErrUsernameTaken)
		}

		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) {
			return nil, fmt.Errorf("postgres: insert user: %w", err)
		}
		if pgErr.Code != "23505" {
			return nil, fmt.Errorf("postgres: insert user: %w", err)
		}

		switch pgErr.ConstraintName {
		case "users_email_key":
			return nil, fmt.Errorf("postgres: insert user: %w", identity.ErrEmailTaken)
		case "users_username_key":
			return nil, fmt.Errorf("postgres: insert user: %w", identity.ErrUsernameTaken)
		default:
			return nil, fmt.Errorf("postgres: insert user: %w", err)
		}
	}

	return &user, nil
}

func (r *PoolRepository) FindByID(ctx context.Context, id uint64) (*identity.User, error) {
	const q = `
        SELECT id, created_at, first_name, last_name, email, username, password_hash
        FROM users
        WHERE id = $1`

	var user identity.User
	err := r.pgxpool.QueryRow(ctx, q, id).Scan(&user.ID, &user.CreatedAt, &user.FirstName, &user.LastName, &user.Email, &user.Username, &user.PasswordHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("postgres: find user by id: %w", identity.ErrUserNotFound)
		}
		return nil, fmt.Errorf("postgres: find user by id: %w", err)
	}

	return &user, nil
}

func (r *PoolRepository) FindByEmail(ctx context.Context, email string) (*identity.User, error) {
	const q = `
        SELECT id, created_at, first_name, last_name, email, username, password_hash
        FROM users
        WHERE email = $1`

	var user identity.User
	err := r.pgxpool.QueryRow(ctx, q, email).Scan(&user.ID, &user.CreatedAt, &user.FirstName, &user.LastName, &user.Email, &user.Username, &user.PasswordHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("postgres: find user by email: %w", identity.ErrUserNotFound)
		}
		return nil, fmt.Errorf("postgres: find user by email: %w", err)
	}

	return &user, nil
}

func (r *PoolRepository) FindProfilesByIDs(ctx context.Context, ids []uint64) ([]identity.Profile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if len(ids) == 0 {
		return []identity.Profile{}, nil
	}

	const q = `
        SELECT id, first_name, last_name, email, username
        FROM users
        WHERE id = ANY($1::bigint[])`

	rows, err := r.pgxpool.Query(ctx, q, ids)
	if err != nil {
		return nil, fmt.Errorf("postgres: find profiles by ids: %w", err)
	}
	defer rows.Close()

	profiles := make([]identity.Profile, 0, len(ids))
	for rows.Next() {
		var profile identity.Profile
		err := rows.Scan(
			&profile.ID,
			&profile.FirstName,
			&profile.LastName,
			&profile.Email,
			&profile.Username,
		)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan profile: %w", err)
		}
		profiles = append(profiles, profile)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate profiles: %w", err)
	}

	return profiles, nil
}
