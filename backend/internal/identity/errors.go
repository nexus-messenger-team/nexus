package identity

import "errors"

var (
	ErrUserNotFound                = errors.New("user not found")
	ErrEmailTaken                  = errors.New("email is taken")
	ErrUsernameTaken               = errors.New("username is taken")
	ErrUsernameCandidatesExhausted = errors.New("all username candidates are taken")
	ErrInvalidRegistration         = errors.New("invalid registration")
)
