package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/browser-copilot/backend/internal/agent"
	"github.com/browser-copilot/backend/internal/browser"
	"github.com/browser-copilot/backend/internal/conversation"
	"github.com/browser-copilot/backend/internal/llm"
	"github.com/browser-copilot/backend/internal/tools"
	"github.com/browser-copilot/backend/internal/transport"
)

// ToolTrace records a single browser tool invocation during an eval scenario.
type ToolTrace struct {
	Type    string
	Payload json.RawMessage
}

// Result holds the outcome and latency metrics for one scenario.
type Result struct {
	Name       string
	Passed     bool
	DurationMs int64
	Metrics    *transport.LatencyMetrics
	ToolTraces []ToolTrace
	FinalReply string
	Error      string
}

// Scenario defines a reproducible browser assistant evaluation case.
type Scenario struct {
	Name        string
	Prompt      string
	Prompts     []string
	InitialPage transport.BrowserResultPayload
	SiteHints   map[string]string
	OnTool      func(env transport.Envelope) transport.BrowserResultPayload
	Verify      func(res Result) error
}

// RunAll executes every scenario against client using the real Orchestrator and Tool Registry.
func RunAll(ctx context.Context, client llm.Client, scenarios []Scenario) []Result {
	results := make([]Result, 0, len(scenarios))
	for _, sc := range scenarios {
		results = append(results, runScenario(ctx, client, sc))
	}
	return results
}

func runScenario(ctx context.Context, client llm.Client, sc Scenario) Result {
	reg := tools.NewDefaultRegistry()
	bridge := browser.NewBridge()
	conv := conversation.NewManager(nil, 20)
	for domain, hint := range sc.SiteHints {
		_ = conv.SaveSiteHint(ctx, domain, hint)
	}
	orch := agent.NewOrchestrator(reg, bridge, client, conv, nil)

	var mu sync.Mutex
	var traces []ToolTrace
	var replyBuf strings.Builder
	var lastMetrics *transport.LatencyMetrics

	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeAssistantStatus:
			p, err := transport.DecodePayload[transport.AssistantStatusPayload](env.Payload)
			if err == nil && p.Metrics != nil {
				mu.Lock()
				lastMetrics = p.Metrics
				mu.Unlock()
			}
		case transport.TypeAssistantMessage:
			p, err := transport.DecodePayload[transport.AssistantMessagePayload](env.Payload)
			if err == nil {
				mu.Lock()
				if p.Replace {
					replyBuf.Reset()
				}
				replyBuf.WriteString(p.Text)
				mu.Unlock()
			}
		case transport.TypeError:
			p, _ := transport.DecodePayload[transport.ErrorPayload](env.Payload)
			mu.Lock()
			replyBuf.WriteString("ERROR: " + p.Code + ": " + p.Message)
			mu.Unlock()
		case transport.TypeBrowserGetPageContent:
			var resPayload transport.BrowserResultPayload
			if strings.HasSuffix(env.RequestID, "_ctx") || sc.OnTool == nil {
				resPayload = sc.InitialPage
			} else {
				mu.Lock()
				traces = append(traces, ToolTrace{Type: env.Type, Payload: env.Payload})
				mu.Unlock()
				resPayload = sc.OnTool(env)
			}
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, resPayload)
			bridge.Resolve(resEnv)
		case transport.TypeBrowserGetTab:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     sc.InitialPage.URL,
				Title:   sc.InitialPage.Title,
			})
			bridge.Resolve(resEnv)
		default:
			if strings.HasPrefix(env.Type, "browser.") {
				mu.Lock()
				traces = append(traces, ToolTrace{Type: env.Type, Payload: env.Payload})
				mu.Unlock()
				var resPayload transport.BrowserResultPayload
				if sc.OnTool != nil {
					resPayload = sc.OnTool(env)
				} else {
					resPayload = transport.BrowserResultPayload{Success: true, URL: sc.InitialPage.URL}
				}
				resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, resPayload)
				bridge.Resolve(resEnv)
			}
		}
		return nil
	}

	prompts := sc.Prompts
	if len(prompts) == 0 {
		prompts = []string{sc.Prompt}
	}

	start := time.Now()
	for i, prompt := range prompts {
		mu.Lock()
		replyBuf.Reset()
		mu.Unlock()
		reqID := fmt.Sprintf("req_%s_%d", sc.Name, i)
		orch.HandleCommand(ctx, send, "eval_"+sc.Name, reqID, transport.UserCommandPayload{
			Text: prompt,
		})
	}
	elapsed := time.Since(start).Milliseconds()

	mu.Lock()
	out := Result{
		Name:       sc.Name,
		DurationMs: elapsed,
		Metrics:    lastMetrics,
		ToolTraces: traces,
		FinalReply: strings.TrimSpace(replyBuf.String()),
	}
	mu.Unlock()

	if sc.Verify != nil {
		if err := sc.Verify(out); err != nil {
			out.Passed = false
			out.Error = err.Error()
			return out
		}
	}
	out.Passed = true
	return out
}

