package identity

import (
	"context"
	"fmt"
)

type ProfileRepository interface {
	FindByID(ctx context.Context, id uint64) (*User, error)
	FindProfilesByIDs(ctx context.Context, ids []uint64) ([]Profile, error)
}

type ProfileService struct {
	users ProfileRepository
}

func NewProfileService(users ProfileRepository) *ProfileService {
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

func (s *ProfileService) GetProfiles(ctx context.Context, ids []uint64) ([]Profile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []Profile{}, nil
	}

	profiles, err := s.users.FindProfilesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("identity: get profiles: %w", err)
	}
	return profiles, nil
}
