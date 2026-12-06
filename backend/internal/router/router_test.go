package router_test

import (
	"testing"

	"github.com/browser-copilot/backend/internal/router"
	"github.com/browser-copilot/backend/internal/tools"
)

func TestRoute(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantKind router.IntentKind
		wantTool string
		wantURL  string
		wantQ    string
		wantNew  bool
	}{
		{
			name:     "open github.com",
			input:    "open github.com",
			wantKind: router.IntentTool,
			wantTool: tools.ToolNavigate,
			wantURL:  "github.com",
		},
		{
			name:     "open new tab",
			input:    "open new tab news.ycombinator.com",
			wantKind: router.IntentTool,
			wantTool: tools.ToolNavigate,
			wantURL:  "news.ycombinator.com",
			wantNew:  true,
		},
		{
			name:     "open my profile goes to LLM",
			input:    "open my profile",
			wantKind: router.IntentUnknown,
		},
		{
			name:     "go to new tab fast-path",
			input:    "go to new tab",
			wantKind: router.IntentTool,
			wantTool: tools.ToolNewTab,
		},
		{
			name:     "bare url",
			input:    "https://go.dev/doc/",
			wantKind: router.IntentTool,
			wantTool: tools.ToolNavigate,
			wantURL:  "https://go.dev/doc/",
		},
		{
			name:     "explicit google query",
			input:    "google golang websocket",
			wantKind: router.IntentTool,
			wantTool: tools.ToolSearch,
			wantQ:    "golang websocket",
		},
		{
			name:     "search query goes to page-aware LLM",
			input:    "search for kubeflow",
			wantKind: router.IntentUnknown,
		},
		{
			name:     "find pull requests goes to page-aware LLM",
			input:    "find my open pull requests",
			wantKind: router.IntentUnknown,
		},
		{
			name:     "help",
			input:    "help",
			wantKind: router.IntentHelp,
		},
		{
			name:     "unknown freeform",
			input:    "summarize this page for me",
			wantKind: router.IntentUnknown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := router.Route(tc.input)
			if d.Kind != tc.wantKind {
				t.Fatalf("Kind = %q, want %q", d.Kind, tc.wantKind)
			}
			if d.ToolName != tc.wantTool {
				t.Fatalf("ToolName = %q, want %q", d.ToolName, tc.wantTool)
			}
			if d.Args.URL != tc.wantURL {
				t.Fatalf("URL = %q, want %q", d.Args.URL, tc.wantURL)
			}
			if d.Args.Query != tc.wantQ {
				t.Fatalf("Query = %q, want %q", d.Args.Query, tc.wantQ)
			}
			if d.Args.NewTab != tc.wantNew {
				t.Fatalf("NewTab = %v, want %v", d.Args.NewTab, tc.wantNew)
			}
		})
	}
}
