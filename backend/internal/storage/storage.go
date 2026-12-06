package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// StoredMessage represents a persisted conversation turn in SQLite.
type StoredMessage struct {
	ID         int64
	SessionID  string
	Role       string
	Content    string
	ToolCalls  json.RawMessage
	ToolCallID string
	ToolName   string
	CreatedAt  time.Time
}

// Store defines conversation persistence operations.
type Store interface {
	AppendMessage(ctx context.Context, msg StoredMessage) error
	ListRecentMessages(ctx context.Context, sessionID string, limit int) ([]StoredMessage, error)
	ClearSession(ctx context.Context, sessionID string) error
	Close() error
}

// SQLiteStore persists sessions and conversation history in SQLite.
type SQLiteStore struct {
	db *sql.DB
}

// OpenSQLite opens (or creates) a SQLite database at path and applies migrations.
func OpenSQLite(path string) (*SQLiteStore, error) {
	if path == "" {
		path = "copilot.db"
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", path, err)
	}
	// SQLite handles concurrent readers best with single-writer serialization.
	db.SetMaxOpenConns(1)

	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &SQLiteStore{db: db}, nil
}

func migrate(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	role TEXT NOT NULL,
	content TEXT NOT NULL,
	tool_calls_json TEXT,
	tool_call_id TEXT,
	tool_name TEXT,
	created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_messages_session_id ON messages(session_id, id);
`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("migrate sqlite schema: %w", err)
	}
	return nil
}

// AppendMessage stores a single conversation turn.
func (s *SQLiteStore) AppendMessage(ctx context.Context, msg StoredMessage) error {
	var toolCallsStr *string
	if len(msg.ToolCalls) > 0 {
		v := string(msg.ToolCalls)
		toolCallsStr = &v
	}
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO messages (session_id, role, content, tool_calls_json, tool_call_id, tool_name) VALUES (?, ?, ?, ?, ?, ?)`,
		msg.SessionID,
		msg.Role,
		msg.Content,
		toolCallsStr,
		msg.ToolCallID,
		msg.ToolName,
	)
	if err != nil {
		return fmt.Errorf("insert message: %w", err)
	}
	return nil
}

// ListRecentMessages returns up to limit messages for sessionID in chronological order.
func (s *SQLiteStore) ListRecentMessages(ctx context.Context, sessionID string, limit int) ([]StoredMessage, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, session_id, role, content, COALESCE(tool_calls_json, ''), COALESCE(tool_call_id, ''), COALESCE(tool_name, ''), created_at
		 FROM (
			SELECT id, session_id, role, content, tool_calls_json, tool_call_id, tool_name, created_at
			FROM messages
			WHERE session_id = ?
			ORDER BY id DESC
			LIMIT ?
		 )
		 ORDER BY id ASC`,
		sessionID,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	defer rows.Close()

	var out []StoredMessage
	for rows.Next() {
		var m StoredMessage
		var toolCallsStr string
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &toolCallsStr, &m.ToolCallID, &m.ToolName, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		if toolCallsStr != "" {
			m.ToolCalls = json.RawMessage(toolCallsStr)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	return out, nil
}

// ClearSession removes all persisted messages for sessionID.
func (s *SQLiteStore) ClearSession(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE session_id = ?`, sessionID)
	if err != nil {
		return fmt.Errorf("clear session messages: %w", err)
	}
	return nil
}

// Close closes the underlying SQLite connection.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}
