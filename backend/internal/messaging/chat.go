package messaging

import (
	"context"
	"errors"
	"time"
)

var ErrSelfChat = errors.New("cannot create a direct chat with yourself")

type Chat struct {
	ID        uint64
	PeerID    uint64
	CreatedAt time.Time
}

type ChatRepository interface {
	GetOrCreateDirect(ctx context.Context, userID, peerID uint64) (chat *Chat, created bool, err error)
	ListByUser(ctx context.Context, userID uint64) ([]Chat, error)
	IsMember(ctx context.Context, chatID, userID uint64) (bool, error)
}
