package identity

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

type userByIDFinderFunc func(context.Context, uint64) (*User, error)

func (f userByIDFinderFunc) FindByID(ctx context.Context, id uint64) (*User, error) {
	return f(ctx, id)
}

func TestProfileServiceGetProfile(t *testing.T) {
	user := &User{
		ID:           101,
		FirstName:    "Марина",
		LastName:     "Орлова",
		Email:        "marina@example.test",
		Username:     "m.orlova",
		PasswordHash: "private-hash",
	}
	for _, tc := range []struct {
		name string
		err  error
		want *Profile
	}{
		{
			name: "success",
			want: &Profile{
				ID:        101,
				FirstName: "Марина",
				LastName:  "Орлова",
				Email:     "marina@example.test",
				Username:  "m.orlova",
			},
		},
		{
			name: "user missing",
			err:  fmt.Errorf("find user: %w", ErrUserNotFound),
		},
		{
			name: "storage failure",
			err:  errors.New("storage unavailable"),
		},
		{
			name: "canceled context",
			err:  context.Canceled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if errors.Is(tc.err, context.Canceled) {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			calls := 0
			finder := userByIDFinderFunc(func(gotCtx context.Context, id uint64) (*User, error) {
				calls++
				if gotCtx != ctx || id != user.ID {
					t.Error("repository must receive the original context and user ID")
				}
				if tc.err != nil {
					return nil, tc.err
				}
				return user, nil
			})
			service := NewProfileService(finder)
			got, err := service.GetProfile(ctx, user.ID)
			if calls != 1 || !errors.Is(err, tc.err) {
				t.Fatalf("calls = %d, err = %v, want one call and %v", calls, err, tc.err)
			}
			if tc.want == nil {
				if got != nil {
					t.Error("failed lookup must return no profile")
				}
			} else if got == nil || *got != *tc.want {
				t.Errorf("profile = %+v, want %+v", got, tc.want)
			}
		})
	}
}
