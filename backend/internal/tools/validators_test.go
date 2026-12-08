package tools_test

import (
	"testing"

	"github.com/browser-copilot/backend/internal/tools"
)

func TestValidateNavigateURL(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "bare domain", input: "github.com", want: "https://github.com"},
		{name: "https url", input: "https://github.com/openai", want: "https://github.com/openai"},
		{name: "localhost without scheme", input: "localhost:3000/test", want: "http://localhost:3000/test"},
		{name: "reject javascript scheme", input: "javascript:alert(1)", wantErr: true},
		{name: "reject mixed case javascript", input: "JaVaScRiPt:alert(1)", wantErr: true},
		{name: "reject data scheme", input: "data:text/html,<script>", wantErr: true},
		{name: "reject file scheme", input: "file:///etc/passwd", wantErr: true},
		{name: "reject empty", input: "   ", wantErr: true},
		{name: "reject credentials", input: "https://user:pass@example.com", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tools.ValidateNavigateURL(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateElementRefAndScroll(t *testing.T) {
	if got, err := tools.ValidateElementRef("e12"); err != nil || got != "e12" {
		t.Fatalf("expected e12 valid, got %q, %v", got, err)
	}
	if got, err := tools.ValidateElementRef("[e13]"); err != nil || got != "e13" {
		t.Fatalf("expected [e13] normalized to e13, got %q, %v", got, err)
	}
	if _, err := tools.ValidateElementRef("document.body"); err == nil {
		t.Fatalf("expected invalid element_ref to fail")
	}
	if got, err := tools.ValidateScrollDirection(" DOWN "); err != nil || got != "down" {
		t.Fatalf("expected down, got %q, %v", got, err)
	}
	if _, err := tools.ValidateScrollDirection("sideways"); err == nil {
		t.Fatalf("expected invalid scroll direction to fail")
	}
}

func TestValidateNewAndUpgradedTools(t *testing.T) {
	reg := tools.NewDefaultRegistry()

	if _, args, err := reg.Validate(tools.ToolType, tools.Arguments{Target: "Subject", Text: "Hello"}); err != nil || args.Target != "Subject" {
		t.Fatalf("expected semantic target type to pass, got %+v, %v", args, err)
	}
	if _, _, err := reg.Validate(tools.ToolType, tools.Arguments{Text: "Hello"}); err == nil {
		t.Fatalf("expected type without element_ref or target to fail")
	}
	if _, args, err := reg.Validate(tools.ToolPressKey, tools.Arguments{Key: "esc"}); err != nil || args.Key != "Escape" {
		t.Fatalf("expected esc to normalize to Escape, got %+v, %v", args, err)
	}
	if _, _, err := reg.Validate(tools.ToolPressKey, tools.Arguments{Key: "Alt+F4"}); err == nil {
		t.Fatalf("expected unsupported key to fail")
	}
	if _, args, err := reg.Validate(tools.ToolFindElements, tools.Arguments{Text: "maestro"}); err != nil || args.Text != "maestro" {
		t.Fatalf("expected find_elements to validate, got %+v, %v", args, err)
	}
	if _, _, err := reg.Validate(tools.ToolCloseTab, tools.Arguments{}); err != nil {
		t.Fatalf("expected close_tab with default active tab to pass, got %v", err)
	}
}
