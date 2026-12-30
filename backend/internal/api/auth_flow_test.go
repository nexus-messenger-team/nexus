package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/iliaatmazhitov/nexus/internal/api"
	"github.com/iliaatmazhitov/nexus/internal/identity"
	"github.com/iliaatmazhitov/nexus/internal/password"
)

// Хранилища для последовательного HTTP-сценария без внешней базы.
type flowUsers struct {
	users []identity.User
}

//nolint:gocritic // Сигнатура задана интерфейсом identity.UserCreator.
func (r *flowUsers) Create(_ context.Context, p identity.UserParams) (*identity.User, error) {
	for _, u := range r.users {
		if u.Email == p.Email {
			return nil, identity.ErrEmailTaken
		}
		if u.Username == p.Username {
			return nil, identity.ErrUsernameTaken
		}
	}
	u := identity.User{
		ID:           uint64(len(r.users) + 1),
		FirstName:    p.FirstName,
		LastName:     p.LastName,
		Email:        p.Email,
		Username:     p.Username,
		PasswordHash: p.PasswordHash,
	}
	r.users = append(r.users, u)
	return &u, nil
}

func (r *flowUsers) FindByID(_ context.Context, id uint64) (*identity.User, error) {
	for _, u := range r.users {
		if u.ID == id {
			return &u, nil
		}
	}
	return nil, identity.ErrUserNotFound
}

func (r *flowUsers) FindProfilesByIDs(ctx context.Context, ids []uint64) ([]identity.Profile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	profiles := make([]identity.Profile, 0, len(ids))
	for _, u := range r.users {
		if slices.Contains(ids, u.ID) {
			profiles = append(profiles, identity.Profile{
				ID:        u.ID,
				FirstName: u.FirstName,
				LastName:  u.LastName,
				Email:     u.Email,
				Username:  u.Username,
			})
		}
	}
	return profiles, nil
}

func (r *flowUsers) FindByEmail(_ context.Context, email string) (*identity.User, error) {
	for _, u := range r.users {
		if u.Email == email {
			return &u, nil
		}
	}
	return nil, identity.ErrUserNotFound
}

type flowSessions struct {
	sessions map[[sha256.Size]byte]identity.Session
	nextID   uint64
}

func (r *flowSessions) Create(_ context.Context, p identity.SessionParams) (*identity.Session, error) {
	r.nextID++
	s := identity.Session{
		ID:        r.nextID,
		UserID:    p.UserID,
		ExpiresAt: p.ExpiresAt,
	}
	r.sessions[p.TokenHash] = s
	return &s, nil
}

func (r *flowSessions) FindActive(_ context.Context, hash [sha256.Size]byte, now time.Time) (*identity.Session, error) {
	s, ok := r.sessions[hash]
	if !ok || !s.ExpiresAt.After(now) {
		return nil, identity.ErrSessionNotFound
	}
	return &s, nil
}

func (r *flowSessions) Revoke(_ context.Context, id uint64, now time.Time) (bool, error) {
	for hash, s := range r.sessions {
		if s.ID == id && s.ExpiresAt.After(now) {
			delete(r.sessions, hash)
			return true, nil
		}
	}
	return false, nil
}

func TestAuthProfileFlow(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	users := &flowUsers{}
	sessions := &flowSessions{
		sessions: make(map[[sha256.Size]byte]identity.Session),
	}
	hasher, err := password.NewHasher(bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	sessionService := identity.NewSessionService(sessions, func() time.Time { return now })
	router, err := api.NewRouter(api.Dependencies{
		Health:       newTestHealth(t),
		Logger:       slog.New(slog.DiscardHandler),
		Registration: identity.NewRegistrationService(users, hasher),
		Login:        identity.NewAuthService(users, hasher, sessionService),
		Logout:       sessionService,
		Profile:      identity.NewProfileService(users),
		Session:      sessionService,
		Chats:        unusedChats{t},
		Messages:     unusedMessages{t},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token string, body map[string]string, status int) map[string]string {
		t.Helper()
		var payload []byte
		if body != nil {
			var err error
			payload, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, "/api/v1/"+path, bytes.NewReader(payload))
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: got status %d, want %d", method, path, rec.Code, status)
		}
		if status == http.StatusUnauthorized {
			assertAuthError(t, rec, "unauthenticated")
			if rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("missing Bearer challenge")
			}
			return nil
		}
		if status == http.StatusNoContent {
			if rec.Body.Len() != 0 {
				t.Error("logout returned a body")
			}
			return nil
		}
		var response map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	register := func(email, lastName string) map[string]string {
		t.Helper()
		return request(http.MethodPost, "register", "", map[string]string{
			"first_name": "Марина",
			"last_name":  lastName,
			"email":      email,
			"password":   "test-password",
		}, http.StatusCreated)
	}
	login := func(email string) string {
		t.Helper()
		response := request(http.MethodPost, "login", "", map[string]string{
			"email":    email,
			"password": "test-password",
		}, http.StatusOK)
		if response["access_token"] == "" {
			t.Fatal("missing token")
		}
		return response["access_token"]
	}
	assertProfile := func(token, path string, want map[string]string) {
		t.Helper()
		got := request(http.MethodGet, path, token, nil, http.StatusOK)
		if len(got) != 5 {
			t.Fatal("profile must have five fields")
		}
		for key, value := range want {
			if got[key] != value {
				t.Errorf("profile %s differs from registered user", key)
			}
		}
	}
	a := register("alice@example.test", "Орлова")
	b := register("bob@example.test", "Иванова")
	first, second := login(a["email"]), login(a["email"])
	now = now.Add(time.Hour)
	other := login(b["email"])

	request(http.MethodGet, "me", "", nil, http.StatusUnauthorized)
	assertProfile(first, "me?user_id="+b["id"], a)
	assertProfile(second, "me", a)
	assertProfile(other, "me?user_id="+a["id"], b)
	request(http.MethodPost, "logout", first, nil, http.StatusNoContent)
	request(http.MethodGet, "me", first, nil, http.StatusUnauthorized)
	assertProfile(second, "me", a)
	assertProfile(other, "me", b)

	// Вторая сессия A истекла, более поздняя сессия B ещё действует.
	now = now.Add(identity.SessionTTL - time.Hour)
	request(http.MethodGet, "me", second, nil, http.StatusUnauthorized)
	assertProfile(other, "me", b)
}
