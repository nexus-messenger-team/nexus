package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type userCreatorFunc func(context.Context, UserParams) (*User, error)

//nolint:gocritic // Сигнатура тестового адаптера соответствует UserCreator.
func (f userCreatorFunc) Create(ctx context.Context, p UserParams) (*User, error) {
	return f(ctx, p)
}

type passwordHasherFunc func(string) (string, error)

func (f passwordHasherFunc) Hash(value string) (string, error) {
	return f(value)
}

func validRegisterParams() RegisterParams {
	return RegisterParams{
		FirstName: "Марина",
		LastName:  "Орлова",
		Email:     "marina@example.org",
		Password:  "example-password",
	}
}

func TestRegistrationServiceSuccess(t *testing.T) {
	input := RegisterParams{
		FirstName: " Марина ",
		LastName:  " Орлова ",
		Email:     " MARINA@EXAMPLE.ORG ",
		Password:  " password ",
	}

	var hashCalls, createCalls int

	hasher := passwordHasherFunc(func(value string) (string, error) {
		hashCalls++

		if value != input.Password {
			t.Error("hasher received a modified password")
		}

		return "test-hash", nil
	})

	wantUser := &User{
		ID:           1,
		FirstName:    "Марина",
		LastName:     "Орлова",
		Email:        "marina@example.org",
		Username:     "m.orlova",
		PasswordHash: "test-hash",
	}

	users := userCreatorFunc(func(
		ctx context.Context,
		p UserParams,
	) (*User, error) {
		createCalls++

		if err := ctx.Err(); err != nil {
			t.Fatalf("repository received canceled context: %v", err)
		}

		if p.FirstName != wantUser.FirstName {
			t.Error("first name was not normalized")
		}
		if p.LastName != wantUser.LastName {
			t.Error("last name was not normalized")
		}
		if p.Email != wantUser.Email {
			t.Error("email was not normalized")
		}
		if p.Username != wantUser.Username {
			t.Errorf("username = %q, want %q", p.Username, wantUser.Username)
		}
		if p.PasswordHash != wantUser.PasswordHash {
			t.Error("repository did not receive generated hash")
		}

		return wantUser, nil
	})

	service := NewRegistrationService(users, hasher)

	got, err := service.RegisterUser(t.Context(), input)
	if err != nil {
		t.Fatalf("RegisterUser returned error: %v", err)
	}
	if got != wantUser {
		t.Fatal("RegisterUser did not return repository result")
	}
	if hashCalls != 1 {
		t.Errorf("Hash calls = %d, want 1", hashCalls)
	}
	if createCalls != 1 {
		t.Errorf("Create calls = %d, want 1", createCalls)
	}
}

func TestRegistrationServiceInvalidInput(t *testing.T) {
	tests := []struct {
		name   string
		change func(*RegisterParams)
	}{
		{
			name: "empty first name",
			change: func(p *RegisterParams) {
				p.FirstName = ""
			},
		},
		{
			name: "blank first name",
			change: func(p *RegisterParams) {
				p.FirstName = " \t\n "
			},
		},
		{
			name: "empty last name",
			change: func(p *RegisterParams) {
				p.LastName = ""
			},
		},
		{
			name: "blank last name",
			change: func(p *RegisterParams) {
				p.LastName = " \t "
			},
		},
		{
			name: "digit in first name",
			change: func(p *RegisterParams) {
				p.FirstName = "Марина1"
			},
		},
		{
			name: "digit in last name",
			change: func(p *RegisterParams) {
				p.LastName = "Орлова1"
			},
		},
		{
			name: "hyphen in first name",
			change: func(p *RegisterParams) {
				p.FirstName = "Анна-Мария"
			},
		},
		{
			name: "space inside last name",
			change: func(p *RegisterParams) {
				p.LastName = "Ван Дамм"
			},
		},
		{
			name: "punctuation in last name",
			change: func(p *RegisterParams) {
				p.LastName = "---"
			},
		},
		{
			name: "empty email",
			change: func(p *RegisterParams) {
				p.Email = ""
			},
		},
		{
			name: "blank email",
			change: func(p *RegisterParams) {
				p.Email = " \t "
			},
		},
		{
			name: "invalid email",
			change: func(p *RegisterParams) {
				p.Email = "not-an-email"
			},
		},
		{
			name: "email with display name",
			change: func(p *RegisterParams) {
				p.Email = "Марина <marina@example.org>"
			},
		},
		{
			name: "multiple email addresses",
			change: func(p *RegisterParams) {
				p.Email = "marina@example.org, other@example.org"
			},
		},
		{
			name: "empty password",
			change: func(p *RegisterParams) {
				p.Password = ""
			},
		},
		{
			name: "password exceeds 72 bytes",
			change: func(p *RegisterParams) {
				p.Password = strings.Repeat("a", 73)
			},
		},
		{
			name: "unicode password exceeds 72 bytes",
			change: func(p *RegisterParams) {
				p.Password = strings.Repeat("Я", 37)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validRegisterParams()
			tt.change(&input)

			hasher := passwordHasherFunc(func(_ string) (string, error) {
				t.Fatal("Hash must not be called for invalid input")
				return "", nil
			})

			users := userCreatorFunc(func(
				_ context.Context,
				_ UserParams,
			) (*User, error) {
				t.Fatal("Create must not be called for invalid input")
				return nil, nil
			})

			service := NewRegistrationService(users, hasher)

			user, err := service.RegisterUser(t.Context(), input)
			if !errors.Is(err, ErrInvalidRegistration) {
				t.Fatalf("expected ErrInvalidRegistration, got %v", err)
			}
			if user != nil {
				t.Error("expected nil user")
			}
		})
	}
}

