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

// Store defines conversation and domain-memory persistence operations.
type Store interface {
	AppendMessage(ctx context.Context, msg StoredMessage) error
	ListRecentMessages(ctx context.Context, sessionID string, limit int) ([]StoredMessage, error)
	ClearSession(ctx context.Context, sessionID string) error
	GetSiteHint(ctx context.Context, domain string) (string, error)
	SaveSiteHint(ctx context.Context, domain, hint string) error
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

CREATE TABLE IF NOT EXISTS site_hints (
	domain TEXT PRIMARY KEY,
	hint TEXT NOT NULL,
	updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("migrate sqlite schema: %w", err)
	}

	defaults := map[string]string{
		"github.com":      "Profile is under the [account/profile menu] button -> immediately click 'Profile' in [overlay]. To find a specific user repository, open Repositories (?tab=repositories) and use find_elements(repo) or type into 'Find a repository...'—never click an unrelated repo. Quick search: click search dialog button, then type in [overlay] input.",
		"www.youtube.com": "Type search queries into the [typeable] search box with press_enter: true. To play a video, click the primary title link in Result Cards (never Action menu).",
		"www.google.com":  "On Google Maps (/maps), type place/nearby queries into the [typeable] search input with press_enter: true, then read Result Cards or Page text before answering.",
		"mail.google.com": "Draft Email Skill: (1) Click 'Compose' if Compose is not open. (2) ONLY fill fields the user specified or asked to write—NEVER invent placeholder emails like recipient@example.com; if no recipient/content was given, open Compose and ask briefly. (3) Always check the LATEST [overlay] elements for exact [typeable] refs ('To recipients' with press_enter=true, 'Subject', and 'Message Body')—never reuse stale refs. Type plain text in Message Body (no markdown fences or 'Subject:' prefix). (4) Never click Send unless explicitly asked.",
	}
	for domain, hint := range defaults {
		_, _ = db.Exec(`INSERT OR IGNORE INTO site_hints (domain, hint) VALUES (?, ?)`, domain, hint)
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

// GetSiteHint retrieves a stored navigation hint for a normalized host/domain.
func (s *SQLiteStore) GetSiteHint(ctx context.Context, domain string) (string, error) {
	var hint string
	err := s.db.QueryRowContext(ctx, `SELECT hint FROM site_hints WHERE domain = ?`, domain).Scan(&hint)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("query site hint: %w", err)
	}
	return hint, nil
}

// SaveSiteHint stores or updates a domain navigation hint.
func (s *SQLiteStore) SaveSiteHint(ctx context.Context, domain, hint string) error {
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO site_hints (domain, hint, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(domain) DO UPDATE SET hint = excluded.hint, updated_at = CURRENT_TIMESTAMP`,
		domain,
		hint,
	)
	if err != nil {
		return fmt.Errorf("upsert site hint: %w", err)
	}
	return nil
}

// Close closes the underlying SQLite connection.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}
