package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/browser-copilot/backend/internal/llm"
	"github.com/browser-copilot/backend/internal/storage"
)

const defaultHistoryWindow = 20

// Manager assembles bounded LLM message context backed by SQLite or memory.
type Manager struct {
	mu         sync.Mutex
	store      storage.Store
	window     int
	inMem      map[string][]llm.Message
	inMemHints map[string]string
}

// NewManager creates a conversation Manager. If store is nil, an in-memory store is used.
func NewManager(store storage.Store, window int) *Manager {
	if window <= 0 {
		window = defaultHistoryWindow
	}
	return &Manager{
		store:      store,
		window:     window,
		inMem:      make(map[string][]llm.Message),
		inMemHints: make(map[string]string),
	}
}

// Append records a turn for sessionID.
func (m *Manager) Append(ctx context.Context, sessionID string, msg llm.Message) error {
	if m.store != nil {
		var toolCallsRaw json.RawMessage
		if len(msg.ToolCalls) > 0 {
			encoded, err := json.Marshal(msg.ToolCalls)
			if err != nil {
				return err
			}
			toolCallsRaw = encoded
		}
		return m.store.AppendMessage(ctx, storage.StoredMessage{
			SessionID:  sessionID,
			Role:       msg.Role,
			Content:    msg.Content,
			ToolCalls:  toolCallsRaw,
			ToolCallID: msg.ToolCallID,
			ToolName:   msg.ToolName,
		})
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.inMem[sessionID] = append(m.inMem[sessionID], msg)
	return nil
}

// BuildMessages returns systemPrompt followed by the recent history window for sessionID.
// Older tool results from previous user turns are compacted so stale element refs do not pollute context.
func (m *Manager) BuildMessages(ctx context.Context, sessionID, systemPrompt string) ([]llm.Message, error) {
	var history []llm.Message

	if m.store != nil {
		stored, err := m.store.ListRecentMessages(ctx, sessionID, m.window)
		if err != nil {
			return nil, err
		}
		for _, s := range stored {
			var toolCalls []llm.ToolCall
			if len(s.ToolCalls) > 0 {
				_ = json.Unmarshal(s.ToolCalls, &toolCalls)
			}
			history = append(history, llm.Message{
				Role:       s.Role,
				Content:    s.Content,
				ToolCalls:  toolCalls,
				ToolCallID: s.ToolCallID,
				ToolName:   s.ToolName,
			})
		}
	} else {
		m.mu.Lock()
		all := m.inMem[sessionID]
		start := 0
		if len(all) > m.window {
			start = len(all) - m.window
		}
		history = append(history, all[start:]...)
		m.mu.Unlock()
	}

	lastUserIdx := -1
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			lastUserIdx = i
			break
		}
	}

	out := make([]llm.Message, 0, len(history)+1)
	if systemPrompt != "" {
		out = append(out, llm.Message{Role: "system", Content: systemPrompt})
	}
	for i, msg := range history {
		if i < lastUserIdx {
			if msg.Role == "user" && strings.HasPrefix(msg.Content, "System check:") {
				continue
			}
			if msg.Role == "tool" {
				msg.Content = compactHistoricalToolResult(msg.ToolName, msg.Content)
			}
		}
		out = append(out, msg)
	}
	return out, nil
}

func compactHistoricalToolResult(toolName, content string) string {
	var actionLine, urlLine, titleLine string
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "Tool outcome: "):
			actionLine = strings.TrimPrefix(trimmed, "Tool outcome: ")
		case strings.HasPrefix(trimmed, "Action: "):
			actionLine = strings.TrimPrefix(trimmed, "Action: ")
		case strings.HasPrefix(trimmed, "URL: "):
			urlLine = strings.TrimPrefix(trimmed, "URL: ")
		case strings.HasPrefix(trimmed, "Title: "):
			titleLine = strings.TrimPrefix(trimmed, "Title: ")
		}
	}

	if actionLine != "" || urlLine != "" {
		parts := make([]string, 0, 3)
		if actionLine != "" {
			parts = append(parts, actionLine)
		}
		if titleLine != "" {
			parts = append(parts, titleLine)
		}
		if urlLine != "" {
			parts = append(parts, urlLine)
		}
		return fmt.Sprintf("[Previous %s result: %s]", toolName, strings.Join(parts, " | "))
	}

	if len(content) > 220 {
		return content[:220] + "... [compacted]"
	}
	return content
}

// GetSiteHintForURL returns any saved domain navigation hint matching rawURL.
func (m *Manager) GetSiteHintForURL(ctx context.Context, rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if m.store != nil {
		hint, err := m.store.GetSiteHint(ctx, host)
		if err == nil && hint != "" {
			return hint
		}
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.inMemHints[host]
}

// SaveSiteHint persists a reusable domain navigation hint.
func (m *Manager) SaveSiteHint(ctx context.Context, domain, hint string) error {
	host := strings.ToLower(strings.TrimSpace(domain))
	if m.store != nil {
		return m.store.SaveSiteHint(ctx, host, hint)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inMemHints[host] = hint
	return nil
}
