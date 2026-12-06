package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/browser-copilot/backend/internal/llm"
)

// RiskLevel classifies whether a tool can run immediately or requires confirmation.
type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
)

const (
	ToolNavigate       = "navigate"
	ToolSearch         = "search"
	ToolGetCurrentTab  = "get_current_tab"
	ToolGetPageContent = "get_page_content"
	ToolClick          = "click"
	ToolClickText      = "click_text"
	ToolType           = "type"
	ToolScroll         = "scroll"
	ToolScrollToText   = "scroll_to_text"
	ToolListTabs       = "list_tabs"
	ToolSwitchTab      = "switch_tab"
	ToolNewTab         = "new_tab"
	ToolGoBack         = "go_back"
	ToolSaveSiteHint   = "save_site_hint"
)

// Arguments represents validated tool arguments across all registered tools.
type Arguments struct {
	URL        string `json:"url,omitempty"`
	NewTab     bool   `json:"new_tab,omitempty"`
	Query      string `json:"query,omitempty"`
	ElementRef string `json:"element_ref,omitempty"`
	Text       string `json:"text,omitempty"`
	PressEnter bool   `json:"press_enter,omitempty"`
	Direction  string `json:"direction,omitempty"`
	TabID      int    `json:"tab_id,omitempty"`
	Offset     int    `json:"offset,omitempty"`
	Domain     string `json:"domain,omitempty"`
	Hint       string `json:"hint,omitempty"`
}

// Spec describes a registered browser tool, its JSON Schema, and its argument validator.
type Spec struct {
	Name                 string
	Description          string
	Risk                 RiskLevel
	RequiresConfirmation bool
	Parameters           map[string]any
	Validate             func(Arguments) (Arguments, error)
}

// Registry holds all approved browser tools.
type Registry struct {
	mu    sync.RWMutex
	specs map[string]Spec
	order []string
}

// NewDefaultRegistry creates a Registry preloaded with Milestone 1–3 tools.
func NewDefaultRegistry() *Registry {
	r := &Registry{
		specs: make(map[string]Spec),
	}
	r.Register(Spec{
		Name:        ToolNavigate,
		Description: "Open or navigate to a validated http/https website URL in the browser.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "The website domain or http/https URL to open (e.g. https://github.com or github.com).",
				},
				"new_tab": map[string]any{
					"type":        "boolean",
					"description": "Whether to open in a new tab instead of navigating the active tab.",
				},
			},
			"required": []string{"url"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			normalized, err := ValidateNavigateURL(args.URL)
			if err != nil {
				return Arguments{}, err
			}
			args.URL = normalized
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolSearch,
		Description: "Search the general web on Google in a new tab. Do NOT use this when the user wants to search or find items inside a specific website like GitHub or YouTube; instead navigate to that site or use get_page_content + type/click.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "The search query string.",
				},
			},
			"required": []string{"query"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			normalized, err := ValidateSearchQuery(args.Query)
			if err != nil {
				return Arguments{}, err
			}
			args.Query = normalized
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolGetCurrentTab,
		Description: "Get metadata (URL, title, tab ID) of the currently active browser tab.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Validate: func(args Arguments) (Arguments, error) { return args, nil },
	})
	r.Register(Spec{
		Name:        ToolGetPageContent,
		Description: "Read the current webpage's readable text (chunked by offset), headings outline, selected text, numbered result cards, and interactive elements. Pass offset (e.g. 5000) when has_more is true to read further down a long page.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"offset": map[string]any{
					"type":        "integer",
					"description": "Character offset to start reading from (default 0). Use offset from previous chunk when has_more is true.",
				},
			},
		},
		Validate: func(args Arguments) (Arguments, error) {
			if args.Offset < 0 {
				return Arguments{}, errors.New("offset must be >= 0")
			}
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolClick,
		Description: "Click a visible link or button on the current page using its element_ref (e.g. e1) from get_page_content.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"element_ref": map[string]any{
					"type":        "string",
					"description": "Element reference ID returned by get_page_content, such as e1.",
				},
			},
			"required": []string{"element_ref"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			ref, err := ValidateElementRef(args.ElementRef)
			if err != nil {
				return Arguments{}, err
			}
			args.ElementRef = ref
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolClickText,
		Description: "Find and click a visible link, button, or menu item anywhere on the current page matching the given label or text (e.g. 'Repositories', 'Pull requests', 'Your profile', 'kubeflow/pipelines'). Prefer this when clicking by visible name or when an element might be off-screen.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{
					"type":        "string",
					"description": "Visible text or label of the button, link, or menu item to click.",
				},
			},
			"required": []string{"text"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			txt, err := ValidateMatchText(args.Text)
			if err != nil {
				return Arguments{}, err
			}
			args.Text = txt
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolScrollToText,
		Description: "Scroll the current webpage until the given text is visible and return the updated interactive elements in view.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{
					"type":        "string",
					"description": "Text to locate and scroll into view.",
				},
			},
			"required": []string{"text"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			txt, err := ValidateMatchText(args.Text)
			if err != nil {
				return Arguments{}, err
			}
			args.Text = txt
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolType,
		Description: "Type text into an input or search box on the current page using its element_ref from get_page_content.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"element_ref": map[string]any{
					"type":        "string",
					"description": "Input element reference ID returned by get_page_content, such as e3.",
				},
				"text": map[string]any{
					"type":        "string",
					"description": "Text to type into the field.",
				},
				"press_enter": map[string]any{
					"type":        "boolean",
					"description": "Set true to submit/press Enter after typing (useful for search bars).",
				},
			},
			"required": []string{"element_ref", "text"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			ref, err := ValidateElementRef(args.ElementRef)
			if err != nil {
				return Arguments{}, err
			}
			txt, err := ValidateTypeText(args.Text)
			if err != nil {
				return Arguments{}, err
			}
			args.ElementRef = ref
			args.Text = txt
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolScroll,
		Description: "Scroll the current webpage up, down, to top, or to bottom.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"direction": map[string]any{
					"type": "string",
					"enum": []string{"up", "down", "top", "bottom"},
				},
			},
			"required": []string{"direction"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			dir, err := ValidateScrollDirection(args.Direction)
			if err != nil {
				return Arguments{}, err
			}
			args.Direction = dir
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolListTabs,
		Description: "List open browser tabs with their tab_id, title, and URL.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Validate: func(args Arguments) (Arguments, error) { return args, nil },
	})
	r.Register(Spec{
		Name:        ToolSwitchTab,
		Description: "Switch focus to an existing browser tab by tab_id (get tab_id from list_tabs).",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tab_id": map[string]any{
					"type":        "integer",
					"description": "Numeric Chrome tab ID from list_tabs.",
				},
			},
			"required": []string{"tab_id"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			if args.TabID <= 0 {
				return Arguments{}, errors.New("tab_id must be a positive integer")
			}
			return args, nil
		},
	})
	r.Register(Spec{
		Name:        ToolNewTab,
		Description: "Open a blank new browser tab.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Validate: func(args Arguments) (Arguments, error) { return args, nil },
	})
	r.Register(Spec{
		Name:        ToolGoBack,
		Description: "Navigate back to the previous page in the active browser tab's history.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Validate: func(args Arguments) (Arguments, error) { return args, nil },
	})
	r.Register(Spec{
		Name:        ToolSaveSiteHint,
		Description: "Save a short, reusable navigation tip for a website domain (e.g. github.com) so future requests know where key menus or search inputs live.",
		Risk:        RiskLow,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"domain": map[string]any{
					"type":        "string",
					"description": "Website hostname, e.g. github.com",
				},
				"hint": map[string]any{
					"type":        "string",
					"description": "Concise navigation tip (max 300 chars).",
				},
			},
			"required": []string{"domain", "hint"},
		},
		Validate: func(args Arguments) (Arguments, error) {
			if args.Domain == "" || len(args.Domain) > 120 {
				return Arguments{}, errors.New("domain must be 1..120 characters")
			}
			if args.Hint == "" || len(args.Hint) > 300 {
				return Arguments{}, errors.New("hint must be 1..300 characters")
			}
			return args, nil
		},
	})
	return r
}

