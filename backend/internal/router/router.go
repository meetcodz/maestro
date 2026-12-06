package router

import (
	"strings"

	"github.com/browser-copilot/backend/internal/tools"
)

// IntentKind identifies the deterministic route chosen for user input.
type IntentKind string

const (
	IntentTool    IntentKind = "tool"
	IntentHelp    IntentKind = "help"
	IntentUnknown IntentKind = "unknown"
)

// Decision is the output of deterministic command routing.
type Decision struct {
	Kind     IntentKind
	ToolName string
	Args     tools.Arguments
}

var navigatePrefixes = []string{
	"open new tab ",
	"navigate to ",
	"go to ",
	"goto ",
	"visit ",
	"open ",
}

var googlePrefixes = []string{
	"google ",
}

// Route maps unambiguous direct URL commands and explicit "google ..." queries to fast-path actions.
// Commands like "search for ...", "find ...", or "open my profile" fall through to the page-aware LLM.
func Route(input string) Decision {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return Decision{Kind: IntentUnknown}
	}
	lower := strings.ToLower(trimmed)

	if lower == "help" || lower == "?" || lower == "commands" {
		return Decision{Kind: IntentHelp}
	}
	if lower == "go back" || lower == "back" || lower == "previous page" {
		return Decision{Kind: IntentTool, ToolName: tools.ToolGoBack}
	}
	if lower == "new tab" || lower == "open new tab" || lower == "open a new tab" || lower == "go to new tab" {
		return Decision{Kind: IntentTool, ToolName: tools.ToolNewTab}
	}

	for _, prefix := range navigatePrefixes {
		if strings.HasPrefix(lower, prefix) {
			target := strings.TrimSpace(trimmed[len(prefix):])
			if target == "" || !looksLikeDirectURL(target) {
				return Decision{Kind: IntentUnknown}
			}
			return Decision{
				Kind:     IntentTool,
				ToolName: tools.ToolNavigate,
				Args:     tools.Arguments{URL: target, NewTab: prefix == "open new tab "},
			}
		}
	}

	for _, prefix := range googlePrefixes {
		if strings.HasPrefix(lower, prefix) {
			query := strings.TrimSpace(trimmed[len(prefix):])
			if query == "" {
				return Decision{Kind: IntentUnknown}
			}
			return Decision{
				Kind:     IntentTool,
				ToolName: tools.ToolSearch,
				Args:     tools.Arguments{Query: query},
			}
		}
	}

	// Bare URL (e.g. "https://github.com" or "github.com")
	if looksLikeDirectURL(trimmed) {
		return Decision{
			Kind:     IntentTool,
			ToolName: tools.ToolNavigate,
			Args:     tools.Arguments{URL: trimmed},
		}
	}

	return Decision{Kind: IntentUnknown}
}

func looksLikeDirectURL(target string) bool {
	if strings.ContainsAny(target, " \t") {
		return false
	}
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return true
	}
	if strings.HasPrefix(lower, "localhost") || strings.HasPrefix(lower, "127.0.0.1") {
		return true
	}
	dotIdx := strings.IndexByte(target, '.')
	return dotIdx > 0 && dotIdx < len(target)-1
}
