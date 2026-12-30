package main

import (
	"context"
	"fmt"

	"github.com/iliaatmazhitov/nexus/internal/identity"
	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

type profileGetter interface {
	GetProfiles(ctx context.Context, ids []uint64) ([]identity.Profile, error)
}

type peerAdapter struct {
	profiles profileGetter
}

func newPeerAdapter(profiles profileGetter) *peerAdapter {
	return &peerAdapter{
		profiles: profiles,
	}
}

func (a *peerAdapter) GetPeers(ctx context.Context, ids []uint64) (map[uint64]messaging.Peer, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("context err: %w", err)
	}

	profiles, err := a.profiles.GetProfiles(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("get profiles: %w", err)
	}

	peers := make(map[uint64]messaging.Peer, len(profiles))

	for _, profile := range profiles {
		peers[profile.ID] = messaging.Peer{
			ID:        profile.ID,
			FirstName: profile.FirstName,
			LastName:  profile.LastName,
			Username:  profile.Username,
		}
	}
	return peers, nil
}
