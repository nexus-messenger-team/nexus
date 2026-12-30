//go:build integration

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

type chatPeer struct {
	ID        string `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type directChat struct {
	ID        string    `json:"id"`
	Peer      chatPeer  `json:"peer"`
	CreatedAt time.Time `json:"created_at"`
}

func testDirectChats(t *testing.T, baseURL string, db *sql.DB) {
	apiURL := baseURL + "/api/v1/"
	ctx := t.Context()
	request := func(method, path, token string, body map[string]string, status int, dst any) {
		t.Helper()
		got, err := chatRequest(ctx, method, apiURL+path, token, body, dst)
		if err != nil || got != status {
			t.Fatalf("%s %s: got HTTP %d, want %d, err = %v", method, path, got, status, err)
		}
	}

	register := func(name, email string) (chatPeer, string) {
		t.Helper()
		const password = "chat test passphrase"
		user := postRegistration(ctx, apiURL+"register", map[string]string{
			"first_name": name,
			"last_name":  "Testov",
			"email":      email,
			"password":   password,
		})
		user.require(t, http.StatusCreated, "")
		var session struct {
			Token     string    `json:"access_token"`
			Type      string    `json:"token_type"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		request(http.MethodPost, "login", "", map[string]string{
			"email": email, "password": password,
		}, http.StatusOK, &session)
		if session.Token == "" {
			t.Fatal("login returned an empty token")
		}
		return chatPeer{user.ID, user.FirstName, user.LastName, user.Username}, session.Token
	}
	a, tokenA := register("Alex", "chats-a@example.test")
	b, tokenB := register("Boris", "chats-b@example.test")
	c, tokenC := register("Clara", "chats-c@example.test")

	reject := func(method, token string, body map[string]string, status int, code string) {
		t.Helper()
		var failure struct {
			Error struct{ Code, Message string }
		}
		request(method, "chats", token, body, status, &failure)
		if failure.Error.Code != code || failure.Error.Message == "" {
			t.Fatalf("%s chats: got error %q, want %q and a message", method, failure.Error.Code, code)
		}
	}
	reject(http.MethodGet, "", nil, http.StatusUnauthorized, "unauthenticated")
	reject(http.MethodPost, "", map[string]string{"peer_id": b.ID}, http.StatusUnauthorized, "unauthenticated")
	reject(http.MethodPost, tokenA, map[string]string{"peer_id": a.ID}, http.StatusForbidden, "forbidden")
	reject(http.MethodPost, tokenA, map[string]string{"peer_id": "9223372036854775807"}, http.StatusNotFound, "not_found")
	reject(http.MethodPost, tokenC, map[string]string{"peer_id": b.ID, "user_id": a.ID}, http.StatusBadRequest, "invalid_request")

	list := func(token, query string) []directChat {
		t.Helper()
		var result struct{ Items []directChat }
		request(http.MethodGet, "chats"+query, token, nil, http.StatusOK, &result)
		if result.Items == nil {
			t.Fatal("expected items to be a JSON array")
		}
		return result.Items
	}
	if len(list(tokenA, "")) != 0 {
		t.Fatal("expected an empty chat list before creation")
	}

	// Одновременно открываем первый чат с обеих сторон.
	sides := []struct {
		token  string
		peer   chatPeer
		chat   directChat
		status int
		err    error
	}{
		{token: tokenA, peer: b},
		{token: tokenB, peer: a},
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range sides {
		side := &sides[i]
		wg.Go(func() {
			<-start
			side.status, side.err = chatRequest(ctx, http.MethodPost, apiURL+"chats", side.token,
				map[string]string{"peer_id": side.peer.ID}, &side.chat)
		})
	}
	close(start)
	wg.Wait()

	created := 0
	for i := range sides {
		side := &sides[i]
		if side.err != nil {
			t.Fatalf("concurrent POST chats: HTTP %d: %v", side.status, side.err)
		}
		switch side.status {
		case http.StatusCreated:
			created++
		case http.StatusOK:
		default:
			t.Fatalf("concurrent POST chats: unexpected HTTP %d", side.status)
		}
	}
	if created != 1 {
		t.Fatalf("expected exactly one HTTP 201, got %d", created)
	}

	var id string
	var createdAt time.Time
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := db.QueryRowContext(queryCtx, `
		SELECT id::text, created_at FROM chats
		WHERE user_low_id = $1 AND user_high_id = $2`, a.ID, b.ID).Scan(&id, &createdAt)
	if err != nil {
		t.Fatal("read stored chat:", err)
	}
	for i := range sides {
		side := &sides[i]
		want := directChat{ID: id, Peer: side.peer, CreatedAt: createdAt.UTC()}
		if side.chat != want {
			t.Fatalf("created chat = %+v, want %+v", side.chat, want)
		}
		var repeat directChat
		request(http.MethodPost, "chats?user_id="+c.ID, side.token, map[string]string{"peer_id": side.peer.ID}, http.StatusOK, &repeat)
		if repeat != want {
			t.Fatalf("reopened chat = %+v, want %+v", repeat, want)
		}
		if items := list(side.token, ""); len(items) != 1 || items[0] != want {
			t.Fatalf("chat list = %+v, want only %+v", items, want)
		}
	}
	if len(list(tokenC, "")) != 0 || len(list(tokenC, "?user_id="+a.ID)) != 0 {
		t.Fatal("non-member can see someone else's chat")
	}

	var ac directChat
	request(http.MethodPost, "chats", tokenA, map[string]string{"peer_id": c.ID}, http.StatusCreated, &ac)
	ab := sides[0].chat
	if ac.ID == "" || ac.ID == ab.ID || ac.Peer != c || ac.CreatedAt.IsZero() {
		t.Fatalf("unexpected second chat: %+v", ac)
	}
	if got := list(tokenA, ""); !slices.Equal(got, []directChat{ac, ab}) {
		t.Fatalf("expected the new empty chat first, got %+v", got)
	}
	if got := list(tokenC, "?user_id="+a.ID); len(got) != 1 || got[0].ID != ac.ID || got[0].Peer != a {
		t.Fatalf("expected only C's chat with A, got %+v", got)
	}

	// Новое сообщение меняет порядок, но не created_at чата.
	const text = "  Привет, Борис!\nКак дела? 🙂  "
	var first chatMessage
	request(http.MethodPost, "chats/"+ab.ID+"/messages", tokenA,
		map[string]string{"text": text}, http.StatusCreated, &first)
	if first.ID == "" || first.ChatID != ab.ID || first.SenderID != a.ID || first.Text != text || first.CreatedAt.IsZero() {
		t.Fatal("sent message must preserve text, identify chat and sender, and include an ID and timestamp")
	}
	if got := list(tokenA, ""); !slices.Equal(got, []directChat{ab, ac}) {
		t.Fatalf("expected the chat with the latest message first, got %+v", got)
	}

	t.Run("messages", func(t *testing.T) {
		testMessages(t, db, apiURL, &first, ac.ID, messageAccount{a.ID, tokenA}, messageAccount{b.ID, tokenB}, tokenC)
	})
}

func chatRequest(ctx context.Context, method, url, token string, body map[string]string, dst any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized && resp.Header.Get("WWW-Authenticate") != "Bearer" {
		return resp.StatusCode, errors.New("missing Bearer challenge")
	}
	// Лишние поля, в том числе email или хеш пароля в peer, нарушают контракт.
	dec := json.NewDecoder(resp.Body)
	dec.DisallowUnknownFields()
	return resp.StatusCode, dec.Decode(dst)
}
