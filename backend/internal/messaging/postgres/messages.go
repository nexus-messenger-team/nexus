package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

type MessageRepository struct {
	pool *pgxpool.Pool
}

func NewMessageRepository(pool *pgxpool.Pool) *MessageRepository {
	return &MessageRepository{pool: pool}
}

var _ messaging.MessageRepository = (*MessageRepository)(nil)

func (r *MessageRepository) Save(ctx context.Context, chatID, senderID uint64, text string) (*messaging.Message, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, messageQueryError(ctx, "begin save")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Блокировка до INSERT не позволяет следующей отправке в этот чат
	// получить ID раньше фиксации текущего сообщения.
	var lockedID uint64
	err = tx.QueryRow(ctx, `
		SELECT c.id FROM chats AS c
		WHERE c.id = $1 AND EXISTS (
			SELECT 1 FROM chat_members WHERE chat_id = c.id AND user_id = $2
		)
		FOR UPDATE OF c`, chatID, senderID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, messaging.ErrChatUnavailable
	}
	if err != nil {
		return nil, messageQueryError(ctx, "lock chat for")
	}

	message := messaging.Message{ChatID: chatID, SenderID: senderID, Text: text}
	if err := tx.QueryRow(ctx, `
		INSERT INTO messages (chat_id, sender_id, text)
		VALUES ($1, $2, $3)
		RETURNING id, created_at`, chatID, senderID, text).
		Scan(&message.ID, &message.CreatedAt); err != nil {
		return nil, messageQueryError(ctx, "insert")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, messageQueryError(ctx, "commit")
	}
	message.CreatedAt = message.CreatedAt.UTC()
	return &message, nil
}

// Сервис проверяет членство до запроса истории и проверки курсора.
func (r *MessageRepository) ListBefore(ctx context.Context, chatID uint64, before *uint64, limit int) ([]messaging.Message, bool, error) {
	if limit < 1 || limit > 100 {
		return nil, false, messaging.ErrInvalidMessageLimit
	}

	const selectMessages = `
		SELECT id, chat_id, sender_id, text, created_at
		FROM messages WHERE chat_id = $1`
	var rows pgx.Rows
	var err error
	if before == nil {
		rows, err = r.pool.Query(ctx, selectMessages+` ORDER BY id DESC LIMIT $2`, chatID, limit+1)
	} else {
		if *before == 0 || *before > math.MaxInt64 {
			return nil, false, messaging.ErrInvalidMessageCursor
		}
		var exists bool
		if err := r.pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM messages WHERE chat_id = $1 AND id = $2)`,
			chatID, *before).Scan(&exists); err != nil {
			return nil, false, messageQueryError(ctx, "validate cursor for")
		}
		if !exists {
			return nil, false, messaging.ErrInvalidMessageCursor
		}
		rows, err = r.pool.Query(ctx, selectMessages+` AND id < $2 ORDER BY id DESC LIMIT $3`, chatID, *before, limit+1)
	}
	if err != nil {
		return nil, false, messageQueryError(ctx, "list")
	}
	defer rows.Close()

	messages := make([]messaging.Message, 0, limit+1)
	for rows.Next() {
		var message messaging.Message
		if err := rows.Scan(&message.ID, &message.ChatID, &message.SenderID, &message.Text, &message.CreatedAt); err != nil {
			return nil, false, messageQueryError(ctx, "read")
		}
		message.CreatedAt = message.CreatedAt.UTC()
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, false, messageQueryError(ctx, "list")
	}

	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[:limit]
	}
	return messages, hasMore, nil
}

// Ошибки PostgreSQL могут содержать исходный текст сообщения.
func messageQueryError(ctx context.Context, operation string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("postgres: %s message: %w", operation, err)
	}
	return fmt.Errorf("postgres: %s message: %w", operation, messaging.ErrMessageStorage)
}
