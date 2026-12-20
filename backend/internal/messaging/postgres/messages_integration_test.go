//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iliaatmazhitov/nexus/internal/messaging"
	messagingpg "github.com/iliaatmazhitov/nexus/internal/messaging/postgres"
)

func TestMessageSaveAndPagination(t *testing.T) {
	ctx, chats, pool, users := newChatTestRepository(t)
	a, b, c := users[0], users[1], users[2]
	chat := createMessageTestChat(t, ctx, chats, a, b)
	other := createMessageTestChat(t, ctx, chats, a, c)
	repo := messagingpg.NewMessageRepository(pool)

	if messages, more, err := repo.ListBefore(ctx, chat.ID, nil, 100); err != nil || messages == nil || len(messages) != 0 || more {
		t.Fatal("empty chat must have an empty history")
	}

	var saved []messaging.Message
	for i := range 5 {
		senderID := a
		if i%2 == 1 {
			senderID = b
		}
		text := fmt.Sprintf(" Сообщение %d\nс переносом строки 🙂 ", i)
		message, err := repo.Save(ctx, chat.ID, senderID, text)
		if err != nil || message == nil {
			t.Fatalf("save message failed: %v", err)
		}
		if message.ID == 0 || message.ChatID != chat.ID || message.SenderID != senderID || message.Text != text || message.CreatedAt.IsZero() {
			t.Fatal("saved message has incorrect fields")
		}
		if i > 0 && message.ID <= saved[i-1].ID {
			t.Fatal("message IDs must increase inside chat")
		}
		saved = append(saved, *message)
	}

	foreign, err := repo.Save(ctx, other.ID, a, "another chat")
	if err != nil || foreign == nil {
		t.Fatal("save foreign chat message failed")
	}

	// Одинаковые временные метки не должны влиять на порядок страниц.
	stamp := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `UPDATE messages SET created_at = $1 WHERE chat_id = $2`, stamp, chat.ID); err != nil {
		t.Fatal("set equal timestamps failed")
	}
	var before *uint64
	var readCount int
	for pageIndex, wantCount := range []int{2, 2, 1} {
		page, more, err := repo.ListBefore(ctx, chat.ID, before, 2)
		if err != nil || len(page) != wantCount || more != (pageIndex < 2) {
			t.Fatalf("unexpected page %d: size=%d, more=%t, error=%v", pageIndex, len(page), more, err)
		}
		for _, got := range page {
			want := saved[len(saved)-1-readCount]
			if got.ID != want.ID || got.ChatID != want.ChatID || got.SenderID != want.SenderID || got.Text != want.Text || !got.CreatedAt.Equal(stamp) {
				t.Error("history skipped, duplicated or changed a message")
			}
			readCount++
		}
		before = &page[len(page)-1].ID
	}
	if readCount != len(saved) {
		t.Error("history did not return every message")
	}
	if page, more, err := repo.ListBefore(ctx, chat.ID, before, 2); err != nil || page == nil || len(page) != 0 || more {
		t.Error("cursor at the oldest message must return an empty page")
	}
	if page, more, err := repo.ListBefore(ctx, chat.ID, nil, 100); err != nil || len(page) != len(saved) || more {
		t.Error("limit of 100 must be accepted")
	}
	for _, limit := range []int{-1, 0, 101} {
		if _, _, err := repo.ListBefore(ctx, chat.ID, nil, limit); !errors.Is(err, messaging.ErrInvalidMessageLimit) {
			t.Errorf("invalid limit %d must be rejected", limit)
		}
	}
	for _, cursor := range []uint64{0, math.MaxUint64, math.MaxInt64, foreign.ID} {
		if _, _, err := repo.ListBefore(ctx, chat.ID, &cursor, 1); !errors.Is(err, messaging.ErrInvalidMessageCursor) {
			t.Error("unknown or foreign cursor must be rejected")
		}
	}
}

func TestMessageSaveRequiresMembership(t *testing.T) {
	ctx, chats, pool, users := newChatTestRepository(t)
	chat := createMessageTestChat(t, ctx, chats, users[0], users[1])
	repo := messagingpg.NewMessageRepository(pool)

	for _, chatID := range []uint64{chat.ID, 0} {
		if message, err := repo.Save(ctx, chatID, users[2], "not allowed"); message != nil || !errors.Is(err, messaging.ErrChatUnavailable) {
			t.Error("writing to an absent or foreign chat must be rejected")
		}
	}
	// Даже прямой INSERT в БД не должен допускать автора вне чата.
	_, err := pool.Exec(ctx, `INSERT INTO messages (chat_id, sender_id, text) VALUES ($1, $2, $3)`, chat.ID, users[2], "not allowed")
	assertPostgresCode(t, err, "23503")
	if messages, more, err := repo.ListBefore(ctx, chat.ID, nil, 1); err != nil || len(messages) != 0 || more {
		t.Error("failed saves must not leave messages")
	}
}

