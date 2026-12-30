package messaging

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type MembershipChecker interface {
	IsMember(ctx context.Context, chatID, userID uint64) (bool, error)
}

type MessageService struct {
	messages MessageRepository
	chats    MembershipChecker
}

func NewMessageService(messages MessageRepository, chats MembershipChecker) *MessageService {
	return &MessageService{
		messages: messages,
		chats:    chats,
	}
}

func (s *MessageService) checkMembership(ctx context.Context, chatID, userID uint64) error {
	member, err := s.chats.IsMember(ctx, chatID, userID)
	if err != nil {
		return fmt.Errorf("messaging: check membership: %w", err)
	}

	if !member {
		return ErrChatUnavailable
	}

	return nil
}

func validateMessageText(text string) error {
	// PostgreSQL text не поддерживает нулевой байт.
	if !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return ErrInvalidMessageText
	}

	if strings.TrimSpace(text) == "" {
		return ErrEmptyMessage
	}

	if utf8.RuneCountInString(text) > MaxMessageLength {
		return ErrMessageTooLong
	}

	return nil
}

func (s *MessageService) SendMessage(ctx context.Context, userID, chatID uint64, text string) (*Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := s.checkMembership(ctx, chatID, userID); err != nil {
		return nil, err
	}

	if err := validateMessageText(text); err != nil {
		return nil, err
	}

	message, err := s.messages.Save(ctx, chatID, userID, text)
	if err != nil {
		return nil, fmt.Errorf("messaging: save message: %w", err)
	}

	return message, nil
}

func (s *MessageService) ListMessages(ctx context.Context, userID, chatID uint64, before *string, limit int) (*MessagePage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := s.checkMembership(ctx, chatID, userID); err != nil {
		return nil, err
	}

	if limit < 1 || limit > 100 {
		return nil, ErrInvalidMessageLimit
	}

	// Проверяем курсор только после проверки доступа к чату.
	var cursor *uint64
	if before != nil {
		value := *before

		if value == "" || value[0] == '0' {
			return nil, ErrInvalidMessageCursor
		}

		id, err := strconv.ParseUint(value, 10, 63)
		if err != nil {
			return nil, ErrInvalidMessageCursor
		}

		cursor = &id
	}

	messages, hasMore, err := s.messages.ListBefore(
		ctx,
		chatID,
		cursor,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("messaging: list messages: %w", err)
	}

	page := &MessagePage{
		Items: messages,
	}

	if hasMore && len(messages) > 0 {
		lastID := messages[len(messages)-1].ID
		page.NextBefore = &lastID
	}

	return page, nil
}