// Register adds or replaces a tool specification.
func (r *Registry) Register(spec Spec) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.specs[spec.Name]; !exists {
		r.order = append(r.order, spec.Name)
	}
	r.specs[spec.Name] = spec
}

// Validate checks that a tool exists and normalizes its arguments.
func (r *Registry) Validate(name string, args Arguments) (Spec, Arguments, error) {
	r.mu.RLock()
	spec, ok := r.specs[name]
	r.mu.RUnlock()
	if !ok {
		return Spec{}, Arguments{}, fmt.Errorf("unknown tool %q", name)
	}
	if spec.Validate != nil {
		validated, err := spec.Validate(args)
		if err != nil {
			return Spec{}, Arguments{}, err
		}
		args = validated
	}
	return spec, args, nil
}

// ValidateJSON decodes model-generated JSON arguments (handling both object and stringified JSON)
// and validates them against the registered tool.
func (r *Registry) ValidateJSON(name string, raw json.RawMessage) (Spec, Arguments, error) {
	var args Arguments
	if len(raw) > 0 && string(raw) != "null" {
		if raw[0] == '"' {
			var inner string
			if err := json.Unmarshal(raw, &inner); err != nil {
				return Spec{}, Arguments{}, fmt.Errorf("invalid tool arguments string for %q: %w", name, err)
			}
			if inner != "" {
				if err := json.Unmarshal([]byte(inner), &args); err != nil {
					return Spec{}, Arguments{}, fmt.Errorf("invalid tool arguments JSON for %q: %w", name, err)
				}
			}
		} else if err := json.Unmarshal(raw, &args); err != nil {
			return Spec{}, Arguments{}, fmt.Errorf("invalid tool arguments for %q: %w", name, err)
		}
	}
	return r.Validate(name, args)
}

// Definitions returns Ollama-compatible tool definitions for all registered tools.
func (r *Registry) Definitions() []llm.ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()

	defs := make([]llm.ToolDefinition, 0, len(r.order))
	for _, name := range r.order {
		spec := r.specs[name]
		defs = append(defs, llm.ToolDefinition{
			Type: "function",
			Function: llm.ToolFunction{
				Name:        spec.Name,
				Description: spec.Description,
				Parameters:  spec.Parameters,
			},
		})
	}
	return defs
}