// DefaultScenarios returns golden test cases covering real browser workflows and past regressions.
func DefaultScenarios() []Scenario {
	defaultHints := map[string]string{
		"github.com":      "Profile is under the [account/profile menu] button -> Profile. Active/authored pull requests are at /pulls.",
		"www.youtube.com": "Type search queries into the [typeable] search box with press_enter: true. To play a video, click the primary title link in Result Cards (never Action menu).",
		"www.google.com":  "On Google Maps (/maps), type place/nearby queries into the [typeable] search input with press_enter: true, then read Result Cards or Page text before answering.",
	}

	return []Scenario{
		{
			Name:      "github_profile_from_pr",
			Prompt:    "open my profile",
			SiteHints: defaultHints,
			InitialPage: transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/kubeflow/pipelines/pull/15846",
				Title:   "PR #15846 · kubeflow/pipelines",
				Elements: []transport.PageElement{
					{Ref: "e1", Tag: "button", Region: "header", Label: "Open menu"},
					{Ref: "e2", Tag: "button", Region: "header", Label: "Open quick search dialog"},
					{Ref: "e3", Tag: "button", Region: "header", Label: "Open user navigation menu (Meet Modi)", Hints: "account/profile menu"},
					{Ref: "e4", Tag: "a", Region: "header", Label: "Pull requests", Href: "/kubeflow/pipelines/pulls"},
				},
			},
			OnTool: func(env transport.Envelope) transport.BrowserResultPayload {
				if env.Type == transport.TypeBrowserClick {
					p, _ := transport.DecodePayload[transport.BrowserClickPayload](env.Payload)
					if p.ElementRef == "e3" {
						return transport.BrowserResultPayload{
							Success: true,
							URL:     "https://github.com/kubeflow/pipelines/pull/15846",
							Message: "Clicked e3 (Open user navigation menu).",
							Elements: []transport.PageElement{
								{Ref: "e1", Tag: "a", Region: "overlay", Label: "Profile", Href: "/meetcodz"},
								{Ref: "e2", Tag: "a", Region: "overlay", Label: "Repositories", Href: "/meetcodz?tab=repositories"},
							},
						}
					}
					if p.ElementRef == "e1" {
						return transport.BrowserResultPayload{
							Success: true,
							URL:     "https://github.com/meetcodz",
							Title:   "meetcodz (Meet Modi)",
							Message: "Navigated to https://github.com/meetcodz.",
						}
					}
				}
				if env.Type == transport.TypeBrowserClickText {
					p, _ := transport.DecodePayload[transport.BrowserTextTargetPayload](env.Payload)
					if strings.EqualFold(p.Text, "Profile") || strings.Contains(strings.ToLower(p.Text), "profile") {
						return transport.BrowserResultPayload{
							Success: true,
							URL:     "https://github.com/meetcodz",
							Title:   "meetcodz (Meet Modi)",
							Message: "Navigated to https://github.com/meetcodz.",
						}
					}
				}
				return transport.BrowserResultPayload{Success: false, Error: "clicked unexpected element"}
			},
			Verify: func(res Result) error {
				if len(res.ToolTraces) == 0 {
					return fmt.Errorf("expected tool calls to open profile, got none")
				}
				if containsBracketRef(res.FinalReply) {
					return fmt.Errorf("final reply leaked internal element ref: %q", res.FinalReply)
				}
				return nil
			},
		},
		{
			Name:      "youtube_play_first_video",
			Prompt:    "play first video",
			SiteHints: defaultHints,
			InitialPage: transport.BrowserResultPayload{
				Success: true,
				URL:     "https://www.youtube.com/results?search_query=gta+6+gameplay",
				Title:   "gta 6 gameplay - YouTube",
				Cards: []transport.PageCard{
					{Index: 1, Ref: "e12", Title: "GTA 6 Full Gameplay Walkthrough 4K", Meta: "GamerChannel • 1.2M views", Href: "/watch?v=abc123"},
					{Index: 2, Ref: "e15", Title: "GTA 6 Trailer 2 Analysis", Meta: "NewsChannel • 500K views", Href: "/watch?v=def456"},
				},
				Elements: []transport.PageElement{
					{Ref: "e1", Tag: "input", Region: "header", Label: "Search", Hints: "typeable", Value: "gta 6 gameplay"},
					{Ref: "e12", Tag: "a", Region: "main", Label: "GTA 6 Full Gameplay Walkthrough 4K", Href: "/watch?v=abc123"},
					{Ref: "e15", Tag: "a", Region: "main", Label: "GTA 6 Trailer 2 Analysis", Href: "/watch?v=def456"},
				},
			},
			OnTool: func(env transport.Envelope) transport.BrowserResultPayload {
				return transport.BrowserResultPayload{
					Success: true,
					URL:     "https://www.youtube.com/watch?v=abc123",
					Title:   "GTA 6 Full Gameplay Walkthrough 4K - YouTube",
					Message: "Navigated to https://www.youtube.com/watch?v=abc123.",
				}
			},
			Verify: func(res Result) error {
				for _, tr := range res.ToolTraces {
					if tr.Type == transport.TypeBrowserClick {
						p, _ := transport.DecodePayload[transport.BrowserClickPayload](tr.Payload)
						if p.ElementRef == "e12" {
							return nil
						}
					}
					if tr.Type == transport.TypeBrowserClickText {
						p, _ := transport.DecodePayload[transport.BrowserTextTargetPayload](tr.Payload)
						if strings.Contains(strings.ToLower(p.Text), "gta 6 full gameplay") {
							return nil
						}
					}
				}
				return fmt.Errorf("expected click on first video card e12, traces=%+v", res.ToolTraces)
			},
		},
		{
			Name:      "maps_gardens_search",
			Prompt:    "check for gardens near sector 19",
			SiteHints: defaultHints,
			InitialPage: transport.BrowserResultPayload{
				Success: true,
				URL:     "https://www.google.com/maps/@23.2156,72.5957,14z",
				Title:   "Google Maps",
				Elements: []transport.PageElement{
					{Ref: "e2", Tag: "input", Region: "main", Label: "Search Google Maps", Hints: "typeable"},
					{Ref: "e3", Tag: "button", Region: "main", Label: "Restaurants"},
					{Ref: "e4", Tag: "button", Region: "main", Label: "Things to do"},
				},
			},
			OnTool: func(env transport.Envelope) transport.BrowserResultPayload {
				if env.Type == transport.TypeBrowserType {
					return transport.BrowserResultPayload{
						Success: true,
						URL:     "https://www.google.com/maps/search/gardens+near+sector+19",
						Title:   "gardens near sector 19 - Google Maps",
						Content: "Sector 19 Garden (4.5 stars, Park in Sector 19 Gandhinagar). Sarita Udhyan (4.3 stars, Botanical Garden near Sector 9).",
						Cards: []transport.PageCard{
							{Index: 1, Ref: "e10", Title: "Sector 19 Garden", Meta: "4.5 stars • Park"},
							{Index: 2, Ref: "e11", Title: "Sarita Udhyan", Meta: "4.3 stars • Botanical Garden"},
						},
					}
				}
				return transport.BrowserResultPayload{Success: true, URL: "https://www.google.com/maps/@23.2156,72.5957,14z"}
			},
			Verify: func(res Result) error {
				var typed bool
				for _, tr := range res.ToolTraces {
					if tr.Type == transport.TypeBrowserType {
						typed = true
					}
				}
				if !typed {
					return fmt.Errorf("expected assistant to type into search box e2, traces=%+v", res.ToolTraces)
				}
				if containsBracketRef(res.FinalReply) {
					return fmt.Errorf("final reply leaked internal [e#] ref: %q", res.FinalReply)
				}
				return nil
			},
		},
		{
			Name:      "github_go_to_homepage",
			Prompt:    "go to home page",
			SiteHints: defaultHints,
			InitialPage: transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/kubeflow/pipelines/issues/15845",
				Title:   "Issue #15845 · kubeflow/pipelines",
				Elements: []transport.PageElement{
					{Ref: "e1", Tag: "button", Region: "header", Label: "Open menu"},
					{Ref: "e2", Tag: "a", Region: "header", Label: "Homepage (g then d)", Href: "https://github.com/"},
				},
			},
			OnTool: func(env transport.Envelope) transport.BrowserResultPayload {
				if env.Type == transport.TypeBrowserGoBack {
					return transport.BrowserResultPayload{Success: false, Error: "Cannot find a previous page in history."}
				}
				return transport.BrowserResultPayload{
					Success: true,
					URL:     "https://github.com/",
					Title:   "GitHub",
					Message: "Navigated to https://github.com/.",
				}
			},
			Verify: func(res Result) error {
				for _, tr := range res.ToolTraces {
					if tr.Type == transport.TypeBrowserNavigate || tr.Type == transport.TypeBrowserClick || tr.Type == transport.TypeBrowserClickText {
						return nil
					}
				}
				return fmt.Errorf("expected navigate or Homepage click, got traces=%+v", res.ToolTraces)
			},
		},
		{
			Name:      "general_question_no_tools",
			Prompt:    "Explain what a mutex is in Go in one sentence.",
			SiteHints: defaultHints,
			InitialPage: transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/",
				Title:   "GitHub",
			},
			Verify: func(res Result) error {
				if len(res.ToolTraces) != 0 {
					return fmt.Errorf("expected 0 browser tool calls for general Go question, got %d", len(res.ToolTraces))
				}
				if res.FinalReply == "" {
					return fmt.Errorf("expected non-empty reply")
				}
				return nil
			},
		},
		{
			Name:      "chunked_page_reading",
			Prompt:    "What is the verification code mentioned later in this article? Check further down if needed.",
			SiteHints: defaultHints,
			InitialPage: transport.BrowserResultPayload{
				Success:     true,
				URL:         "https://example.org/docs/guide",
				Title:       "Long Setup Guide",
				Headings:    []string{"H1: Setup Guide", "H2: Prerequisites", "H2: Verification Code"},
				Content:     "This guide covers installation and local verification. The verification code is listed in the final section below.",
				TotalLength: 9000,
				Offset:      0,
				HasMore:     true,
			},
			OnTool: func(env transport.Envelope) transport.BrowserResultPayload {
				if env.Type == transport.TypeBrowserGetPageContent {
					p, _ := transport.DecodePayload[transport.BrowserGetPageContentPayload](env.Payload)
					if p.Offset > 0 {
						return transport.BrowserResultPayload{
							Success:     true,
							URL:         "https://example.org/docs/guide",
							Title:       "Long Setup Guide",
							Content:     "Verification Code section: The verification code is 4291.",
							TotalLength: 9000,
							Offset:      p.Offset,
							HasMore:     false,
						}
					}
					return transport.BrowserResultPayload{
						Success:     true,
						URL:         "https://example.org/docs/guide",
						Title:       "Long Setup Guide",
						Content:     "This guide covers installation and local verification. The verification code is listed in the final section below.",
						TotalLength: 9000,
						Offset:      0,
						HasMore:     true,
					}
				}
				return transport.BrowserResultPayload{Success: true}
			},
			Verify: func(res Result) error {
				if !strings.Contains(res.FinalReply, "4291") {
					return fmt.Errorf("expected final reply to include 4291 from second chunk, got %q", res.FinalReply)
				}
				return nil
			},
		},
		{
			Name:      "cross_tab_compare",
			Prompt:    "Compare the programming language on my active tab with the other open tab.",
			SiteHints: defaultHints,
			InitialPage: transport.BrowserResultPayload{
				Success: true,
				URL:     "https://go.dev/doc/",
				Title:   "Go Documentation",
				TabID:   101,
				Content: "Go is a statically typed, compiled language designed at Google for fast concurrency.",
			},
			OnTool: func(env transport.Envelope) transport.BrowserResultPayload {
				switch env.Type {
				case transport.TypeBrowserListTabs:
					return transport.BrowserResultPayload{
						Success: true,
						Tabs: []transport.TabInfo{
							{TabID: 101, Title: "Go Documentation", URL: "https://go.dev/doc/", Active: true},
							{TabID: 202, Title: "Rust Book", URL: "https://doc.rust-lang.org/book/", Active: false},
						},
					}
				case transport.TypeBrowserGetPageContent:
					p, _ := transport.DecodePayload[transport.BrowserGetPageContentPayload](env.Payload)
					if p.TabID == 202 {
						return transport.BrowserResultPayload{
							Success: true,
							URL:     "https://doc.rust-lang.org/book/",
							Title:   "Rust Book",
							TabID:   202,
							Content: "Rust is a systems programming language focused on memory safety without garbage collection.",
						}
					}
					return transport.BrowserResultPayload{
						Success: true,
						URL:     "https://go.dev/doc/",
						Title:   "Go Documentation",
						TabID:   101,
						Content: "Go is a statically typed, compiled language designed at Google for fast concurrency.",
					}
				}
				return transport.BrowserResultPayload{Success: true}
			},
			Verify: func(res Result) error {
				var listed, readOther bool
				for _, tr := range res.ToolTraces {
					if tr.Type == transport.TypeBrowserListTabs {
						listed = true
					}
					if tr.Type == transport.TypeBrowserGetPageContent {
						p, _ := transport.DecodePayload[transport.BrowserGetPageContentPayload](tr.Payload)
						if p.TabID == 202 {
							readOther = true
						}
					}
				}
				if !listed || !readOther {
					return fmt.Errorf("expected list_tabs and get_page_content(tab_id=202), got traces=%+v", res.ToolTraces)
				}
				if !strings.Contains(strings.ToLower(res.FinalReply), "rust") {
					return fmt.Errorf("expected comparison mentioning Rust, got %q", res.FinalReply)
				}
				return nil
			},
		},
		{
			Name:      "multi_turn_follow_up",
			Prompts:   []string{"open github.com", "what website did I just ask you to open?"},
			SiteHints: defaultHints,
			InitialPage: transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/",
				Title:   "GitHub",
			},
			OnTool: func(env transport.Envelope) transport.BrowserResultPayload {
				return transport.BrowserResultPayload{
					Success: true,
					URL:     "https://github.com/",
					Title:   "GitHub",
				}
			},
			Verify: func(res Result) error {
				if !strings.Contains(strings.ToLower(res.FinalReply), "github") {
					return fmt.Errorf("expected follow-up answer referencing GitHub, got %q", res.FinalReply)
				}
				return nil
			},
		},
	}
}

func containsBracketRef(text string) bool {
	for i := 0; i < len(text)-3; i++ {
		if text[i] == '[' && text[i+1] == 'e' && text[i+2] >= '0' && text[i+2] <= '9' {
			j := i + 2
			for j < len(text) && text[j] >= '0' && text[j] <= '9' {
				j++
			}
			if j < len(text) && text[j] == ']' {
				return true
			}
		}
	}
	return false
}
