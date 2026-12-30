package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

type ChatService interface {
	GetOrCreateDirect(ctx context.Context, userID, peerID uint64) (*messaging.DirectChat, bool, error)
	ListChats(ctx context.Context, userID uint64) ([]messaging.DirectChat, error)
}

type peerResponse struct {
	ID        string `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type chatResponse struct {
	ID        string       `json:"id"`
	Peer      peerResponse `json:"peer"`
	CreatedAt time.Time    `json:"created_at"`
}

type listChatsResponse struct {
	Items []chatResponse `json:"items"`
}

func handleCreateChat(service ChatService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		userID, ok := userIDFromContext(ctx)
		if !ok {
			writeUnauthenticated(w, r)
			return
		}

		value, decoded := decodeStringField(w, r, "peer_id", 16<<10)
		peerID, ok := parseID(value)
		if !decoded || !ok {
			httpx.SetRequestError(ctx, "invalid_request", nil)
			httpx.WriteError(ctx, w, http.StatusBadRequest, "invalid_request", "invalid request")
			return
		}

		chat, created, err := service.GetOrCreateDirect(ctx, userID, peerID)
		if err != nil {
			switch {
			case errors.Is(err, messaging.ErrSelfChat):
				httpx.SetRequestError(ctx, "forbidden", nil)
				httpx.WriteError(ctx, w, http.StatusForbidden, "forbidden", "cannot chat with yourself")
			case errors.Is(err, messaging.ErrPeerNotFound):
				httpx.SetRequestError(ctx, "not_found", nil)
				httpx.WriteError(ctx, w, http.StatusNotFound, "not_found", "user not found")
			default:
				httpx.SetRequestError(ctx, "internal", errors.New("messaging: failed to get or create direct chat"))
				httpx.WriteError(ctx, w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}

		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		httpx.WriteJSON(ctx, w, status, toChatResponse(chat))
	}
}

func handleListChats(service ChatService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		userID, ok := userIDFromContext(ctx)
		if !ok {
			writeUnauthenticated(w, r)
			return
		}

		chats, err := service.ListChats(ctx, userID)
		if err != nil {
			httpx.SetRequestError(ctx, "internal", errors.New("messaging: failed to list chats"))
			httpx.WriteError(ctx, w, http.StatusInternalServerError, "internal", "internal error")
			return
		}

		items := make([]chatResponse, len(chats))
		for i := range chats {
			items[i] = toChatResponse(&chats[i])
		}
		httpx.WriteJSON(ctx, w, http.StatusOK, listChatsResponse{Items: items})
	}
}

func toChatResponse(chat *messaging.DirectChat) chatResponse {
	return chatResponse{
		ID: strconv.FormatUint(chat.ID, 10),
		Peer: peerResponse{
			ID:        strconv.FormatUint(chat.Peer.ID, 10),
			FirstName: chat.Peer.FirstName,
			LastName:  chat.Peer.LastName,
			Username:  chat.Peer.Username,
		},
		CreatedAt: chat.CreatedAt.UTC(),
	}
}
