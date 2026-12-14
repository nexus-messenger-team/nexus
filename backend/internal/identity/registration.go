package identity

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/iliaatmazhitov/nexus/internal/password"
)

type RegisterParams struct {
	FirstName string
	LastName  string
	Email     string
	Password  string
}

type UserCreator interface {
	Create(ctx context.Context, p UserParams) (*User, error)
}

type PasswordHasher interface {
	Hash(password string) (string, error)
}

type RegistrationService struct {
	users  UserCreator
	hasher PasswordHasher
}

func NewRegistrationService(users UserCreator, hasher PasswordHasher) *RegistrationService {
	return &RegistrationService{
		users:  users,
		hasher: hasher,
	}
}

func onlyLetters(value string) bool {
	if value == "" {
		return false
	}

	for _, v := range value {
		if !unicode.IsLetter(v) {
			return false
		}
	}

	return true
}

// TODO: Задача для Егора, надо продумать как валидировать имя и фамилию.
func validateParams(p RegisterParams) error {
	if !onlyLetters(p.FirstName) || !onlyLetters(p.LastName) {
		return ErrInvalidRegistration
	}

	if p.Email == "" || p.Password == "" {
		return ErrInvalidRegistration
	}

	if len(p.Password) > password.MaxPasswordLength {
		return ErrInvalidRegistration
	}

	address, err := mail.ParseAddress(p.Email)
	if err != nil {
		return ErrInvalidRegistration
	}

	if address.Address != p.Email {
		return ErrInvalidRegistration
	}

	return nil
}

func (s *RegistrationService) RegisterUser(ctx context.Context, p RegisterParams) (*User, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	p.FirstName = strings.TrimSpace(p.FirstName)
	p.LastName = strings.TrimSpace(p.LastName)
	p.Email = strings.ToLower(strings.TrimSpace(p.Email))

	if err := validateParams(p); err != nil {
		return nil, err
	}

	hashedPass, err := s.hasher.Hash(p.Password)
	if err != nil {
		return nil, fmt.Errorf("identity: hash registration password: %w", err)
	}

	params := UserParams{
		FirstName:    p.FirstName,
		LastName:     p.LastName,
		Email:        p.Email,
		PasswordHash: hashedPass,
	}

	letters := utf8.RuneCountInString(p.FirstName)

	for count := 1; count <= letters; count++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		params.Username = baseUsername(p.FirstName, p.LastName, count)

		user, err := s.users.Create(ctx, params)
		if err == nil {
			return user, nil
		}

		if errors.Is(err, ErrUsernameTaken) {
			continue
		}

		return nil, fmt.Errorf("identity: register user: %w", err)
	}

	return nil, ErrUsernameCandidatesExhausted
}
