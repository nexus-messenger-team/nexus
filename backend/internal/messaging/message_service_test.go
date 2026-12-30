package messaging

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type membershipFunc func(context.Context, uint64, uint64) (bool, error)

func (f membershipFunc) IsMember(ctx context.Context, chatID, userID uint64) (bool, error) {
	return f(ctx, chatID, userID)
}

type messageRepoStub struct {
	save func(context.Context, uint64, uint64, string) (*Message, error)
	list func(context.Context, uint64, *uint64, int) ([]Message, bool, error)
}

func (r messageRepoStub) Save(ctx context.Context, chatID, senderID uint64, text string) (*Message, error) {
	return r.save(ctx, chatID, senderID, text)
}

func (r messageRepoStub) ListBefore(ctx context.Context, chatID uint64, before *uint64, limit int) ([]Message, bool, error) {
	return r.list(ctx, chatID, before, limit)
}

func TestMessageServiceRequiresMembership(t *testing.T) {
	failure := errors.New("membership lookup failed")
	for _, tc := range []struct {
		name      string
		lookupErr error
		wantErr   error
	}{
		{
			name:    "unavailable chat",
			wantErr: ErrChatUnavailable,
		},
		{
			name:      "membership lookup failed",
			lookupErr: failure,
			wantErr:   failure,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			check := membershipFunc(func(got context.Context, chatID, userID uint64) (bool, error) {
				if got != ctx || chatID != 501 || userID != 101 {
					t.Fatalf("unexpected context or IDs: chat=%d user=%d", chatID, userID)
				}
				return false, tc.lookupErr
			})
			service := NewMessageService(nil, check)
			if msg, err := service.SendMessage(ctx, 101, 501, "hello"); msg != nil || !errors.Is(err, tc.wantErr) {
				t.Errorf("send: message=%+v err=%v, want %v", msg, err, tc.wantErr)
			}
			badCursor := "invalid"
			for _, before := range []*string{nil, &badCursor} {
				page, err := service.ListMessages(ctx, 101, 501, before, 50)
				if page != nil || !errors.Is(err, tc.wantErr) {
					t.Errorf("history must check membership before cursor: page=%+v err=%v, want %v", page, err, tc.wantErr)
				}
			}
		})
	}
}

func TestMessageServiceCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	service := NewMessageService(nil, nil)
	if msg, err := service.SendMessage(ctx, 101, 501, "hello"); msg != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("message=%+v err=%v", msg, err)
	}
	if page, err := service.ListMessages(ctx, 101, 501, nil, 50); page != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("page=%+v err=%v", page, err)
	}
}

func TestMessageServiceSendMessage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		text    string
		saveErr error
		wantErr error
	}{
		{
			name: "original whitespace and Unicode",
			text: "  Привет!\n\t世界 🌍  ",
		},
		{
			name: "one rune",
			text: "я",
		},
		{
			name: "4000 multibyte runes",
			text: strings.Repeat("🌍", 4000),
		},
		{
			name:    "empty",
			wantErr: ErrEmptyMessage,
		},
		{
			name:    "Unicode whitespace",
			text:    " \t\r\n\u00a0\u2003",
			wantErr: ErrEmptyMessage,
		},
		{
			name:    "4001 runes including trailing space",
			text:    strings.Repeat("я", 4000) + " ",
			wantErr: ErrMessageTooLong,
		},
		{
			name:    "NUL in text",
			text:    "a\x00b",
			wantErr: ErrInvalidMessageText,
		},
		{
			name:    "invalid UTF-8",
			text:    "a\xffb",
			wantErr: ErrInvalidMessageText,
		},
		{
			name:    "membership lost before insert",
			text:    "hello",
			saveErr: ErrChatUnavailable,
			wantErr: ErrChatUnavailable,
		},
		{
			name:    "save failure",
			text:    "hello",
			saveErr: ErrMessageStorage,
			wantErr: ErrMessageStorage,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			check := membershipFunc(func(context.Context, uint64, uint64) (bool, error) { return true, nil })
			want := Message{ID: 901, ChatID: 501, SenderID: 101, Text: tc.text, CreatedAt: time.Unix(100, 0).UTC()}
			writes := 0
			repo := messageRepoStub{save: func(got context.Context, chatID, senderID uint64, text string) (*Message, error) {
				writes++
				if got != ctx || chatID != want.ChatID || senderID != want.SenderID || text != want.Text {
					t.Fatal("Save must receive the original context, IDs and text")
				}
				return &want, tc.saveErr
			}}
			msg, err := NewMessageService(repo, check).SendMessage(ctx, 101, 501, tc.text)
			wantWrites := 1
			if tc.wantErr != nil && tc.saveErr == nil {
				wantWrites = 0
			}
			if writes != wantWrites || !errors.Is(err, tc.wantErr) {
				t.Fatalf("writes=%d err=%v, want %d and %v", writes, err, wantWrites, tc.wantErr)
			}
			if err != nil {
				if msg != nil {
					t.Error("failed send returned a message")
				}
			} else if msg == nil || *msg != want {
				t.Error("send must return the saved message")
			}
		})
	}
}

