//go:build integration

package postgres_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iliaatmazhitov/nexus/internal/identity"
	identitypg "github.com/iliaatmazhitov/nexus/internal/identity/postgres"
	"github.com/iliaatmazhitov/nexus/internal/messaging"
	messagingpg "github.com/iliaatmazhitov/nexus/internal/messaging/postgres"
)

func newChatTestRepository(t *testing.T) (context.Context, *messagingpg.ChatRepository, *pgxpool.Pool, []uint64) {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL must point to a migrated test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("create test database pool failed")
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal("connect to test database failed")
	}

	var ids []uint64
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		for _, id := range ids {
			if _, err := pool.Exec(cleanupCtx, `DELETE FROM chats WHERE user_low_id = $1 OR user_high_id = $1`, id); err != nil {
				t.Errorf("remove test chats: %v", err)
			}
		}
		for _, id := range ids {
			if _, err := pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = $1`, id); err != nil {
				t.Errorf("remove test user: %v", err)
			}
		}
	})

	users := identitypg.NewPoolRepository(pool)
	prefix := "chat_test_" + rand.Text()
	for i := range 3 {
		username := fmt.Sprintf("%s_%d", prefix, i)
		user, err := users.Create(ctx, identity.UserParams{
			FirstName: "Тест", LastName: "Чат", Email: username + "@example.test",
			Username: username, PasswordHash: "test-password-hash",
		})
		if err != nil {
			t.Fatal("create test user failed")
		}
		ids = append(ids, user.ID)
	}

	return ctx, messagingpg.NewChatRepository(pool), pool, ids
}

func TestDirectChatCreateAndList(t *testing.T) {
	ctx, repo, pool, users := newChatTestRepository(t)
	a, b, c := users[0], users[1], users[2]

	if list, err := repo.ListByUser(ctx, a); err != nil || list == nil || len(list) != 0 {
		t.Fatal("user without chats must have an empty list")
	}
	if chat, created, err := repo.GetOrCreateDirect(ctx, a, a); chat != nil || created || !errors.Is(err, messaging.ErrSelfChat) {
		t.Error("direct chat with oneself must be rejected")
	}

	first, created, err := repo.GetOrCreateDirect(ctx, a, b)
	if err != nil || !created || first == nil || first.ID == 0 || first.PeerID != b || first.CreatedAt.IsZero() {
		t.Fatalf("create direct chat failed: %v", err)
	}
	for _, pair := range [][2]uint64{{a, b}, {b, a}} {
		chat, created, err := repo.GetOrCreateDirect(ctx, pair[0], pair[1])
		if err != nil || created || chat == nil || chat.ID != first.ID || chat.PeerID != pair[1] || !chat.CreatedAt.Equal(first.CreatedAt) {
			t.Errorf("repeat request must return the same chat and correct peer: %v", err)
		}
	}

	for _, userID := range []uint64{a, b, c} {
		member, err := repo.IsMember(ctx, first.ID, userID)
		if err != nil || member != (userID != c) {
			t.Error("membership does not match the direct pair")
		}
	}
	assertMemberCount(t, ctx, pool, first.ID)

	second, created, err := repo.GetOrCreateDirect(ctx, a, c)
	if err != nil || !created || second == nil || second.ID == first.ID {
		t.Fatalf("create chat with another peer failed: %v", err)
	}
	// При одинаковом времени создания порядок определяется ID чата.
	if _, err := pool.Exec(ctx, `UPDATE chats SET created_at = $1 WHERE id IN ($2, $3)`, first.CreatedAt, first.ID, second.ID); err != nil {
		t.Fatal("set equal creation times failed")
	}
	list, err := repo.ListByUser(ctx, a)
	if err != nil || len(list) != 2 || list[0].ID != second.ID || list[0].PeerID != c || list[1].ID != first.ID || list[1].PeerID != b {
		t.Error("chat list must contain the user's chats in descending order")
	}
	list, err = repo.ListByUser(ctx, b)
	if err != nil || len(list) != 1 || list[0].ID != first.ID || list[0].PeerID != a {
		t.Error("chat list must exclude other users' chats and return the correct peer")
	}
}

func TestDirectChatsOrderedByActivity(t *testing.T) {
	ctx, repo, pool, users := newChatTestRepository(t)
	a, b, c := users[0], users[1], users[2]
	ab, _, err := repo.GetOrCreateDirect(ctx, a, b)
	if err != nil {
		t.Fatal(err)
	}
	ac, _, err := repo.GetOrCreateDirect(ctx, a, c)
	if err != nil {
		t.Fatal(err)
	}
	ac.CreatedAt = ab.CreatedAt.Add(2 * time.Minute)
	if _, err := pool.Exec(ctx, "UPDATE chats SET created_at = $1 WHERE id = $2", ac.CreatedAt, ac.ID); err != nil {
		t.Fatal(err)
	}

	assertOrder := func(first, second *messaging.Chat) {
		t.Helper()
		got, err := repo.ListByUser(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0] != *first || got[1] != *second {
			t.Fatalf("got %+v, want %+v followed by %+v", got, *first, *second)
		}
	}
	send := func(chatID, senderID uint64, at time.Time) {
		t.Helper()
		_, err := pool.Exec(ctx, `
			INSERT INTO messages (chat_id, sender_id, text, created_at)
			VALUES ($1, $2, 'test', $3)`, chatID, senderID, at)
		if err != nil {
			t.Fatal(err)
		}
	}

	send(ab.ID, a, ab.CreatedAt.Add(time.Minute))
	assertOrder(ac, ab) // Пустой чат создан позже сообщения.
	last := ac.CreatedAt.Add(time.Minute)
	send(ab.ID, b, last)
	assertOrder(ab, ac) // Учитываем последнее сообщение, сохраняя created_at чата.
	send(ac.ID, c, last)
	assertOrder(ac, ab) // При равной активности первым идёт больший ID.
}

func TestDirectChatConcurrentCreation(t *testing.T) {
	ctx, repo, pool, users := newChatTestRepository(t)
	a, b := users[0], users[1]

	type result struct {
		chat    *messaging.Chat
		created bool
		peerID  uint64
		err     error
	}
	const workers = 12
	start := make(chan struct{})
	results := make(chan result, workers)
	for i := range workers {
		userID, peerID := a, b
		if i%2 == 1 {
			userID, peerID = b, a
		}
		go func() {
			<-start
			chat, created, err := repo.GetOrCreateDirect(ctx, userID, peerID)
			results <- result{chat: chat, created: created, peerID: peerID, err: err}
		}()
	}
	close(start)

	var chatID uint64
	var createdCount int
	for range workers {
		res := <-results
		if res.err != nil || res.chat == nil {
			t.Errorf("concurrent direct chat request failed: %v", res.err)
			continue
		}
		if chatID == 0 {
			chatID = res.chat.ID
		}
		if res.chat.ID != chatID || res.chat.PeerID != res.peerID {
			t.Error("all requests must return the same chat and the correct peer")
		}
		if res.created {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("created chats = %d, want 1", createdCount)
	}
	assertMemberCount(t, ctx, pool, chatID)
}

func TestDirectChatRollback(t *testing.T) {
	ctx, repo, pool, users := newChatTestRepository(t)
	a, missing, c := users[0], users[1], users[2]
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, missing); err != nil {
		t.Fatal("remove peer before creating chat failed")
	}
	// Чат успевает быть вставлен, но добавление участника нарушает FK.
	chat, created, err := repo.GetOrCreateDirect(ctx, a, missing)
	if chat != nil || created {
		t.Error("failed creation must not return a chat")
	}
	assertPostgresCode(t, err, "23503")

	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM chats WHERE user_low_id = $1 AND user_high_id = $2`, min(a, missing), max(a, missing)).Scan(&count); err != nil || count != 0 {
		t.Error("failed transaction must not leave a partial chat")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM chat_members WHERE user_id = $1`, a).Scan(&count); err != nil || count != 0 {
		t.Error("failed transaction must not leave a partial membership")
	}
	if _, created, err := repo.GetOrCreateDirect(ctx, a, c); err != nil || !created {
		t.Fatal("repository must remain usable after rollback")
	}
}

func TestDirectChatDatabaseConstraints(t *testing.T) {
	ctx, repo, pool, users := newChatTestRepository(t)
	a, b, c := users[0], users[1], users[2]
	chat, created, err := repo.GetOrCreateDirect(ctx, a, b)
	if err != nil || !created || chat == nil {
		t.Fatalf("create test chat failed: %v", err)
	}

	cases := []struct {
		name  string
		query string
		args  []any
		code  string
	}{
		{"duplicate pair", `INSERT INTO chats (user_low_id, user_high_id) VALUES ($1, $2)`, []any{a, b}, "23505"},
		{"self pair", `INSERT INTO chats (user_low_id, user_high_id) VALUES ($1, $1)`, []any{a}, "23514"},
		{"reversed pair", `INSERT INTO chats (user_low_id, user_high_id) VALUES ($1, $2)`, []any{b, a}, "23514"},
		{"duplicate membership", `INSERT INTO chat_members (chat_id, user_id, slot) VALUES ($1, $2, 1)`, []any{chat.ID, a}, "23505"},
		{"third member", `INSERT INTO chat_members (chat_id, user_id, slot) VALUES ($1, $2, 3)`, []any{chat.ID, c}, "23514"},
		{"occupied slot", `INSERT INTO chat_members (chat_id, user_id, slot) VALUES ($1, $2, 2)`, []any{chat.ID, c}, "23505"},
		{"missing chat", `INSERT INTO chat_members (chat_id, user_id, slot) VALUES (0, $1, 1)`, []any{c}, "23503"},
		{"remove member", `DELETE FROM chat_members WHERE chat_id = $1 AND user_id = $2`, []any{chat.ID, a}, "23503"},
		{"incomplete chat", `INSERT INTO chats (user_low_id, user_high_id) VALUES ($1, $2)`, []any{a, c}, "23503"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tc.query, tc.args...)
			assertPostgresCode(t, err, tc.code)
		})
	}
	assertMemberCount(t, ctx, pool, chat.ID)
}

func assertPostgresCode(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Fatalf("expected PostgreSQL error %s, got %v", code, err)
	}
}

func assertMemberCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool, chatID uint64) {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM chat_members WHERE chat_id = $1`, chatID).Scan(&count); err != nil || count != 2 {
		t.Errorf("chat must have exactly two members, count = %d, error = %v", count, err)
	}
}
