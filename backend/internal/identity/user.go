package identity

import "time"

type User struct {
	ID           uint64
	CreatedAt    time.Time
	FirstName    string
	LastName     string
	Email        string
	Username     string
	PasswordHash string
}

type UserParams struct {
	FirstName    string
	LastName     string
	Email        string
	Username     string
	PasswordHash string
}
