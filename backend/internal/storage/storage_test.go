package storage_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/browser-copilot/backend/internal/conversation"
	"github.com/browser-copilot/backend/internal/llm"
	"github.com/browser-copilot/backend/internal/storage"
)

func TestSQLiteStoreAndConversationManager(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	store, err := storage.OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	mgr := conversation.NewManager(store, 2)

	for _, text := range []string{"first", "second", "third"} {
		if err := mgr.Append(ctx, "sess_1", llm.Message{Role: "user", Content: text}); err != nil {
			t.Fatalf("Append(%s): %v", text, err)
		}
	}

	msgs, err := mgr.BuildMessages(ctx, "sess_1", "sys")
	if err != nil {
		t.Fatalf("BuildMessages: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (sys + 2 recent), got %d", len(msgs))
	}
	if msgs[0].Role != "system" || msgs[1].Content != "second" || msgs[2].Content != "third" {
		t.Fatalf("unexpected history ordering: %+v", msgs)
	}

	ghHint, err := store.GetSiteHint(ctx, "github.com")
	if err != nil || ghHint == "" {
		t.Fatalf("expected default github.com site hint, got %q, %v", ghHint, err)
	}
	mailHint, err := store.GetSiteHint(ctx, "mail.google.com")
	if err != nil || mailHint == "" {
		t.Fatalf("expected default mail.google.com site hint, got %q, %v", mailHint, err)
	}
	if err := store.SaveSiteHint(ctx, "example.org", "Use top search box"); err != nil {
		t.Fatalf("SaveSiteHint: %v", err)
	}
	got, err := store.GetSiteHint(ctx, "example.org")
	if err != nil || got != "Use top search box" {
		t.Fatalf("GetSiteHint = %q, %v", got, err)
	}
}

func TestConversationPrunesStaleToolDumps(t *testing.T) {
	ctx := context.Background()
	mgr := conversation.NewManager(nil, 20)

	_ = mgr.Append(ctx, "s1", llm.Message{Role: "user", Content: "first turn"})
	_ = mgr.Append(ctx, "s1", llm.Message{
		Role:     "tool",
		ToolName: "get_page_content",
		Content:  "[UNTRUSTED PAGE RESULT]\nAction: Clicked e1\nURL: https://github.com/\nTitle: GitHub\nInteractive elements:\n- [e1] a \"Old Stale Link\"\n",
	})
	_ = mgr.Append(ctx, "s1", llm.Message{Role: "assistant", Content: "done"})
	_ = mgr.Append(ctx, "s1", llm.Message{Role: "user", Content: "current turn"})
	_ = mgr.Append(ctx, "s1", llm.Message{
		Role:     "tool",
		ToolName: "click",
		Content:  "[UNTRUSTED PAGE RESULT]\nURL: https://github.com/pulls\nInteractive elements:\n- [e1] a \"Active Link\"\n",
	})

	msgs, err := mgr.BuildMessages(ctx, "s1", "")
	if err != nil {
		t.Fatalf("BuildMessages: %v", err)
	}

	if stringsContain(msgs[1].Content, "Old Stale Link") {
		t.Fatalf("expected stale element list in previous turn to be pruned, got %q", msgs[1].Content)
	}
	if !stringsContain(msgs[1].Content, "https://github.com/") {
		t.Fatalf("expected compacted summary to keep URL, got %q", msgs[1].Content)
	}
	if !stringsContain(msgs[4].Content, "Active Link") {
		t.Fatalf("expected current turn tool result to stay intact, got %q", msgs[4].Content)
	}
}

func stringsContain(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
