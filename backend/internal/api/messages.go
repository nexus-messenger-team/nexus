package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

const (
	maxMessageBodyBytes = 64 << 10
	defaultMessageLimit = 50
)

type MessageService interface {
	SendMessage(ctx context.Context, userID, chatID uint64, text string) (*messaging.Message, error)
	ListMessages(ctx context.Context, userID, chatID uint64, before *string, limit int) (*messaging.MessagePage, error)
}

type messageResponse struct {
	ID        string    `json:"id"`
	ChatID    string    `json:"chat_id"`
	SenderID  string    `json:"sender_id"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
}

type listMessagesResponse struct {
	Items      []messageResponse `json:"items"`
	NextBefore *string           `json:"next_before"`
}

func toMessageResponse(m *messaging.Message) messageResponse {
	return messageResponse{
		ID:        strconv.FormatUint(m.ID, 10),
		ChatID:    strconv.FormatUint(m.ChatID, 10),
		SenderID:  strconv.FormatUint(m.SenderID, 10),
		Text:      m.Text,
		CreatedAt: m.CreatedAt.UTC(),
	}
}

func messageRequestIDs(w http.ResponseWriter, r *http.Request) (userID, chatID uint64, ok bool) {
	userID, ok = userIDFromContext(r.Context())
	if !ok {
		writeUnauthenticated(w, r)
		return 0, 0, false
	}
	chatID, ok = parseID(chi.URLParam(r, "chat_id"))
	if !ok {
		writeInvalidMessageRequest(w, r, "invalid chat id")
		return 0, 0, false
	}
	return userID, chatID, true
}

func handleSendMessage(service MessageService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, chatID, ok := messageRequestIDs(w, r)
		if !ok {
			return
		}

		text, ok := decodeStringField(w, r, "text", maxMessageBodyBytes)
		if !ok {
			writeInvalidMessageRequest(w, r, "invalid request")
			return
		}

		message, err := service.SendMessage(r.Context(), userID, chatID, text)
		if err != nil {
			writeMessageError(w, r, err)
			return
		}
		httpx.WriteJSON(r.Context(), w, http.StatusCreated, toMessageResponse(message))
	}
}

func handleListMessages(service MessageService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, chatID, ok := messageRequestIDs(w, r)
		if !ok {
			return
		}

		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query["limit"]) > 1 || len(query["before"]) > 1 {
			writeInvalidMessageRequest(w, r, "invalid request")
			return
		}
		limit := defaultMessageLimit
		if query.Has("limit") {
			limit, err = strconv.Atoi(query.Get("limit"))
			if err != nil {
				writeMessageError(w, r, messaging.ErrInvalidMessageLimit)
				return
			}
		}
		var before *string
		if query.Has("before") {
			value := query.Get("before")
			before = &value
		}

		page, err := service.ListMessages(r.Context(), userID, chatID, before, limit)
		if err != nil {
			writeMessageError(w, r, err)
			return
		}

		response := listMessagesResponse{Items: make([]messageResponse, len(page.Items))}
		for i := range page.Items {
			response.Items[i] = toMessageResponse(&page.Items[i])
		}
		if page.NextBefore != nil {
			value := strconv.FormatUint(*page.NextBefore, 10)
			response.NextBefore = &value
		}
		httpx.WriteJSON(r.Context(), w, http.StatusOK, response)
	}
}

func writeInvalidMessageRequest(w http.ResponseWriter, r *http.Request, message string) {
	httpx.SetRequestError(r.Context(), "invalid_request", nil)
	httpx.WriteError(r.Context(), w, http.StatusBadRequest, "invalid_request", message)
}

func writeMessageError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, messaging.ErrChatUnavailable):
		httpx.SetRequestError(r.Context(), "not_found", nil)
		httpx.WriteError(r.Context(), w, http.StatusNotFound, "not_found", "chat not found")
	case errors.Is(err, messaging.ErrEmptyMessage):
		writeInvalidMessageRequest(w, r, "message text is empty")
	case errors.Is(err, messaging.ErrMessageTooLong):
		writeInvalidMessageRequest(w, r, "message text is too long")
	case errors.Is(err, messaging.ErrInvalidMessageText):
		writeInvalidMessageRequest(w, r, "invalid message text")
	case errors.Is(err, messaging.ErrInvalidMessageLimit):
		writeInvalidMessageRequest(w, r, "limit must be between 1 and 100")
	case errors.Is(err, messaging.ErrInvalidMessageCursor):
		writeInvalidMessageRequest(w, r, "invalid message cursor")
	default:
		// Внутренние ошибки могут содержать текст сообщения.
		httpx.SetRequestError(r.Context(), "internal", errors.New("messaging: message operation failed"))
		httpx.WriteError(r.Context(), w, http.StatusInternalServerError, "internal", "internal error")
	}
}
