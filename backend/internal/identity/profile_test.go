package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

type userByIDFinderFunc func(context.Context, uint64) (*User, error)

func (f userByIDFinderFunc) FindByID(ctx context.Context, id uint64) (*User, error) {
	return f(ctx, id)
}

func (userByIDFinderFunc) FindProfilesByIDs(context.Context, []uint64) ([]Profile, error) {
	panic("unexpected batch lookup in GetProfile")
}

type batchProfileFinderFunc func(context.Context, []uint64) ([]Profile, error)

func (batchProfileFinderFunc) FindByID(context.Context, uint64) (*User, error) {
	panic("unexpected single lookup in GetProfiles")
}

func (f batchProfileFinderFunc) FindProfilesByIDs(ctx context.Context, ids []uint64) ([]Profile, error) {
	return f(ctx, ids)
}

func TestProfileServiceGetProfiles(t *testing.T) {
	ctx := t.Context()
	want := []Profile{
		{ID: 102, FirstName: "Дарья", LastName: "Ким", Username: "d.kim"},
		{ID: 103, FirstName: "Тимур", LastName: "Гасанов", Username: "t.gasanov"},
	}
	calls := 0
	service := NewProfileService(batchProfileFinderFunc(func(got context.Context, ids []uint64) ([]Profile, error) {
		calls++
		if got != ctx || !slices.Equal(ids, []uint64{103, 999, 102}) {
			t.Errorf("unexpected context or profile IDs: %v", ids)
		}
		return want, nil
	}))
	got, err := service.GetProfiles(ctx, []uint64{103, 999, 102})
	if err != nil || calls != 1 || !slices.Equal(got, want) {
		t.Fatalf("calls=%d profiles=%+v err=%v, want one lookup and %+v", calls, got, err, want)
	}
}

func TestProfileServiceGetProfilesSkipsLookup(t *testing.T) {
	service := NewProfileService(batchProfileFinderFunc(func(context.Context, []uint64) ([]Profile, error) {
		t.Fatal("unexpected profile lookup")
		return nil, nil
	}))
	if got, err := service.GetProfiles(t.Context(), nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty request: profiles=%#v err=%v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := service.GetProfiles(ctx, []uint64{102}); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: profiles=%v err=%v", got, err)
	}
}

func TestProfileServiceGetProfilesFailure(t *testing.T) {
	failure := errors.New("storage unavailable")
	service := NewProfileService(batchProfileFinderFunc(func(context.Context, []uint64) ([]Profile, error) {
		return nil, failure
	}))
	if got, err := service.GetProfiles(t.Context(), []uint64{102}); got != nil || !errors.Is(err, failure) {
		t.Fatalf("profiles=%v err=%v, want storage failure", got, err)
	}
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
