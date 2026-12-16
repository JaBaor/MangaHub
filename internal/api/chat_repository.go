package api

import (
	"context"
	"database/sql"
	"errors"

	"mangahub/internal/contracts"
)

const maxRoomHistory = 200

// ChatRepository stores chat messages in the backend database so history is
// shared by every TUI and survives backend/client restarts.
type ChatRepository struct{ db *sql.DB }

func NewChatRepository(db *sql.DB) *ChatRepository { return &ChatRepository{db: db} }

func (r *ChatRepository) SaveChat(ctx context.Context, userID int64, username string, msg contracts.WSMessage) error {
	if userID <= 0 || username == "" || msg.Type != contracts.TypeChat || msg.Room == "" || msg.Text == "" || msg.TS <= 0 {
		return errors.New("invalid chat message")
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO chat_messages(room,user_id,username,text,created_at) VALUES(?,?,?,?,?)`, msg.Room, userID, username, msg.Text, msg.TS)
	return err
}

func (r *ChatRepository) ListChat(ctx context.Context, room string, limit int) ([]contracts.WSMessage, error) {
	if room == "" {
		return nil, errors.New("room is required")
	}
	if limit < 1 || limit > maxRoomHistory {
		limit = maxRoomHistory
	}
	rows, err := r.db.QueryContext(ctx, `SELECT room,username,text,created_at FROM chat_messages WHERE room=? ORDER BY id DESC LIMIT ?`, room, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := make([]contracts.WSMessage, 0)
	for rows.Next() {
		var m contracts.WSMessage
		m.Type = contracts.TypeChat
		if err := rows.Scan(&m.Room, &m.User, &m.Text, &m.TS); err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return messages, nil
}
