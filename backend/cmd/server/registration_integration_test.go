//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"golang.org/x/crypto/bcrypt"

	"github.com/iliaatmazhitov/nexus/migrations"
)

func TestRegistrationWithPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_HTTP_DATABASE_URL")
	if dsn == "" {
		container := postgresDocker(t, "run", "--detach",
			"--publish", "127.0.0.1::5432",
			"--env", "POSTGRES_PASSWORD=nexus-test", "postgres:16-alpine")
		t.Cleanup(func() { postgresDocker(t, "rm", "--force", "--volumes", container) })
		address := postgresDocker(t, "port", container, "5432/tcp")
		dsn = "postgres://postgres:nexus-test@" + address + "/postgres?sslmode=disable"
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("open test database:", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	waitForPostgresCondition(t, "PostgreSQL to accept connections", db.PingContext)
	var existingTables int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM pg_catalog.pg_tables WHERE schemaname = 'public'").Scan(&existingTables); err != nil {
		t.Fatal("check test database schema:", err)
	}
	if existingTables != 0 {
		t.Fatal("HTTP integration requires an empty dedicated database")
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		t.Fatal("create migration provider:", err)
	}
	migrationCtx, cancelMigration := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancelMigration()
	if _, err := provider.Up(migrationCtx); err != nil {
		t.Fatal("apply migrations:", err)
	}

	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("SHUTDOWN_DRAIN", "0s")
	t.Setenv("SHUTDOWN_TIMEOUT", "2s")
	logger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(logger) })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = run(ctx, func(context.Context, string, string) (net.Listener, error) {
			return listener, nil
		})
	}()
	t.Cleanup(func() {
		cancel()
		await(t, done)
		if runErr != nil {
			t.Errorf("run: %v", runErr)
		}
	})

	baseURL := "http://" + listener.Addr().String()
	waitForReadiness(t, baseURL+"/readyz", http.StatusOK, "")
	t.Run("direct chats", func(t *testing.T) {
		testDirectChats(t, baseURL, db)
	})

	url := baseURL + "/api/v1/register"
	const plain = " test passphrase "
	payload := func(lastName, email string) map[string]string {
		return map[string]string{
			"first_name": " Марина ", "last_name": lastName, "email": email, "password": plain,
		}
	}

	t.Run("persist profile and verify hash", func(t *testing.T) {
		result := postRegistration(t.Context(), url, payload(" Орлова ", " Marina@EXAMPLE.test "))
		result.require(t, http.StatusCreated, "")
		if result.ID == "" || result.FirstName != "Марина" || result.LastName != "Орлова" ||
			result.Email != "marina@example.test" || result.Username != "m.orlova" {
			t.Fatal("response does not contain the expected normalized profile")
		}

		queryCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var id, firstName, lastName, username, hash string
		err := db.QueryRowContext(queryCtx, `
			SELECT id::text, first_name, last_name, username, password_hash
			FROM users WHERE email = $1`, result.Email).Scan(&id, &firstName, &lastName, &username, &hash)
		if err != nil {
			t.Fatal("read registered user:", err)
		}
		if id != result.ID || firstName != result.FirstName || lastName != result.LastName || username != result.Username {
			t.Error("stored profile differs from response")
		}
		if hash == plain || bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) != nil {
			t.Error("stored hash does not verify the original password")
		}

		postRegistration(t.Context(), url, payload("Ким", " MARINA@example.test ")).
			require(t, http.StatusConflict, "email_taken")
	})

	t.Run("login profile logout lifecycle", func(t *testing.T) {
		accountA := postRegistration(t.Context(), url, payload("Иванова", "auth@example.test"))
		accountA.require(t, http.StatusCreated, "")
		accountB := postRegistration(t.Context(), url, payload("Кузнецова", "other-auth@example.test"))
		accountB.require(t, http.StatusCreated, "")
		if accountA.ID == "" || accountB.ID == "" || accountA.ID == accountB.ID {
			t.Fatal("expected two distinct users")
		}
		request := func(method, path string, body map[string]string, token string, want int) []byte {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var reader io.Reader
			if body != nil {
				data, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				reader = bytes.NewReader(data)
			}
			req, err := http.NewRequestWithContext(ctx, method, baseURL+"/api/v1/"+path, reader)
			if err != nil {
				t.Fatal(err)
			}
			if body != nil {
				req.Header.Set("Content-Type", "application/json")
			}
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != want {
				t.Fatalf("%s: got status %d, want %d", path, resp.StatusCode, want)
			}
			if want == http.StatusNoContent && len(data) != 0 {
				t.Error("logout returned a body")
			}
			if method == http.MethodGet && want == http.StatusUnauthorized {
				if resp.Header.Get("WWW-Authenticate") != "Bearer" {
					t.Error("missing Bearer challenge")
				}
				var failure struct {
					Error struct {
						Code    string
						Message string
					}
				}
				if err := json.Unmarshal(data, &failure); err != nil {
					t.Fatal(err)
				}
				if failure.Error.Code != "unauthenticated" || failure.Error.Message != "missing or invalid token" {
					t.Error("unexpected profile authentication error")
				}
			}
			return data
		}
		wrong := request(http.MethodPost, "login", map[string]string{"email": "auth@example.test", "password": "wrong"}, "", 401)
		unknown := request(http.MethodPost, "login", map[string]string{"email": "absent@example.test", "password": "wrong"}, "", 401)
		if !bytes.Equal(wrong, unknown) {
			t.Error("credential failures differ")
		}
		login := func(email string) string {
			t.Helper()
			data := request(http.MethodPost, "login", map[string]string{"email": email, "password": plain}, "", 200)
			var issued struct {
				Token     string    `json:"access_token"`
				Type      string    `json:"token_type"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if err := json.Unmarshal(data, &issued); err != nil {
				t.Fatal(err)
			}
			if issued.Token == "" || issued.Type != "Bearer" || time.Until(issued.ExpiresAt) < 23*time.Hour || time.Until(issued.ExpiresAt) > 24*time.Hour {
				t.Fatal("invalid issued session")
			}
			return issued.Token
		}
		first, second := login(" AUTH@EXAMPLE.TEST "), login("auth@example.test")
		other := login(accountB.Email)
		if first == second || first == other || second == other {
			t.Fatal("sessions share token")
		}
		assertProfile := func(token, path string, account *registrationResult) {
			t.Helper()
			data := request(http.MethodGet, path, nil, token, http.StatusOK)
			var profile map[string]string
			if err := json.Unmarshal(data, &profile); err != nil {
				t.Fatal(err)
			}
			if len(profile) != 5 || profile["id"] != account.ID ||
				profile["first_name"] != account.FirstName || profile["last_name"] != account.LastName ||
				profile["email"] != account.Email || profile["username"] != account.Username {
				t.Error("profile does not match the session owner")
			}
		}
		unauthenticated := request(http.MethodGet, "me", nil, "", http.StatusUnauthorized)
		invalid := request(http.MethodGet, "me", nil, "invalid-token", http.StatusUnauthorized)
		if !bytes.Equal(unauthenticated, invalid) {
			t.Error("invalid token and missing token responses differ")
		}
		assertProfile(first, "me?user_id="+accountB.ID, accountA)
		assertProfile(second, "me", accountA)
		assertProfile(other, "me?user_id="+accountA.ID, accountB)
		request(http.MethodPost, "logout", nil, first, 204)
		request(http.MethodPost, "logout", nil, first, 401)
		revoked := request(http.MethodGet, "me", nil, first, http.StatusUnauthorized)
		if !bytes.Equal(unauthenticated, revoked) {
			t.Error("revoked session response differs")
		}
		assertProfile(second, "me", accountA)
		assertProfile(other, "me", accountB)
		hash := sha256.Sum256([]byte(second))
		queryCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var active bool
		if err := db.QueryRowContext(queryCtx, "SELECT revoked_at IS NULL FROM sessions WHERE token_hash=$1", hash[:]).Scan(&active); err != nil || !active {
			t.Fatalf("second session should remain active: %v", err)
		}
		if _, err := db.ExecContext(queryCtx, "UPDATE sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1", hash[:]); err != nil {
			t.Fatal(err)
		}
		expired := request(http.MethodGet, "me", nil, second, http.StatusUnauthorized)
		if !bytes.Equal(unauthenticated, expired) {
			t.Error("expired session response differs")
		}
		request(http.MethodPost, "logout", nil, second, 401)
		assertProfile(other, "me", accountB)
	})

	t.Run("missing required fields", func(t *testing.T) {
		for _, field := range []string{"first_name", "last_name", "email", "password"} {
			t.Run(field, func(t *testing.T) {
				fields := payload("Ким", "missing-field@example.test")
				delete(fields, field)
				postRegistration(t.Context(), url, fields).require(t, http.StatusBadRequest, "invalid_request")
			})
		}
	})

	t.Run("concurrent normalized email", func(t *testing.T) {
		a, b := registerConcurrently(t.Context(), url,
			payload("Ким", " Shared@EXAMPLE.test "), payload("Петрова", "shared@example.test"))
		if a.status == http.StatusConflict {
			a, b = b, a
		}
		a.require(t, http.StatusCreated, "")
		b.require(t, http.StatusConflict, "email_taken")
	})

	t.Run("concurrent same name", func(t *testing.T) {
		a, b := registerConcurrently(t.Context(), url,
			payload("Соколова", "first@example.test"), payload("Соколова", "second@example.test"))
		a.require(t, http.StatusCreated, "")
		b.require(t, http.StatusCreated, "")
		if a.Username == "ma.sokolova" {
			a, b = b, a
		}
		if a.Username != "m.sokolova" || b.Username != "ma.sokolova" || a.ID == "" || b.ID == "" || a.ID == b.ID {
			t.Error("expected distinct users with successive username candidates")
		}
	})

	t.Run("concurrent same name with numeric suffixes", func(t *testing.T) {
		const workers = 8
		start := make(chan struct{})
		results := make(chan *registrationResult, workers)
		fields := func(index int) map[string]string {
			return map[string]string{
				"first_name": "Li",
				"last_name":  "Smith",
				"email":      fmt.Sprintf("suffix-%d@example.test", index),
				"password":   plain,
			}
		}
		for i := 0; i < workers; i++ {
			go func(index int) {
				<-start
				results <- postRegistration(t.Context(), url, fields(index))
			}(i)
		}
		close(start)

		seenUsernames := make(map[string]bool)
		seenIDs := make(map[string]bool)
		for i := 0; i < workers; i++ {
			result := <-results
			result.require(t, http.StatusCreated, "")
			if result.ID == "" || seenIDs[result.ID] || seenUsernames[result.Username] {
				t.Fatalf("duplicate or missing user ID or username: %q, %q", result.ID, result.Username)
			}
			seenIDs[result.ID] = true
			seenUsernames[result.Username] = true
		}
		want := []string{
			"l.smith",
			"li.smith",
			"li.smith1",
			"li.smith2",
			"li.smith3",
			"li.smith4",
			"li.smith5",
			"li.smith6",
		}
		for _, username := range want {
			if !seenUsernames[username] {
				t.Errorf("missing username %q", username)
			}
		}

		// Повторная регистрация с уже использованным email не создаёт новый аккаунт.
		postRegistration(t.Context(), url, fields(0)).require(t, http.StatusConflict, "email_taken")

		var count int
		err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM users WHERE first_name = 'Li' AND last_name = 'Smith'`).Scan(&count)
		if err != nil || count != workers {
			t.Fatalf("stored users = %d, want %d; err = %v", count, workers, err)
		}
	})
}