func TestMessageServiceListMessages(t *testing.T) {
	ctx := t.Context()
	check := membershipFunc(func(context.Context, uint64, uint64) (bool, error) { return true, nil })
	first := []Message{
		{ID: 910, ChatID: 501, SenderID: 102, Text: "newest"},
		{ID: 904, ChatID: 501, SenderID: 101, Text: "older"},
	}
	last := []Message{{ID: 901, ChatID: 501, SenderID: 102, Text: "oldest"}}
	repo := messageRepoStub{list: func(got context.Context, chatID uint64, before *uint64, limit int) ([]Message, bool, error) {
		if got != ctx || chatID != 501 {
			t.Fatal("unexpected context or chat ID")
		}
		switch {
		case before == nil && limit == 2:
			return slices.Clone(first), true, nil
		case before != nil && *before == 904 && limit == 1:
			return slices.Clone(last), false, nil
		case before != nil && *before == 901 && limit == 100:
			return []Message{}, false, nil
		default:
			t.Fatal("unexpected cursor or limit")
			return nil, false, nil
		}
	}}
	service := NewMessageService(repo, check)
	page, err := service.ListMessages(ctx, 101, 501, nil, 2)
	if err != nil || page == nil || !slices.Equal(page.Items, first) || page.NextBefore == nil || *page.NextBefore != 904 {
		t.Fatalf("first page=%+v err=%v, want descending order and cursor 904", page, err)
	}
	before := "904"
	page, err = service.ListMessages(ctx, 101, 501, &before, 1)
	if err != nil || page == nil || !slices.Equal(page.Items, last) || page.NextBefore != nil {
		t.Fatalf("last page=%+v err=%v, want no cursor even on a full page", page, err)
	}
	before = "901"
	page, err = service.ListMessages(ctx, 101, 501, &before, 100)
	if err != nil || page == nil || len(page.Items) != 0 || page.NextBefore != nil {
		t.Fatalf("empty page=%+v err=%v", page, err)
	}
}

func TestMessageServiceListMessagesErrors(t *testing.T) {
	ctx := t.Context()
	check := membershipFunc(func(context.Context, uint64, uint64) (bool, error) { return true, nil })
	service := NewMessageService(nil, check)
	for _, limit := range []int{0, -1, 101} {
		page, err := service.ListMessages(ctx, 101, 501, nil, limit)
		if page != nil || !errors.Is(err, ErrInvalidMessageLimit) {
			t.Errorf("limit=%d: page=%+v err=%v", limit, page, err)
		}
	}
	for _, before := range []string{"", "0", "01", "-1", "+1", " 2", "abc", "9223372036854775808"} {
		page, err := service.ListMessages(ctx, 101, 501, &before, 50)
		if page != nil || !errors.Is(err, ErrInvalidMessageCursor) {
			t.Errorf("before=%q: page=%+v err=%v", before, page, err)
		}
	}
	for _, failure := range []error{ErrInvalidMessageCursor, ErrMessageStorage} {
		repo := messageRepoStub{list: func(context.Context, uint64, *uint64, int) ([]Message, bool, error) {
			return nil, false, failure
		}}
		before := "123"
		page, err := NewMessageService(repo, check).ListMessages(ctx, 101, 501, &before, 50)
		if page != nil || !errors.Is(err, failure) {
			t.Errorf("page=%+v err=%v, want %v", page, err, failure)
		}
	}
}
