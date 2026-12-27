package api

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestUserIDFromContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  context.Context
		id   uint64
		ok   bool
	}{
		{
			name: "missing",
			ctx:  t.Context(),
		},
		{
			name: "wrong type",
			ctx:  context.WithValue(t.Context(), userIDKey{}, "101"),
		},
		{
			name: "zero",
			ctx:  withUserID(t.Context(), 0),
		},
		{
			name: "valid",
			ctx:  withUserID(t.Context(), 101),
			id:   101,
			ok:   true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, ok := userIDFromContext(tc.ctx)
			if id != tc.id || ok != tc.ok {
				t.Fatalf("userIDFromContext = (%d, %t), want (%d, %t)", id, ok, tc.id, tc.ok)
			}
		})
	}
}

func TestWithUserIDPreservesParent(t *testing.T) {
	type parentKey struct{}
	parent, cancel := context.WithTimeout(context.WithValue(t.Context(), parentKey{}, "request-123"), time.Minute)
	defer cancel()

	child := withUserID(parent, 101)
	if _, ok := userIDFromContext(parent); ok {
		t.Error("parent context must not gain a user ID")
	}
	if id, ok := userIDFromContext(child); !ok || id != 101 {
		t.Fatalf("child user ID = (%d, %t)", id, ok)
	}
	if child.Value(parentKey{}) != "request-123" {
		t.Error("parent value lost")
	}
	parentDeadline, _ := parent.Deadline()
	childDeadline, ok := child.Deadline()
	if !ok || !childDeadline.Equal(parentDeadline) {
		t.Error("parent deadline lost")
	}
	cancel()
	if !errors.Is(child.Err(), context.Canceled) {
		t.Error("child must inherit cancellation")
	}
}