type registrationResult struct {
	ID, Email, Username string
	FirstName           string `json:"first_name"`
	LastName            string `json:"last_name"`
	Error               struct{ Code string }
	status              int
	err                 error
}

func (r *registrationResult) require(t *testing.T, status int, code string) {
	t.Helper()
	if r.err != nil {
		t.Fatalf("registration request: %v", r.err)
	}
	if r.status != status || r.Error.Code != code {
		t.Fatalf("registration: got HTTP %d (%q), want %d (%q)", r.status, r.Error.Code, status, code)
	}
}

func postRegistration(ctx context.Context, url string, fields map[string]string) *registrationResult {
	payload, err := json.Marshal(fields)
	if err != nil {
		return &registrationResult{err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return &registrationResult{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return &registrationResult{err: err}
	}
	defer resp.Body.Close()

	result := registrationResult{status: resp.StatusCode}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		result.err = fmt.Errorf("decode HTTP %d response: %w", resp.StatusCode, err)
	}
	return &result
}

func registerConcurrently(ctx context.Context, url string, a, b map[string]string) (*registrationResult, *registrationResult) {
	start := make(chan struct{})
	results := make(chan *registrationResult, 2)
	for _, fields := range []map[string]string{a, b} {
		go func() {
			<-start
			results <- postRegistration(ctx, url, fields)
		}()
	}
	close(start)
	return <-results, <-results
}