func TestMessageConcurrentCommitOrder(t *testing.T) {
	ctx, chats, pool, users := newChatTestRepository(t)
	a, b, c := users[0], users[1], users[2]
	chat := createMessageTestChat(t, ctx, chats, a, b)
	other := createMessageTestChat(t, ctx, chats, a, c)
	repo := messagingpg.NewMessageRepository(pool)

	firstAtCommit := make(chan struct{})
	releaseFirst := make(chan struct{})
	defer func() {
		select {
		case <-releaseFirst:
		default:
			close(releaseFirst)
		}
	}()
	secondAtLock := make(chan uint32, 1)

	// Трассировка pgx позволяет остановить первую реальную отправку
	// непосредственно перед COMMIT без изменений рабочего кода и схемы БД.
	firstRepo := newTracedMessageRepository(t, ctx, pool, func(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) {
		if strings.EqualFold(data.SQL, "commit") {
			close(firstAtCommit)
			select {
			case <-releaseFirst:
			case <-ctx.Done():
			}
		}
	})
	secondRepo := newTracedMessageRepository(t, ctx, pool, func(_ context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) {
		if strings.Contains(data.SQL, "FOR UPDATE") {
			secondAtLock <- conn.PgConn().PID()
		}
	})

	firstResult := make(chan messageSaveResult, 1)
	secondResult := make(chan messageSaveResult, 1)
	go func() {
		message, err := firstRepo.Save(ctx, chat.ID, a, "first")
		firstResult <- messageSaveResult{message: message, err: err}
	}()
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case <-firstAtCommit:
	case result := <-firstResult:
		t.Fatalf("first save returned before commit: %v", result.err)
	case <-waitCtx.Done():
		t.Fatal("first save did not reach commit")
	}

	go func() {
		message, err := secondRepo.Save(ctx, chat.ID, b, "second")
		secondResult <- messageSaveResult{message: message, err: err}
	}()
	select {
	case pid := <-secondAtLock:
		waitForMessageLock(t, waitCtx, pool, pid)
	case result := <-secondResult:
		t.Fatalf("second save returned before acquiring chat lock: %v", result.err)
	case <-waitCtx.Done():
		t.Fatal("second save did not reach the chat lock")
	}

	if page, _, err := repo.ListBefore(ctx, chat.ID, nil, 100); err != nil || len(page) != 0 {
		t.Error("history must not expose either message before first commit")
	}
	if _, err := repo.Save(waitCtx, other.ID, a, "independent chat"); err != nil {
		t.Fatal("a different chat must remain writable while the first chat is locked")
	}
	close(releaseFirst)

	first := awaitMessageSave(t, ctx, firstResult)
	second := awaitMessageSave(t, ctx, secondResult)
	if first.ID >= second.ID {
		t.Error("the first committed message must have a smaller ID")
	}

	page, more, err := repo.ListBefore(ctx, chat.ID, nil, 1)
	if err != nil || !more || len(page) != 1 || page[0].ID != second.ID {
		t.Fatal("history must return the newer message first")
	}
	page, more, err = repo.ListBefore(ctx, chat.ID, &second.ID, 1)
	if err != nil || more || len(page) != 1 || page[0].ID != first.ID {
		t.Fatal("history must not lose the smaller ID after concurrent sends")
	}
}

func createMessageTestChat(t *testing.T, ctx context.Context, chats *messagingpg.ChatRepository, userID, peerID uint64) *messaging.Chat {
	t.Helper()
	chat, created, err := chats.GetOrCreateDirect(ctx, userID, peerID)
	if err != nil || !created || chat == nil {
		t.Fatalf("create test chat failed: %v", err)
	}
	return chat
}

type messageQueryTracer func(context.Context, *pgx.Conn, pgx.TraceQueryStartData)

func (trace messageQueryTracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	trace(ctx, conn, data)
	return ctx
}

func (messageQueryTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func newTracedMessageRepository(t *testing.T, ctx context.Context, pool *pgxpool.Pool, trace messageQueryTracer) *messagingpg.MessageRepository {
	t.Helper()
	cfg := pool.Config()
	cfg.MaxConns = 1
	cfg.ConnConfig.Tracer = trace
	tracedPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("create traced message repository failed")
	}
	t.Cleanup(tracedPool.Close)
	return messagingpg.NewMessageRepository(tracedPool)
}

func waitForMessageLock(t *testing.T, ctx context.Context, pool *pgxpool.Pool, pid uint32) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var locked bool
		if err := pool.QueryRow(ctx, `SELECT COALESCE(wait_event_type = 'Lock', false) FROM pg_stat_activity WHERE pid = $1`, pid).Scan(&locked); err != nil {
			t.Fatalf("observe the second connection: %v", err)
		}
		if locked {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("the second connection did not wait for the first transaction")
		case <-ticker.C:
		}
	}
}

type messageSaveResult struct {
	message *messaging.Message
	err     error
}

func awaitMessageSave(t *testing.T, ctx context.Context, results <-chan messageSaveResult) *messaging.Message {
	t.Helper()
	select {
	case result := <-results:
		if result.err != nil || result.message == nil {
			t.Fatalf("save message failed: %v", result.err)
		}
		return result.message
	case <-ctx.Done():
		t.Fatal("message save did not finish")
		return nil
	}
}
