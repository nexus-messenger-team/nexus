//go:build integration

package postgres_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iliaatmazhitov/nexus/internal/identity"
	userspg "github.com/iliaatmazhitov/nexus/internal/identity/postgres"
)

func newUsersTestRepository(t *testing.T) (
	context.Context,
	*userspg.PoolRepository,
	*pgxpool.Pool,
	string,
) {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL must point to a migrated test database")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("parse test database configuration failed")
	}

	cfg.MaxConns = 8
	cfg.MinConns = 0

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("create test database pool failed")
	}
	t.Cleanup(pool.Close)

	if err := pool.Ping(ctx); err != nil {
		t.Fatal("connect to test database failed")
	}

	if _, err := pool.Exec(ctx, `
		SELECT id, first_name, last_name, email,
		       username, password_hash, created_at
		FROM users
		LIMIT 0
	`); err != nil {
		t.Fatal("users schema is unavailable: apply project migrations first")
	}

	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal("generate test prefix failed")
	}
	prefix := "users_test_" + hex.EncodeToString(random[:]) + "_"

	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer stop()

		_, err := pool.Exec(cleanupCtx, `
			DELETE FROM users
			WHERE left(email, length($1::text)) = $1::text
		`, prefix)
		if err != nil {
			t.Error("remove test users failed")
		}
	})

	return ctx, userspg.NewPoolRepository(pool), pool, prefix
}

func usersTestParams(prefix, suffix string) identity.UserParams {
	return identity.UserParams{
		FirstName:    "Марина",
		LastName:     "Орлова",
		Email:        prefix + suffix + "@example.test",
		Username:     prefix + suffix,
		PasswordHash: "test-password-hash",
	}
}

func assertUserFields(
	t *testing.T,
	got *identity.User,
	want *identity.UserParams,
) {
	t.Helper()

	if got == nil {
		t.Fatal("user: got nil")
	}
	if got.ID == 0 {
		t.Error("user ID must be positive")
	}
	if got.CreatedAt.IsZero() {
		t.Error("created_at must be set")
	}
	if got.FirstName != want.FirstName {
		t.Error("first_name does not match")
	}
	if got.LastName != want.LastName {
		t.Error("last_name does not match")
	}
	if got.Email != want.Email {
		t.Error("email does not match")
	}
	if got.Username != want.Username {
		t.Error("username does not match")
	}
	if got.PasswordHash != want.PasswordHash {
		t.Error("password_hash does not match")
	}
}

func TestUsersRepositoryCreateAndFind(t *testing.T) {
	ctx, repo, _, prefix := newUsersTestRepository(t)
	params := usersTestParams(prefix, "first")

	created, err := repo.Create(ctx, params)
	if err != nil {
		t.Fatal("Create failed")
	}
	assertUserFields(t, created, &params)

	byID, err := repo.FindByID(ctx, created.ID)
	if err != nil {
		t.Fatal("FindByID failed")
	}
	assertUserFields(t, byID, &params)

	byEmail, err := repo.FindByEmail(ctx, params.Email)
	if err != nil {
		t.Fatal("FindByEmail failed")
	}
	assertUserFields(t, byEmail, &params)

	for _, found := range []*identity.User{byID, byEmail} {
		if found.ID != created.ID {
			t.Error("lookup returned a different user ID")
		}
		if !found.CreatedAt.Equal(created.CreatedAt) {
			t.Error("lookup returned a different created_at")
		}
	}
}

func TestUsersRepositoryFindProfilesByIDs(t *testing.T) {
	ctx, repo, _, prefix := newUsersTestRepository(t)
	want := make(map[uint64]identity.Profile)
	var ids []uint64
	for _, suffix := range []string{"a", "b", "unrelated"} {
		user, err := repo.Create(ctx, usersTestParams(prefix, suffix))
		if err != nil {
			t.Fatal(err)
		}
		if suffix == "unrelated" {
			continue
		}
		ids = append(ids, user.ID)
		want[user.ID] = identity.Profile{
			ID:        user.ID,
			FirstName: user.FirstName,
			LastName:  user.LastName,
			Email:     user.Email,
			Username:  user.Username,
		}
	}

	got, err := repo.FindProfilesByIDs(ctx, []uint64{ids[1], 0, ids[0], ids[1]})
	if err != nil || len(got) != len(want) {
		t.Fatalf("profiles=%v, err=%v", got, err)
	}
	for _, profile := range got {
		if expected, ok := want[profile.ID]; !ok || profile != expected {
			t.Fatalf("unexpected or repeated profile: %+v", profile)
		}
		delete(want, profile.ID)
	}
	if empty, err := repo.FindProfilesByIDs(ctx, nil); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty lookup: profiles=%#v, err=%v", empty, err)
	}
}

func TestUsersRepositoryNotFound(t *testing.T) {
	ctx, repo, _, prefix := newUsersTestRepository(t)

	t.Run("by ID", func(t *testing.T) {
		user, err := repo.FindByID(ctx, 0)
		if !errors.Is(err, identity.ErrUserNotFound) {
			t.Fatal("expected ErrUserNotFound")
		}
		if user != nil {
			t.Error("expected nil user")
		}
	})

	t.Run("by email", func(t *testing.T) {
		user, err := repo.FindByEmail(ctx, prefix+"missing@example.test")
		if !errors.Is(err, identity.ErrUserNotFound) {
			t.Fatal("expected ErrUserNotFound")
		}
		if user != nil {
			t.Error("expected nil user")
		}
	})
}

