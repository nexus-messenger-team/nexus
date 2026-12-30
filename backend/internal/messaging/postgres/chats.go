package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iliaatmazhitov/nexus/internal/messaging"
)

type ChatRepository struct {
	pool *pgxpool.Pool
}

func NewChatRepository(pool *pgxpool.Pool) *ChatRepository {
	return &ChatRepository{pool: pool}
}

var _ messaging.ChatRepository = (*ChatRepository)(nil)

func (r *ChatRepository) GetOrCreateDirect(ctx context.Context, userID, peerID uint64) (*messaging.Chat, bool, error) {
	if userID == peerID {
		return nil, false, messaging.ErrSelfChat
	}

	lowID, highID := min(userID, peerID), max(userID, peerID)
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, false, fmt.Errorf("postgres: begin direct chat transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	chat := messaging.Chat{PeerID: peerID}
	err = tx.QueryRow(ctx, `
		INSERT INTO chats (user_low_id, user_high_id)
		VALUES ($1, $2)
		ON CONFLICT (user_low_id, user_high_id) DO NOTHING
		RETURNING id, created_at`, lowID, highID).
		Scan(&chat.ID, &chat.CreatedAt)
	created := err == nil

	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Отдельный запрос видит чат, зафиксированный конкурентной транзакцией.
		if err := tx.QueryRow(ctx, `
			SELECT id, created_at FROM chats
			WHERE user_low_id = $1 AND user_high_id = $2`, lowID, highID).
			Scan(&chat.ID, &chat.CreatedAt); err != nil {
			return nil, false, fmt.Errorf("postgres: find direct chat: %w", err)
		}
	case err != nil:
		return nil, false, fmt.Errorf("postgres: create direct chat: %w", err)
	default:
		if _, err := tx.Exec(ctx, `
			INSERT INTO chat_members (chat_id, user_id, slot)
			VALUES ($1, $2, 1), ($1, $3, 2)`, chat.ID, lowID, highID); err != nil {
			return nil, false, fmt.Errorf("postgres: add chat members: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, false, fmt.Errorf("postgres: commit direct chat transaction: %w", err)
	}
	chat.CreatedAt = chat.CreatedAt.UTC()
	return &chat, created, nil
}

func (r *ChatRepository) ListByUser(ctx context.Context, userID uint64) ([]messaging.Chat, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT c.id,
		       CASE WHEN c.user_low_id = $1 THEN c.user_high_id ELSE c.user_low_id END,
		       c.created_at
		FROM chat_members AS m
		JOIN chats AS c ON c.id = m.chat_id
		WHERE m.user_id = $1
		ORDER BY COALESCE((
			SELECT msg.created_at
			FROM messages AS msg
			WHERE msg.chat_id = c.id
			ORDER BY msg.id DESC
			LIMIT 1
		), c.created_at) DESC, c.id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list direct chats: %w", err)
	}
	defer rows.Close()

	chats := make([]messaging.Chat, 0)
	for rows.Next() {
		var chat messaging.Chat
		if err := rows.Scan(&chat.ID, &chat.PeerID, &chat.CreatedAt); err != nil {
			return nil, fmt.Errorf("postgres: read direct chat: %w", err)
		}
		chat.CreatedAt = chat.CreatedAt.UTC()
		chats = append(chats, chat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list direct chats: %w", err)
	}
	return chats, nil
}

func (r *ChatRepository) IsMember(ctx context.Context, chatID, userID uint64) (bool, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM chat_members WHERE chat_id = $1 AND user_id = $2
		)`, chatID, userID).Scan(&exists); err != nil {
		return false, fmt.Errorf("postgres: check chat membership: %w", err)
	}
	return exists, nil
}
