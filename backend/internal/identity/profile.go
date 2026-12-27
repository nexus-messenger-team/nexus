package identity

import (
	"context"
)

type UserByIDFinder interface {
	FindByID(ctx context.Context, id uint64) (*User, error)
}

type ProfileService struct {
	users UserByIDFinder
}

func NewProfileService(users UserByIDFinder) *ProfileService {
	return &ProfileService{
		users: users,
	}
}

type Profile struct {
	ID        uint64
	FirstName string
	LastName  string
	Email     string
	Username  string
}

func (s *ProfileService) GetProfile(ctx context.Context, userID uint64) (*Profile, error) {
	user, err := s.users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	profile := &Profile{
		ID:        user.ID,
		FirstName: user.FirstName,
		LastName:  user.LastName,
		Email:     user.Email,
		Username:  user.Username,
	}

	return profile, nil
}
