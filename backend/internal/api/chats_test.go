package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

type createChatFunc func(context.Context, uint64, uint64) (*messaging.DirectChat, bool, error)

func (f createChatFunc) GetOrCreateDirect(ctx context.Context, userID, peerID uint64) (*messaging.DirectChat, bool, error) {
	return f(ctx, userID, peerID)
}

func (createChatFunc) ListChats(context.Context, uint64) ([]messaging.DirectChat, error) {
	panic("unexpected ListChats")
}

type listChatsFunc func(context.Context, uint64) ([]messaging.DirectChat, error)

func (listChatsFunc) GetOrCreateDirect(context.Context, uint64, uint64) (*messaging.DirectChat, bool, error) {
	panic("unexpected GetOrCreateDirect")
}

func (f listChatsFunc) ListChats(ctx context.Context, userID uint64) ([]messaging.DirectChat, error) {
	return f(ctx, userID)
}

func TestHandleListChats(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 4, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		list []messaging.DirectChat
		want []chatResponse
	}{
		{
			name: "empty array even if service returns nil",
			want: []chatResponse{},
		},
		{
			name: "preserve activity order and stringify large IDs",
			list: []messaging.DirectChat{
				{ID: 501, Peer: messaging.Peer{ID: 102, Username: "d.kim"}, CreatedAt: now},
				{ID: 9007199254740993, Peer: messaging.Peer{ID: 103, Username: "m.orlova"}, CreatedAt: now.Add(time.Hour)},
			},
			want: []chatResponse{
				{ID: "501", Peer: peerResponse{ID: "102", Username: "d.kim"}, CreatedAt: now},
				{ID: "9007199254740993", Peer: peerResponse{ID: "103", Username: "m.orlova"}, CreatedAt: now.Add(time.Hour)},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := withUserID(t.Context(), 101)
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/chats?user_id=999", nil)
			rec := httptest.NewRecorder()
			calls := 0
			service := listChatsFunc(func(got context.Context, id uint64) ([]messaging.DirectChat, error) {
				calls++
				if got != ctx || id != 101 {
					t.Fatalf("unexpected context or user ID: %d", id)
				}
				return tc.list, nil
			})
			handleListChats(service).ServeHTTP(rec, req)
			if calls != 1 || rec.Code != http.StatusOK {
				t.Fatalf("calls=%d, status=%d, body=%s", calls, rec.Code, rec.Body)
			}
			var got listChatsResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Items == nil || !slices.Equal(got.Items, tc.want) {
				t.Fatalf("got %#v, want %#v", got.Items, tc.want)
			}
		})
	}
}

func TestHandleListChatsErrors(t *testing.T) {
	t.Run("no session", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/chats", nil)
		handleListChats(nil).ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("status=%d, headers=%v", rec.Code, rec.Header())
		}
		checkChatError(t, rec, "unauthenticated")
	})
	t.Run("private error", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(withUserID(t.Context(), 101), http.MethodGet, "/api/v1/chats", nil)
		service := listChatsFunc(func(context.Context, uint64) ([]messaging.DirectChat, error) {
			return nil, errors.New("private database details")
		})
		handleListChats(service).ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status=%d", rec.Code)
		}
		checkChatError(t, rec, "internal")
	})
}

func TestHandleCreateChat(t *testing.T) {
	for _, tc := range []struct {
		name    string
		created bool
		err     error
		status  int
		code    string
	}{
		{
			name:    "new chat",
			created: true,
			status:  http.StatusCreated,
		},
		{
			name:   "existing chat",
			status: http.StatusOK,
		},
		{
			name:   "self",
			err:    fmt.Errorf("create: %w", messaging.ErrSelfChat),
			status: http.StatusForbidden,
			code:   "forbidden",
		},
		{
			name:   "unknown peer",
			err:    fmt.Errorf("lookup: %w", messaging.ErrPeerNotFound),
			status: http.StatusNotFound,
			code:   "not_found",
		},
		{
			name:   "repository failure",
			err:    errors.New("private database details"),
			status: http.StatusInternalServerError,
			code:   "internal",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := withUserID(t.Context(), 101)
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/chats?user_id=999", strings.NewReader(`{"peer_id":"102"}`))
			rec := httptest.NewRecorder()
			calls := 0
			service := createChatFunc(func(ctx context.Context, userID, peerID uint64) (*messaging.DirectChat, bool, error) {
				calls++
				if ctx != req.Context() || userID != 101 || peerID != 102 {
					t.Fatalf("unexpected context or IDs: %d, %d", userID, peerID)
				}
				if tc.err != nil {
					return nil, false, tc.err
				}
				return &messaging.DirectChat{
					ID:        501,
					Peer:      messaging.Peer{ID: 102, FirstName: "Дарья", LastName: "Ким", Username: "d.kim"},
					CreatedAt: time.Date(2026, 11, 29, 15, 4, 0, 0, time.FixedZone("MSK", 3*3600)),
				}, tc.created, nil
			})
			handleCreateChat(service).ServeHTTP(rec, req)
			if calls != 1 || rec.Code != tc.status {
				t.Fatalf("calls=%d, status=%d, body=%s", calls, rec.Code, rec.Body)
			}
			if tc.err != nil {
				checkChatError(t, rec, tc.code)
				return
			}
			var got chatResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			want := chatResponse{
				ID:        "501",
				Peer:      peerResponse{ID: "102", FirstName: "Дарья", LastName: "Ким", Username: "d.kim"},
				CreatedAt: time.Date(2026, 11, 29, 12, 4, 0, 0, time.UTC),
			}
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestHandleCreateChatRejectsInvalidRequests(t *testing.T) {
	handler := handleCreateChat(createChatFunc(func(context.Context, uint64, uint64) (*messaging.DirectChat, bool, error) {
		t.Fatal("unexpected service call")
		return nil, false, nil
	}))
	t.Run("no session", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/chats", strings.NewReader(`{"peer_id":"102"}`))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("status=%d, headers=%v", rec.Code, rec.Header())
		}
		checkChatError(t, rec, "unauthenticated")
	})
	for name, body := range map[string]string{
		"empty":         "",
		"malformed":     `{`,
		"missing":       `{}`,
		"null":          `null`,
		"null peer":     `{"peer_id":null}`,
		"number":        `{"peer_id":102}`,
		"zero":          `{"peer_id":"0"}`,
		"leading zero":  `{"peer_id":"0102"}`,
		"negative":      `{"peer_id":"-1"}`,
		"wrong case":    `{"PEER_ID":"102"}`,
		"repeated peer": `{"peer_id":"102","peer_id":"103"}`,
		"trailing junk": `{"peer_id":"102"} abc`,
		"overflow":      `{"peer_id":"9223372036854775808"}`,
		"spoofed user":  `{"peer_id":"102","user_id":"999"}`,
		"second object": `{"peer_id":"102"} {}`,
		"oversized":     `{"peer_id":"102"}` + strings.Repeat(" ", 16<<10),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := withUserID(t.Context(), 101)
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/chats", strings.NewReader(body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d", rec.Code)
			}
			checkChatError(t, rec, "invalid_request")
		})
	}
}

func checkChatError(t *testing.T, rec *httptest.ResponseRecorder, code string) {
	t.Helper()
	var response struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Error.Code != code || response.Error.Message == "" || strings.Contains(rec.Body.String(), "private database details") {
		t.Fatalf("unexpected error: %s", rec.Body)
	}
}
