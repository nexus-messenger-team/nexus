package main

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/iliaatmazhitov/nexus/internal/identity"
	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

type profilesFunc func(context.Context, []uint64) ([]identity.Profile, error)

func (f profilesFunc) GetProfiles(ctx context.Context, ids []uint64) ([]identity.Profile, error) {
	return f(ctx, ids)
}

func TestPeerAdapterGetPeers(t *testing.T) {
	ctx := t.Context()
	calls := 0
	adapter := newPeerAdapter(profilesFunc(func(got context.Context, ids []uint64) ([]identity.Profile, error) {
		calls++
		if got != ctx || !slices.Equal(ids, []uint64{103, 999, 102}) {
			t.Errorf("unexpected context or profile IDs: %v", ids)
		}
		return []identity.Profile{
			{ID: 102, FirstName: "Дарья", LastName: "Ким", Username: "d.kim", Email: "darya@example.test"},
			{ID: 103, FirstName: "Тимур", LastName: "Гасанов", Username: "t.gasanov", Email: "timur@example.test"},
		}, nil
	}))
	want := map[uint64]messaging.Peer{
		102: {ID: 102, FirstName: "Дарья", LastName: "Ким", Username: "d.kim"},
		103: {ID: 103, FirstName: "Тимур", LastName: "Гасанов", Username: "t.gasanov"},
	}
	got, err := adapter.GetPeers(ctx, []uint64{103, 999, 102})
	if err != nil || calls != 1 || !maps.Equal(got, want) {
		t.Fatalf("calls=%d peers=%+v err=%v, want one lookup and %+v", calls, got, err, want)
	}
}

func TestPeerAdapterErrors(t *testing.T) {
	failure := errors.New("profile lookup failed")
	adapter := newPeerAdapter(profilesFunc(func(context.Context, []uint64) ([]identity.Profile, error) {
		return nil, failure
	}))
	if peers, err := adapter.GetPeers(t.Context(), []uint64{102}); peers != nil || !errors.Is(err, failure) {
		t.Fatalf("lookup failure: peers=%v err=%v", peers, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if peers, err := adapter.GetPeers(ctx, []uint64{102}); peers != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lookup: peers=%v err=%v", peers, err)
	}
}