func TestUsersRepositoryConflicts(t *testing.T) {
	for _, field := range []string{"email", "username", "email and username"} {
		t.Run(field, func(t *testing.T) {
			ctx, repo, _, prefix := newUsersTestRepository(t)

			first := usersTestParams(prefix, "first")
			created, err := repo.Create(ctx, first)
			if err != nil || created == nil {
				t.Fatal("create initial user failed")
			}

			second := usersTestParams(prefix, "second")
			wantErr := identity.ErrEmailTaken

			switch field {
			case "email":
				second.Email = first.Email
			case "username":
				second.Username = first.Username
				wantErr = identity.ErrUsernameTaken
			case "email and username":
				second.Email = first.Email
				second.Username = first.Username
			}

			user, err := repo.Create(ctx, second)
			if !errors.Is(err, wantErr) {
				t.Fatalf("expected domain conflict: %s", field)
			}
			if user != nil {
				t.Error("conflicting Create must return nil user")
			}

			found, err := repo.FindByID(ctx, created.ID)
			if err != nil {
				t.Fatal("find original user after conflict failed")
			}
			assertUserFields(t, found, &first)

			third := usersTestParams(prefix, "third")
			if _, err := repo.Create(ctx, third); err != nil {
				t.Fatal("create another user after conflict failed")
			}
		})
	}
}

func TestUsersRepositorySameNamesAllowed(t *testing.T) {
	ctx, repo, _, prefix := newUsersTestRepository(t)

	first := usersTestParams(prefix, "first")
	second := usersTestParams(prefix, "second")

	a, err := repo.Create(ctx, first)
	if err != nil {
		t.Fatal("create first user failed")
	}
	b, err := repo.Create(ctx, second)
	if err != nil {
		t.Fatal("same first_name and last_name must be allowed")
	}

	assertUserFields(t, a, &first)
	assertUserFields(t, b, &second)

	if a.ID == b.ID {
		t.Error("different users must have different IDs")
	}
}

func TestUsersRepositoryConcurrentConflicts(t *testing.T) {
	const workers = 8

	for _, field := range []string{"email", "username"} {
		t.Run(field, func(t *testing.T) {
			ctx, repo, pool, prefix := newUsersTestRepository(t)

			type result struct {
				user *identity.User
				err  error
			}

			start := make(chan struct{})
			results := make(chan result, workers)

			for i := 0; i < workers; i++ {
				go func(index int) {
					params := usersTestParams(
						prefix,
						fmt.Sprintf("worker_%d", index),
					)
					switch field {
					case "email":
						params.Email = prefix + "shared@example.test"
					case "username":
						params.Username = prefix + "shared"
					}

					<-start

					user, err := repo.Create(ctx, params)
					results <- result{user: user, err: err}
				}(i)
			}

			close(start)

			wantErr := identity.ErrEmailTaken
			if field == "username" {
				wantErr = identity.ErrUsernameTaken
			}

			var succeeded, conflicted int
			for i := 0; i < workers; i++ {
				res := <-results

				switch {
				case res.err == nil:
					succeeded++
					if res.user == nil || res.user.ID == 0 {
						t.Error("successful Create returned invalid user")
					}
				case errors.Is(res.err, wantErr):
					conflicted++
					if res.user != nil {
						t.Error("conflicting Create returned non-nil user")
					}
				default:
					t.Error("unexpected error in concurrent Create")
				}
			}

			if succeeded != 1 {
				t.Errorf("successful inserts: got %d, want 1", succeeded)
			}
			if conflicted != workers-1 {
				t.Errorf(
					"conflicts: got %d, want %d",
					conflicted,
					workers-1,
				)
			}

			var count int
			err := pool.QueryRow(ctx, `
				SELECT count(*)
				FROM users
				WHERE left(email, length($1::text)) = $1::text
			`, prefix).Scan(&count)
			if err != nil {
				t.Fatal("count inserted users failed")
			}
			if count != 1 {
				t.Errorf("stored users: got %d, want 1", count)
			}
		})
	}
}

func TestUsersRepositoryCanceledContext(t *testing.T) {
	ctx, repo, _, prefix := newUsersTestRepository(t)
	params := usersTestParams(prefix, "first")

	created, err := repo.Create(ctx, params)
	if err != nil || created == nil {
		t.Fatal("create initial user failed")
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	operations := []struct {
		name string
		run  func() (*identity.User, error)
	}{
		{
			name: "Create",
			run: func() (*identity.User, error) {
				return repo.Create(canceledCtx, params)
			},
		},
		{
			name: "FindByID",
			run: func() (*identity.User, error) {
				return repo.FindByID(canceledCtx, created.ID)
			},
		},
		{
			name: "FindByEmail",
			run: func() (*identity.User, error) {
				return repo.FindByEmail(canceledCtx, params.Email)
			},
		},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			user, err := operation.run()
			if !errors.Is(err, context.Canceled) {
				t.Fatal("expected context.Canceled")
			}
			if user != nil {
				t.Error("canceled operation must return nil user")
			}
		})
	}
}
