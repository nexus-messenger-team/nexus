package messaging

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrPeerNotFound = errors.New("peer not found")

type Peer struct {
	ID        uint64
	FirstName string
	LastName  string
	Username  string
}

type DirectChat struct {
	ID        uint64
	Peer      Peer
	CreatedAt time.Time
}

type PeerProvider interface {
	GetPeers(ctx context.Context, ids []uint64) (map[uint64]Peer, error)
}

type ChatService struct {
	chats ChatRepository
	peers PeerProvider
}

func NewChatService(chats ChatRepository, peers PeerProvider) *ChatService {
	return &ChatService{
		chats: chats,
		peers: peers,
	}
}

func (s *ChatService) GetOrCreateDirect(ctx context.Context, userID uint64, peerID uint64) (*DirectChat, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}

	if userID == peerID {
		return nil, false, ErrSelfChat
	}

	peers, err := s.peers.GetPeers(ctx, []uint64{peerID})
	if err != nil {
		return nil, false, fmt.Errorf("messaging: get peer: %w", err)
	}

	peer, ok := peers[peerID]
	if !ok {
		return nil, false, ErrPeerNotFound
	}

	chat, created, err := s.chats.GetOrCreateDirect(ctx, userID, peerID)
	if err != nil {
		return nil, false, fmt.Errorf("messaging: get or create direct chat: %w", err)
	}

	directChat := &DirectChat{
		ID:        chat.ID,
		Peer:      peer,
		CreatedAt: chat.CreatedAt,
	}
	return directChat, created, nil
}

func (s *ChatService) ListChats(ctx context.Context, userID uint64) ([]DirectChat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	chats, err := s.chats.ListByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("messaging: list chats: %w", err)
	}

	if len(chats) == 0 {
		return []DirectChat{}, nil
	}

	ids := make([]uint64, 0, len(chats))
	for _, chat := range chats {
		ids = append(ids, chat.PeerID)
	}

	peers, err := s.peers.GetPeers(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("messaging: get peers: %w", err)
	}

	result := make([]DirectChat, 0, len(chats))
	for _, chat := range chats {
		peer, ok := peers[chat.PeerID]
		if !ok {
			return nil, errors.New("messaging: missing peer profile for existing chat")
		}
		result = append(result, DirectChat{
			ID:        chat.ID,
			Peer:      peer,
			CreatedAt: chat.CreatedAt,
		})
	}

	return result, nil
}