func TestRegistrationServicePasswordBoundary(t *testing.T) {
	tests := []struct {
		name     string
		password string
	}{
		{
			name:     "72 ASCII bytes",
			password: strings.Repeat("a", 72),
		},
		{
			name:     "72 Unicode bytes",
			password: strings.Repeat("Я", 36),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validRegisterParams()
			input.Password = tt.password

			var hashCalls, createCalls int
			wantUser := &User{ID: 1}

			hasher := passwordHasherFunc(func(value string) (string, error) {
				hashCalls++

				if value != input.Password {
					t.Error("password was modified")
				}

				return "test-hash", nil
			})

			users := userCreatorFunc(func(
				_ context.Context,
				p UserParams,
			) (*User, error) {
				createCalls++

				if p.PasswordHash != "test-hash" {
					t.Error("repository received incorrect hash")
				}

				return wantUser, nil
			})

			service := NewRegistrationService(users, hasher)

			got, err := service.RegisterUser(t.Context(), input)
			if err != nil {
				t.Fatalf("72-byte password must be accepted: %v", err)
			}
			if got != wantUser {
				t.Error("unexpected registration result")
			}
			if hashCalls != 1 || createCalls != 1 {
				t.Errorf(
					"calls: Hash = %d, Create = %d; want 1 each",
					hashCalls,
					createCalls,
				)
			}
		})
	}
}

func TestRegistrationServiceUsernameConflicts(t *testing.T) {
	baseCandidates := []string{
		"m.orlova",
		"ma.orlova",
		"mar.orlova",
		"mari.orlova",
		"marin.orlova",
		"marina.orlova",
	}
	allCandidates := append([]string(nil), baseCandidates...)
	for suffix := 1; suffix <= maxUsernameSuffix; suffix++ {
		allCandidates = append(allCandidates, fmt.Sprintf("marina.orlova%d", suffix))
	}

	tests := []struct {
		name       string
		candidates []string
		exhausted  bool
	}{
		{
			name:       "retry first candidate",
			candidates: []string{"m.orlova", "ma.orlova"},
		},
		{
			name: "retry numeric suffixes",
			candidates: []string{
				"m.orlova",
				"ma.orlova",
				"mar.orlova",
				"mari.orlova",
				"marin.orlova",
				"marina.orlova",
				"marina.orlova1",
				"marina.orlova2",
			},
		},
		{
			name:       "last numeric suffix available",
			candidates: allCandidates,
		},
		{
			name:       "all candidates taken",
			candidates: allCandidates,
			exhausted:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hashCalls, createCalls int
			wantUser := &User{ID: 1}

			hasher := passwordHasherFunc(func(_ string) (string, error) {
				hashCalls++
				return "test-hash", nil
			})

			users := userCreatorFunc(func(
				_ context.Context,
				p UserParams,
			) (*User, error) {
				index := createCalls
				createCalls++

				if index >= len(tt.candidates) {
					t.Fatal("unexpected extra Create call")
				}

				if p.Username != tt.candidates[index] {
					t.Errorf(
						"candidate = %q, want %q",
						p.Username,
						tt.candidates[index],
					)
				}
				if p.PasswordHash != "test-hash" {
					t.Error("password hash changed between attempts")
				}

				if tt.exhausted || index < len(tt.candidates)-1 {
					return nil, fmt.Errorf(
						"postgres: insert user: %w",
						ErrUsernameTaken,
					)
				}

				return wantUser, nil
			})

			service := NewRegistrationService(users, hasher)

			got, err := service.RegisterUser(t.Context(), validRegisterParams())

			if tt.exhausted {
				if !errors.Is(err, ErrUsernameCandidatesExhausted) {
					t.Fatalf(
						"expected ErrUsernameCandidatesExhausted, got %v",
						err,
					)
				}
				if got != nil {
					t.Error("expected nil user")
				}
			} else {
				if err != nil {
					t.Fatalf("registration failed: %v", err)
				}
				if got != wantUser {
					t.Error("unexpected registration result")
				}
			}

			if hashCalls != 1 {
				t.Errorf("Hash calls = %d, want 1", hashCalls)
			}
			if createCalls != len(tt.candidates) {
				t.Errorf(
					"Create calls = %d, want %d",
					createCalls,
					len(tt.candidates),
				)
			}
		})
	}
}

