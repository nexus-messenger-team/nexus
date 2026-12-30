package messaging

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

type chatRepoStub struct {
	create func(context.Context, uint64, uint64) (*Chat, bool, error)
	list   func(context.Context, uint64) ([]Chat, error)
}

func (r chatRepoStub) GetOrCreateDirect(ctx context.Context, userID, peerID uint64) (*Chat, bool, error) {
	return r.create(ctx, userID, peerID)
}

func (r chatRepoStub) ListByUser(ctx context.Context, userID uint64) ([]Chat, error) {
	return r.list(ctx, userID)
}

func (chatRepoStub) IsMember(context.Context, uint64, uint64) (bool, error) {
	panic("unexpected membership lookup")
}

type peersFunc func(context.Context, []uint64) (map[uint64]Peer, error)

func (f peersFunc) GetPeers(ctx context.Context, ids []uint64) (map[uint64]Peer, error) {
	return f(ctx, ids)
}

func TestChatServiceGetOrCreateDirect(t *testing.T) {
	peer := Peer{ID: 102, FirstName: "Дарья", LastName: "Ким", Username: "d.kim"}
	chat := Chat{ID: 501, PeerID: peer.ID, CreatedAt: time.Unix(100, 0).UTC()}
	want := DirectChat{ID: chat.ID, Peer: peer, CreatedAt: chat.CreatedAt}
	lookupErr := errors.New("identity unavailable")
	repoErr := errors.New("database unavailable")

	for _, tc := range []struct {
		name                      string
		peerID                    uint64
		created                   bool
		peerErr, chatErr, wantErr error
		lookups, writes           int
	}{
		{
			name:    "new chat",
			peerID:  peer.ID,
			created: true,
			lookups: 1,
			writes:  1,
		},
		{
			name:    "existing chat",
			peerID:  peer.ID,
			lookups: 1,
			writes:  1,
		},
		{
			name:    "self",
			peerID:  101,
			wantErr: ErrSelfChat,
		},
		{
			name:    "unknown peer",
			peerID:  999,
			lookups: 1,
			wantErr: ErrPeerNotFound,
		},
		{
			name:    "identity failure",
			peerID:  peer.ID,
			peerErr: lookupErr,
			lookups: 1,
			wantErr: lookupErr,
		},
		{
			name:    "storage failure",
			peerID:  peer.ID,
			chatErr: repoErr,
			lookups: 1,
			writes:  1,
			wantErr: repoErr,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			var lookups, writes int
			peers := peersFunc(func(got context.Context, ids []uint64) (map[uint64]Peer, error) {
				lookups++
				if got != ctx || !slices.Equal(ids, []uint64{tc.peerID}) {
					t.Errorf("unexpected context or peer IDs: %v", ids)
				}
				return map[uint64]Peer{peer.ID: peer}, tc.peerErr
			})
			repo := chatRepoStub{create: func(got context.Context, userID, peerID uint64) (*Chat, bool, error) {
				writes++
				if got != ctx || userID != 101 || peerID != tc.peerID || lookups != 1 {
					t.Error("chat lookup must follow peer validation and use the original context and IDs")
				}
				return &chat, tc.created, tc.chatErr
			}}

			got, created, err := NewChatService(repo, peers).GetOrCreateDirect(ctx, 101, tc.peerID)
			if lookups != tc.lookups || writes != tc.writes || !errors.Is(err, tc.wantErr) {
				t.Fatalf("lookups=%d writes=%d err=%v, want %d, %d, %v", lookups, writes, err, tc.lookups, tc.writes, tc.wantErr)
			}
			if tc.wantErr != nil {
				if got != nil || created {
					t.Error("failed operation returned a chat or success flag")
				}
			} else if got == nil || *got != want || created != tc.created {
				t.Errorf("chat=%+v created=%v, want %+v, %v", got, created, want, tc.created)
			}
		})
	}
}

func TestChatServiceListChats(t *testing.T) {
	ctx := t.Context()
	chats := []Chat{
		{ID: 501, PeerID: 103, CreatedAt: time.Unix(10, 0).UTC()},
		{ID: 502, PeerID: 102, CreatedAt: time.Unix(20, 0).UTC()},
	}
	profiles := map[uint64]Peer{
		102: {ID: 102, Username: "d.kim"},
		103: {ID: 103, Username: "t.gasanov"},
	}
	want := []DirectChat{
		{ID: 501, Peer: profiles[103], CreatedAt: chats[0].CreatedAt},
		{ID: 502, Peer: profiles[102], CreatedAt: chats[1].CreatedAt},
	}
	var lists, lookups int
	repo := chatRepoStub{list: func(got context.Context, userID uint64) ([]Chat, error) {
		lists++
		if got != ctx || userID != 101 {
			t.Error("unexpected context or user ID")
		}
		return chats, nil
	}}
	peers := peersFunc(func(got context.Context, ids []uint64) (map[uint64]Peer, error) {
		lookups++
		if got != ctx || !slices.Equal(ids, []uint64{103, 102}) {
			t.Errorf("unexpected context or peer IDs: %v", ids)
		}
		return profiles, nil
	})
	got, err := NewChatService(repo, peers).ListChats(ctx, 101)
	if err != nil || lists != 1 || lookups != 1 || !slices.Equal(got, want) {
		t.Fatalf("lists=%d lookups=%d chats=%+v err=%v, want a single batch in repository order: %+v", lists, lookups, got, err, want)
	}
}

func TestChatServiceListChatsEmpty(t *testing.T) {
	repo := chatRepoStub{list: func(context.Context, uint64) ([]Chat, error) {
		return nil, nil
	}}
	got, err := NewChatService(repo, nil).ListChats(t.Context(), 101)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("chats=%#v err=%v, want an empty slice", got, err)
	}
}

func TestChatServiceListChatsErrors(t *testing.T) {
	failure := errors.New("storage unavailable")
	repo := chatRepoStub{list: func(context.Context, uint64) ([]Chat, error) {
		return nil, failure
	}}
	got, err := NewChatService(repo, nil).ListChats(t.Context(), 101)
	if got != nil || !errors.Is(err, failure) {
		t.Fatalf("repository failure: chats=%+v err=%v", got, err)
	}

	repo.list = func(context.Context, uint64) ([]Chat, error) {
		return []Chat{{ID: 501, PeerID: 102}, {ID: 502, PeerID: 103}}, nil
	}
	peers := peersFunc(func(context.Context, []uint64) (map[uint64]Peer, error) {
		return nil, failure
	})
	got, err = NewChatService(repo, peers).ListChats(t.Context(), 101)
	if got != nil || !errors.Is(err, failure) {
		t.Fatalf("identity failure: chats=%+v err=%v", got, err)
	}

	peers = func(context.Context, []uint64) (map[uint64]Peer, error) {
		return map[uint64]Peer{102: {ID: 102}}, nil
	}
	got, err = NewChatService(repo, peers).ListChats(t.Context(), 101)
	if got != nil || err == nil || errors.Is(err, ErrPeerNotFound) {
		t.Fatalf("missing profile in an existing chat must fail the entire list with an internal error: chats=%+v err=%v", got, err)
	}
}

func TestChatServiceCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	service := NewChatService(nil, nil)
	if chat, created, err := service.GetOrCreateDirect(ctx, 101, 102); chat != nil || created || !errors.Is(err, context.Canceled) {
		t.Fatalf("chat=%+v created=%v err=%v", chat, created, err)
	}
	if chats, err := service.ListChats(ctx, 101); chats != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("chats=%+v err=%v", chats, err)
	}
}
