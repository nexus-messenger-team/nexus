package identity

import (
	"context"
	"errors"
	"strings"

	"github.com/iliaatmazhitov/nexus/internal/password"
)

type LoginParams struct {
	Email    string
	Password string
}

type UserFinder interface {
	FindByEmail(ctx context.Context, email string) (*User, error)
}

type PasswordVerifier interface {
	Verify(password string, hash string) (bool, error)
}

type SessionCreator interface {
	Create(ctx context.Context, userID uint64) (*IssuedSession, error)
}

type AuthService struct {
	users    UserFinder
	verifier PasswordVerifier
	sessions SessionCreator
}

func NewAuthService(finder UserFinder, verifier PasswordVerifier, sessions SessionCreator) *AuthService {
	return &AuthService{
		users:    finder,
		verifier: verifier,
		sessions: sessions,
	}
}

func (s *AuthService) Login(ctx context.Context, params LoginParams) (*IssuedSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	params.Email = strings.ToLower(strings.TrimSpace(params.Email))

	if params.Email == "" || params.Password == "" {
		return nil, ErrInvalidCredentials
	}

	user, err := s.users.FindByEmail(ctx, params.Email)
	if errors.Is(err, ErrUserNotFound) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}

	valid, err := s.verifier.Verify(params.Password, user.PasswordHash)
	if errors.Is(err, password.ErrPasswordTooLong) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	if !valid {
		return nil, ErrInvalidCredentials
	}

	return s.sessions.Create(ctx, user.ID)
}
