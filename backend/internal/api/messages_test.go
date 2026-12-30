package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/api"
	"github.com/iliaatmazhitov/nexus/internal/identity"
	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

const (
	messagesPath = "/api/v1/chats/501/messages"
	messageToken = "private-session-token"
	messageBody  = `{"text":"  private-message\nПривет!  "}`
	messageCause = "private-storage-error"
)

type messageContextKey struct{}

type messagesStub struct {
	page *messaging.MessagePage
	err  error

	calls          int
	method         string
	ctx            context.Context
	userID, chatID uint64
	before         *string
	limit          int
}

func (s *messagesStub) SendMessage(ctx context.Context, userID, chatID uint64, text string) (*messaging.Message, error) {
	s.calls++
	s.method, s.ctx, s.userID, s.chatID = http.MethodPost, ctx, userID, chatID
	if s.err != nil {
		return nil, s.err
	}
	return &messaging.Message{
		ID:        9007199254740993,
		ChatID:    chatID,
		SenderID:  userID,
		Text:      text,
		CreatedAt: time.Date(2026, 11, 29, 15, 5, 0, 0, time.FixedZone("MSK", 3*3600)),
	}, nil
}

func (s *messagesStub) ListMessages(ctx context.Context, userID, chatID uint64, before *string, limit int) (*messaging.MessagePage, error) {
	s.calls++
	s.method, s.ctx, s.userID, s.chatID = http.MethodGet, ctx, userID, chatID
	s.before, s.limit = before, limit
	return s.page, s.err
}

func newMessagesRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+messageToken)
	req.Header.Set("X-User-ID", "999")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func serveMessages(t *testing.T, req *http.Request, service *messagesStub, status int, code string) []byte {
	t.Helper()
	var logs bytes.Buffer
	d := newTestDependencies(t)
	d.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	d.Messages = service
	d.Session = resolverFunc(func(_ context.Context, token string) (*identity.Session, error) {
		if token != messageToken {
			t.Error("unexpected token")
		}
		return &identity.Session{ID: 7, UserID: 101}, nil
	})
	router, err := api.NewRouter(d)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req.WithContext(context.WithValue(t.Context(), messageContextKey{}, t)))
	if rec.Code != status || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got HTTP %d (%s), want HTTP %d JSON", rec.Code, rec.Body, status)
	}
	if status == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Error("missing Bearer challenge")
	}
	if code != "" {
		assertAuthError(t, rec, code)
	}
	if code == "" || service.err != nil {
		if service.calls != 1 || service.method != req.Method || service.userID != 101 || service.chatID != 501 ||
			service.ctx == nil || service.ctx.Value(messageContextKey{}) != t {
			t.Fatalf("unexpected service call: %s calls=%d user=%d chat=%d", service.method, service.calls, service.userID, service.chatID)
		}
	} else if service.calls != 0 {
		t.Error("invalid request reached the message service")
	}

	var entry struct {
		Route     string `json:"route"`
		Status    int    `json:"status"`
		ErrorCode string `json:"error_code"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Route != "/api/v1/chats/{chat_id}/messages" || entry.Status != status || entry.ErrorCode != code {
		t.Errorf("unexpected access log: %+v", entry)
	}
	if status == http.StatusInternalServerError && entry.Error == "" {
		t.Error("missing safe diagnostic")
	}
	for _, secret := range []string{messageToken, messageCause, "private-message"} {
		if strings.Contains(logs.String(), secret) {
			t.Error("private data leaked to access log")
		}
		if (code != "" || secret != "private-message") && strings.Contains(rec.Body.String(), secret) {
			t.Error("private data leaked to response")
		}
	}
	return rec.Body.Bytes()
}

func assertMessageJSON(t *testing.T, body []byte, expected string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %s, want %s", body, expected)
	}
}

func TestSendMessageHTTP(t *testing.T) {
	body := messageBody + strings.Repeat(" ", (64<<10)-len(messageBody))
	req := newMessagesRequest(http.MethodPost, messagesPath, body)
	got := serveMessages(t, req, &messagesStub{}, http.StatusCreated, "")
	assertMessageJSON(t, got, `{
		"id":"9007199254740993", "chat_id":"501", "sender_id":"101",
		"text":"  private-message\nПривет!  ", "created_at":"2026-11-29T12:05:00Z"
	}`)
}

func TestSendMessageInvalidBody(t *testing.T) {
	for name, body := range map[string]string{
		"empty":          "",
		"missing field":  `{}`,
		"null":           `null`,
		"null text":      `{"text":null}`,
		"numeric text":   `{"text":1}`,
		"invalid UTF-8":  `{"text":"private-message` + "\xff" + `"}`,
		"wrong case":     `{"Text":"private-message"}`,
		"spoofed sender": `{"text":"private-message","sender_id":"999"}`,
		"unknown field":  `{"client_id":42,"text":"private-message"}`,
		"duplicate text": `{"text":"private-message","text":"other"}`,
		"malformed":      `{"text":"private-message"`,
		"second object":  messageBody + "{}",
		"trailing junk":  messageBody + "!",
		"over 64 KiB":    messageBody + strings.Repeat(" ", (64<<10)-len(messageBody)+1),
	} {
		t.Run(name, func(t *testing.T) {
			req := newMessagesRequest(http.MethodPost, messagesPath, body)
			serveMessages(t, req, &messagesStub{}, http.StatusBadRequest, "invalid_request")
		})
	}
}

func TestListMessagesHTTP(t *testing.T) {
	t.Run("empty first page", func(t *testing.T) {
		service := &messagesStub{page: &messaging.MessagePage{}}
		req := newMessagesRequest(http.MethodGet, messagesPath, "")
		got := serveMessages(t, req, service, http.StatusOK, "")
		if service.limit != 50 || service.before != nil {
			t.Error("expected default limit and no cursor")
		}
		assertMessageJSON(t, got, `{"items":[],"next_before":null}`)
	})

	t.Run("preserve order and stringify cursor", func(t *testing.T) {
		next := uint64(901)
		at := time.Date(2026, 11, 29, 12, 5, 0, 0, time.UTC)
		service := &messagesStub{page: &messaging.MessagePage{
			Items: []messaging.Message{
				{ID: 902, ChatID: 501, SenderID: 102, Text: "private-message", CreatedAt: at.Add(time.Minute)},
				{ID: 901, ChatID: 501, SenderID: 101, Text: "Привет", CreatedAt: at},
			},
			NextBefore: &next,
		}}
		req := newMessagesRequest(http.MethodGet, messagesPath+"?limit=2&before=903", "")
		got := serveMessages(t, req, service, http.StatusOK, "")
		if service.limit != 2 || service.before == nil || *service.before != "903" {
			t.Error("expected limit 2 and cursor 903")
		}
		assertMessageJSON(t, got, `{"items":[
			{"id":"902","chat_id":"501","sender_id":"102","text":"private-message","created_at":"2026-11-29T12:06:00Z"},
			{"id":"901","chat_id":"501","sender_id":"101","text":"Привет","created_at":"2026-11-29T12:05:00Z"}
		],"next_before":"901"}`)
	})

	for _, query := range []string{"limit=", "limit=abc", "limit=1&limit=2", "before=1&before=2"} {
		t.Run(query, func(t *testing.T) {
			req := newMessagesRequest(http.MethodGet, messagesPath+"?"+query, "")
			serveMessages(t, req, &messagesStub{}, http.StatusBadRequest, "invalid_request")
		})
	}
}

func TestMessageRoutesRequireSessionAndValidID(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		body := ""
		if method == http.MethodPost {
			body = messageBody
		}
		t.Run(method+" missing session", func(t *testing.T) {
			req := newMessagesRequest(method, messagesPath, body)
			req.Header.Del("Authorization")
			serveMessages(t, req, &messagesStub{}, http.StatusUnauthorized, "unauthenticated")
		})
		for _, id := range []string{"0", "01", "-1", "invalid", "9223372036854775808"} {
			t.Run(method+" invalid chat "+id, func(t *testing.T) {
				req := newMessagesRequest(method, "/api/v1/chats/"+id+"/messages", body)
				serveMessages(t, req, &messagesStub{}, http.StatusBadRequest, "invalid_request")
			})
		}
	}
}

func TestMessageServiceErrorsHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, method, query string
		err                 error
		status              int
		code                string
	}{
		{
			name:   "empty text",
			method: http.MethodPost,
			err:    messaging.ErrEmptyMessage,
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
		{
			name:   "text too long",
			method: http.MethodPost,
			err:    messaging.ErrMessageTooLong,
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
		{
			name:   "invalid text",
			method: http.MethodPost,
			err:    messaging.ErrInvalidMessageText,
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
		{
			name:   "send to unavailable chat",
			method: http.MethodPost,
			err:    messaging.ErrChatUnavailable,
			status: http.StatusNotFound,
			code:   "not_found",
		},
		{
			name:   "save failure",
			method: http.MethodPost,
			err:    errors.New(messageCause),
			status: http.StatusInternalServerError,
			code:   "internal",
		},
		{
			name:   "invalid limit",
			method: http.MethodGet,
			err:    messaging.ErrInvalidMessageLimit,
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
		{
			name:   "empty cursor",
			method: http.MethodGet,
			query:  "?before=",
			err:    messaging.ErrInvalidMessageCursor,
			status: http.StatusBadRequest,
			code:   "invalid_request",
		},
		{
			name:   "unavailable chat with malformed cursor",
			method: http.MethodGet,
			query:  "?before=invalid",
			err:    messaging.ErrChatUnavailable,
			status: http.StatusNotFound,
			code:   "not_found",
		},
		{
			name:   "history failure",
			method: http.MethodGet,
			err:    errors.New(messageCause),
			status: http.StatusInternalServerError,
			code:   "internal",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &messagesStub{err: fmt.Errorf("private-message: %w", tc.err)}
			body := ""
			if tc.method == http.MethodPost {
				body = messageBody
			}
			req := newMessagesRequest(tc.method, messagesPath+tc.query, body)
			serveMessages(t, req, service, tc.status, tc.code)
			if tc.query != "" && (service.before == nil || *service.before != req.URL.Query().Get("before")) {
				t.Error("cursor must reach service for validation after membership check")
			}
		})
	}
}