func TestRegistrationServiceRepositoryError(t *testing.T) {
	errStorage := errors.New("storage unavailable")

	tests := []struct {
		name string
		err  error
	}{
		{name: "email taken", err: ErrEmailTaken},
		{name: "storage failure", err: errStorage},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var createCalls int

			hasher := passwordHasherFunc(func(_ string) (string, error) {
				return "test-hash", nil
			})

			users := userCreatorFunc(func(
				_ context.Context,
				_ UserParams,
			) (*User, error) {
				createCalls++

				return nil, fmt.Errorf("postgres: insert user: %w", tt.err)
			})

			service := NewRegistrationService(users, hasher)

			user, err := service.RegisterUser(t.Context(), validRegisterParams())
			if !errors.Is(err, tt.err) {
				t.Fatalf("expected original error to be preserved, got %v", err)
			}
			if user != nil {
				t.Error("expected nil user")
			}
			if createCalls != 1 {
				t.Errorf("Create calls = %d, want 1", createCalls)
			}
		})
	}
}

func TestRegistrationServiceEmailConflictAfterUsernameConflict(t *testing.T) {
	var createCalls int
	hasher := passwordHasherFunc(func(_ string) (string, error) {
		return "test-hash", nil
	})
	users := userCreatorFunc(func(_ context.Context, _ UserParams) (*User, error) {
		createCalls++
		if createCalls == 1 {
			return nil, ErrUsernameTaken
		}
		return nil, ErrEmailTaken
	})

	service := NewRegistrationService(users, hasher)
	user, err := service.RegisterUser(t.Context(), validRegisterParams())
	if user != nil || !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("expected email conflict, got user=%v, err=%v", user, err)
	}
	if createCalls != 2 {
		t.Errorf("Create calls = %d, want 2", createCalls)
	}
}

func TestRegistrationServiceHasherError(t *testing.T) {
	errHash := errors.New("hashing failed")

	hasher := passwordHasherFunc(func(_ string) (string, error) {
		return "", errHash
	})

	users := userCreatorFunc(func(
		_ context.Context,
		_ UserParams,
	) (*User, error) {
		t.Fatal("Create must not be called after hashing failure")
		return nil, nil
	})

	service := NewRegistrationService(users, hasher)

	user, err := service.RegisterUser(t.Context(), validRegisterParams())
	if !errors.Is(err, errHash) {
		t.Fatalf("expected hashing error, got %v", err)
	}
	if user != nil {
		t.Error("expected nil user")
	}
}

func TestRegistrationServiceCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	hasher := passwordHasherFunc(func(_ string) (string, error) {
		t.Fatal("Hash must not be called for canceled context")
		return "", nil
	})

	users := userCreatorFunc(func(
		_ context.Context,
		_ UserParams,
	) (*User, error) {
		t.Fatal("Create must not be called for canceled context")
		return nil, nil
	})

	service := NewRegistrationService(users, hasher)

	user, err := service.RegisterUser(ctx, validRegisterParams())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if user != nil {
		t.Error("expected nil user")
	}
}

func TestRegistrationServiceCancellationDuringRegistration(t *testing.T) {
	for _, stage := range []string{"hashing", "username conflict"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var hashCalls, createCalls int

			hasher := passwordHasherFunc(func(_ string) (string, error) {
				hashCalls++

				if stage == "hashing" {
					cancel()
				}

				return "test-hash", nil
			})

			users := userCreatorFunc(func(
				gotCtx context.Context,
				_ UserParams,
			) (*User, error) {
				createCalls++

				if stage == "hashing" {
					t.Fatal("Create must not run after cancellation during Hash")
				}
				if createCalls > 1 {
					t.Fatal("Create must not retry after cancellation")
				}

				// Проверяем передачу отмены в контекст репозитория.
				cancel()
				if !errors.Is(gotCtx.Err(), context.Canceled) {
					t.Error("repository context did not receive cancellation")
				}

				return nil, fmt.Errorf("postgres: %w", ErrUsernameTaken)
			})

			service := NewRegistrationService(users, hasher)

			user, err := service.RegisterUser(ctx, validRegisterParams())
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}
			if user != nil {
				t.Error("expected nil user")
			}
			if hashCalls != 1 {
				t.Errorf("Hash calls = %d, want 1", hashCalls)
			}

			wantCreateCalls := 0
			if stage == "username conflict" {
				wantCreateCalls = 1
			}
			if createCalls != wantCreateCalls {
				t.Errorf(
					"Create calls = %d, want %d",
					createCalls,
					wantCreateCalls,
				)
			}
		})
	}
}
