//go:build integration

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type messageAccount struct {
	id, token string
}

type chatMessage struct {
	ID        string    `json:"id"`
	ChatID    string    `json:"chat_id"`
	SenderID  string    `json:"sender_id"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
}

type messagePage struct {
	Items      []chatMessage `json:"items"`
	NextBefore *string       `json:"next_before"`
}

func testMessages(
	t *testing.T,
	db *sql.DB,
	apiURL string,
	first *chatMessage,
	otherChatID string,
	a, b messageAccount,
	tokenC string,
) {
	ctx := t.Context()
	ab := apiURL + "chats/" + first.ChatID + "/messages"
	ac := apiURL + "chats/" + otherChatID + "/messages"
	absent := apiURL + "chats/9223372036854775807/messages"

	request := func(method, url, token string, body map[string]string, status int, dst any) {
		t.Helper()
		got, err := chatRequest(ctx, method, url, token, body, dst)
		if err != nil || got != status {
			t.Fatalf("%s %s: got HTTP %d, want %d, err=%v", method, url, got, status, err)
		}
	}
	history := func(url, token string) messagePage {
		t.Helper()
		var page messagePage
		request(http.MethodGet, url, token, nil, http.StatusOK, &page)
		if page.Items == nil {
			t.Fatal("items must be a JSON array")
		}
		return page
	}
	reject := func(method, url, token string, body map[string]string, status int, code string) string {
		t.Helper()
		var result struct {
			Error struct{ Code, Message string }
		}
		request(method, url, token, body, status, &result)
		if result.Error.Code != code || result.Error.Message == "" {
			t.Fatalf("%s %s: got error %q, want %q and a message", method, url, result.Error.Code, code)
		}
		return result.Error.Message
	}

	var stored chatMessage
	err := db.QueryRowContext(ctx, `
		SELECT id::text, chat_id::text, sender_id::text, text, created_at
		FROM messages WHERE id = $1`, first.ID).Scan(
		&stored.ID, &stored.ChatID, &stored.SenderID, &stored.Text, &stored.CreatedAt)
	if err != nil {
		t.Fatal("read stored message:", err)
	}
	stored.CreatedAt = stored.CreatedAt.UTC()
	if stored != *first {
		t.Fatal("POST response differs from the message stored in PostgreSQL")
	}
	if page := history(ab, b.token); !slices.Equal(page.Items, []chatMessage{*first}) || page.NextBefore != nil {
		t.Fatal("B must see the exact message sent by A")
	}
	if page := history(ac, a.token); len(page.Items) != 0 || page.NextBefore != nil {
		t.Fatal("new chat must have an empty history")
	}

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		var body map[string]string
		if method == http.MethodPost {
			body = map[string]string{"text": "test"}
		}
		reject(method, ab, "", body, http.StatusUnauthorized, "unauthenticated")
		denied := reject(method, ab, tokenC, body, http.StatusNotFound, "not_found")
		missing := reject(method, absent, a.token, body, http.StatusNotFound, "not_found")
		if denied != missing {
			t.Fatalf("%s must not distinguish missing and inaccessible chats", method)
		}
	}

	const maxRunes = 4000
	text := strings.Repeat("🙂", maxRunes)
	for _, invalid := range []string{"", " \n\t", "a\x00b", text + "я"} {
		reject(http.MethodPost, ab, a.token, map[string]string{"text": invalid}, http.StatusBadRequest, "invalid_request")
	}
	reject(http.MethodPost, ab, a.token, map[string]string{
		"text":      "test",
		"sender_id": b.id,
	}, http.StatusBadRequest, "invalid_request")

	var foreign chatMessage
	request(http.MethodPost, ac, tokenC, map[string]string{"text": "other chat"}, http.StatusCreated, &foreign)
	if foreign.ID == "" || foreign.ChatID != otherChatID {
		t.Fatal("expected a message in A and C's chat")
	}
	for _, query := range []string{
		"?limit=0",
		"?limit=101",
		"?before=",
		"?before=bad",
		"?before=9223372036854775807",
		"?before=" + foreign.ID,
	} {
		reject(http.MethodGet, ab+query, a.token, nil, http.StatusBadRequest, "invalid_request")
	}
	for _, cursor := range []string{"bad", foreign.ID} {
		reject(http.MethodGet, ab+"?before="+cursor, tokenC, nil, http.StatusNotFound, "not_found")
	}

	var reply chatMessage
	request(http.MethodPost, ab, b.token, map[string]string{"text": text}, http.StatusCreated, &reply)
	if reply.ID == "" || reply.ChatID != first.ChatID || reply.SenderID != b.id || reply.Text != text {
		t.Fatal("B's reply must preserve all 4000 Unicode characters")
	}
	if page := history(ab+"?limit=100", a.token); !slices.Equal(page.Items, []chatMessage{reply, *first}) || page.NextBefore != nil {
		t.Fatal("A should see B's reply and the original message only")
	}

	want := map[string]chatMessage{first.ID: *first, reply.ID: reply}
	for _, message := range sendConcurrently(t, ab, first.ChatID, a, b) {
		if _, exists := want[message.ID]; exists {
			t.Fatalf("duplicate message ID %q", message.ID)
		}
		want[message.ID] = message
	}

	var previous uint64
	url := ab + "?limit=3"
	for pageNum := 1; len(want) > 0; pageNum++ {
		page := history(url, b.token)
		if len(page.Items) != min(3, len(want)) {
			t.Fatalf("page %d: unexpected size %d, %d messages left", pageNum, len(page.Items), len(want))
		}
		for _, message := range page.Items {
			id, err := strconv.ParseUint(message.ID, 10, 63)
			if err != nil || id == 0 || (previous != 0 && id >= previous) {
				t.Fatalf("expected positive descending numeric IDs, got %q after %d", message.ID, previous)
			}
			if expected, ok := want[message.ID]; !ok || message != expected {
				t.Fatalf("unexpected, repeated or altered message %q", message.ID)
			}
			delete(want, message.ID)
			previous = id
		}
		if len(want) == 0 {
			if page.NextBefore != nil {
				t.Fatal("last page must have no next cursor")
			}
			break
		}
		if page.NextBefore == nil || *page.NextBefore != page.Items[len(page.Items)-1].ID {
			t.Fatal("next cursor must identify the oldest returned message")
		}
		if pageNum == 1 {
			// Новая отправка между страницами не должна сдвинуть старую историю.
			var newer chatMessage
			request(http.MethodPost, ab, a.token, map[string]string{"text": "новое"}, http.StatusCreated, &newer)
			latest := history(ab+"?limit=1", b.token)
			if len(latest.Items) != 1 || latest.Items[0] != newer {
				t.Fatal("a fresh read must include the new message first")
			}
		}
		url = ab + "?limit=3&before=" + *page.NextBefore
	}
}

func sendConcurrently(t *testing.T, url, chatID string, a, b messageAccount) []chatMessage {
	t.Helper()
	ctx := t.Context()
	sent := make([]chatMessage, 8)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range sent {
		wg.Go(func() {
			sender := a
			if i%2 == 1 {
				sender = b
			}
			text := fmt.Sprintf("Сообщение %d", i)
			<-start
			status, err := chatRequest(ctx, http.MethodPost, url, sender.token, map[string]string{"text": text}, &sent[i])
			if err != nil || status != http.StatusCreated {
				t.Errorf("concurrent send %d: HTTP %d, err=%v", i, status, err)
				return
			}
			if sent[i].ChatID != chatID || sent[i].SenderID != sender.id || sent[i].Text != text || sent[i].CreatedAt.IsZero() {
				t.Errorf("concurrent send %d: incorrect message fields", i)
			}
		})
	}
	close(start)
	wg.Wait()
	return sent
}
