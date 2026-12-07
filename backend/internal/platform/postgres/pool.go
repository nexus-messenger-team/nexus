package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidTimeout = errors.New("postgres: connect timeout must be positive")
	ErrCreatePool     = errors.New("postgres: failed to create pool")
	ErrPing           = errors.New("postgres: connection check failed")
)

func NewPool(ctx context.Context, databaseURL string, connectTimeout time.Duration) (*pgxpool.Pool, error) {
	if connectTimeout <= 0 {
		return nil, ErrInvalidTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, ErrCreatePool
	}

	// Считаем, что без первоначального подключения к БД запуск будет считаться неуспешным.
	err = pool.Ping(ctx)
	if err != nil {
		pool.Close()
		return nil, ErrPing
	}

	return pool, nil
}
