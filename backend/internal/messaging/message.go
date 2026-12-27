package messaging

import (
	"context"
	"errors"
	"time"
)

var (
	ErrChatUnavailable      = errors.New("chat not found or unavailable")
	ErrInvalidMessageLimit  = errors.New("limit must be between 1 and 100")
	ErrInvalidMessageCursor = errors.New("message cursor does not belong to chat")
	ErrMessageStorage       = errors.New("message storage operation failed")
)

type Message struct {
	ID        uint64
	ChatID    uint64
	SenderID  uint64
	Text      string
	CreatedAt time.Time
}

type MessageRepository interface {
	Save(ctx context.Context, chatID, senderID uint64, text string) (*Message, error)
	ListBefore(ctx context.Context, chatID uint64, before *uint64, limit int) (messages []Message, hasMore bool, err error)
}
