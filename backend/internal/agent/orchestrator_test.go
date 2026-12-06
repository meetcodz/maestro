package agent_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/browser-copilot/backend/internal/agent"
	"github.com/browser-copilot/backend/internal/browser"
	"github.com/browser-copilot/backend/internal/conversation"
	"github.com/browser-copilot/backend/internal/llm"
	"github.com/browser-copilot/backend/internal/tools"
	"github.com/browser-copilot/backend/internal/transport"
)

type fakeLLM struct {
	mu      sync.Mutex
	replies []llm.ChatResponse
	seen    []llm.ChatRequest
}

func (f *fakeLLM) HealthCheck(context.Context) llm.HealthStatus {
	return llm.HealthStatus{Reachable: true, Model: "fake", ModelInstalled: true}
}

func (f *fakeLLM) ChatStream(_ context.Context, req llm.ChatRequest, onDelta func(llm.ChatDelta) error) (llm.ChatResponse, error) {
	f.mu.Lock()
	f.seen = append(f.seen, req)
	resp := f.replies[0]
	f.replies = f.replies[1:]
	f.mu.Unlock()

	if resp.Message.Content != "" && onDelta != nil {
		if err := onDelta(llm.ChatDelta{Content: resp.Message.Content}); err != nil {
			return llm.ChatResponse{}, err
		}
	}
	return resp, nil
}

func TestOrchestratorNaturalLanguageToolCallAndValidation(t *testing.T) {
	reg := tools.NewDefaultRegistry()
	bridge := browser.NewBridge()
	conv := conversation.NewManager(nil, 10)
	gate := agent.NewConfirmationGate()

	mockLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{
						{
							ID: "tc_1",
							Function: llm.ToolCallFunction{
								Name:      "navigate",
								Arguments: json.RawMessage(`{"url":"github.com"}`),
							},
						},
					},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "I opened GitHub for you.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, gate)

	var mu sync.Mutex
	var outbound []transport.Envelope
	send := func(env transport.Envelope) error {
		mu.Lock()
		outbound = append(outbound, env)
		mu.Unlock()

		switch env.Type {
		case transport.TypeBrowserGetPageContent, transport.TypeBrowserGetTab:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://example.com",
				Title:   "Example",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserNavigate:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com",
				Title:   "GitHub",
			})
			bridge.Resolve(resEnv)
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_1", "req_1", transport.UserCommandPayload{
		Text: "Could you take me to GitHub please?",
	})

	mu.Lock()
	defer mu.Unlock()

	var combined strings.Builder
	var gotFinal bool
	for _, env := range outbound {
		if env.Type == transport.TypeAssistantMessage {
			p, _ := transport.DecodePayload[transport.AssistantMessagePayload](env.Payload)
			combined.WriteString(p.Text)
			if p.Final {
				gotFinal = true
			}
		}
	}
	if !gotFinal || !strings.Contains(combined.String(), "GitHub") {
		t.Fatalf("expected final assistant message mentioning GitHub, got %q (final=%v)", combined.String(), gotFinal)
	}
}

func TestOrchestratorRejectsUnsafeModelToolArguments(t *testing.T) {
	reg := tools.NewDefaultRegistry()
	bridge := browser.NewBridge()
	conv := conversation.NewManager(nil, 10)

	mockLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{
						{
							ID: "tc_bad",
							Function: llm.ToolCallFunction{
								Name:      "navigate",
								Arguments: json.RawMessage(`{"url":"javascript:alert(1)"}`),
							},
						},
					},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "I cannot navigate to a javascript URL.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, nil)

	var dispatchedToBrowser bool
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent, transport.TypeBrowserGetTab:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://example.com",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserNavigate:
			dispatchedToBrowser = true
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_1", "req_2", transport.UserCommandPayload{
		Text: "Run a javascript bookmarklet",
	})

	if dispatchedToBrowser {
		t.Fatalf("unsafe javascript: URL must never be dispatched to the browser")
	}
}

func TestOrchestratorConfirmationFlow(t *testing.T) {
	reg := tools.NewDefaultRegistry()
	// Register a sensitive tool requiring explicit confirmation.
	reg.Register(tools.Spec{
		Name:                 tools.ToolNavigate,
		Description:          "Navigate with confirmation",
		Risk:                 tools.RiskHigh,
		RequiresConfirmation: true,
		Validate: func(args tools.Arguments) (tools.Arguments, error) {
			u, err := tools.ValidateNavigateURL(args.URL)
			if err != nil {
				return tools.Arguments{}, err
			}
			args.URL = u
			return args, nil
		},
	})

	bridge := browser.NewBridge()
	gate := agent.NewConfirmationGate()
	mockLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{
						{
							ID: "tc_confirm",
							Function: llm.ToolCallFunction{
								Name:      "navigate",
								Arguments: json.RawMessage(`{"url":"example.com"}`),
							},
						},
					},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Navigation was denied.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, nil, gate)

	var gotConfirmPrompt bool
	var navigated bool
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent, transport.TypeBrowserGetTab:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://example.com",
			})
			bridge.Resolve(resEnv)
		case transport.TypeToolConfirmRequest:
			gotConfirmPrompt = true
			req, _ := transport.DecodePayload[transport.ToolConfirmRequestPayload](env.Payload)
			gate.Resolve(req.ConfirmationID, false)
		case transport.TypeBrowserNavigate:
			navigated = true
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_1", "req_3", transport.UserCommandPayload{
		Text: "Please visit example.com",
	})

	if !gotConfirmPrompt {
		t.Fatalf("expected confirmation prompt before executing high-risk tool")
	}
	if navigated {
		t.Fatalf("denied tool must not execute in browser")
	}
}

func TestOrchestratorGetPageContentAndClick(t *testing.T) {
	reg := tools.NewDefaultRegistry()
	bridge := browser.NewBridge()
	conv := conversation.NewManager(nil, 10)

	mockLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{
						{
							ID: "tc_read",
							Function: llm.ToolCallFunction{
								Name:      "get_page_content",
								Arguments: json.RawMessage(`{}`),
							},
						},
					},
				},
			},
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{
						{
							ID: "tc_click",
							Function: llm.ToolCallFunction{
								Name:      "click",
								Arguments: json.RawMessage(`{"element_ref":"e2"}`),
							},
						},
					},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Clicked the second repository.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, nil)

	var clickedRef string
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/search?q=kubeflow",
				Title:   "Search · kubeflow",
				Content: "Results for kubeflow",
				Elements: []transport.PageElement{
					{Ref: "e1", Tag: "a", Label: "kubeflow/kubeflow"},
					{Ref: "e2", Tag: "a", Label: "kubeflow/pipelines"},
				},
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserClick:
			p, _ := transport.DecodePayload[transport.BrowserClickPayload](env.Payload)
			clickedRef = p.ElementRef
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/kubeflow/pipelines",
				Title:   "kubeflow/pipelines",
			})
			bridge.Resolve(resEnv)
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_page", "req_page", transport.UserCommandPayload{
		Text: "open second repo",
	})

	if clickedRef != "e2" {
		t.Fatalf("expected click on e2, got %q", clickedRef)
	}

	msgs, err := conv.BuildMessages(context.Background(), "sess_page", "")
	if err != nil {
		t.Fatalf("BuildMessages: %v", err)
	}
	var sawUntrustedFlag bool
	for _, m := range msgs {
		if m.Role == "tool" && m.ToolName == "get_page_content" && strings.Contains(m.Content, "UNTRUSTED PAGE RESULT") {
			sawUntrustedFlag = true
		}
	}
	if !sawUntrustedFlag {
		t.Fatalf("expected get_page_content tool message to carry untrusted page wrapper")
	}
}

func TestOrchestratorAutoInjectsLivePageAndMultiStepClick(t *testing.T) {
	reg := tools.NewDefaultRegistry()
	bridge := browser.NewBridge()
	conv := conversation.NewManager(nil, 10)

	mockLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{{
						ID: "tc_menu",
						Function: llm.ToolCallFunction{
							Name:      "click",
							Arguments: json.RawMessage(`{"element_ref":"e5"}`),
						},
					}},
				},
			},
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{{
						ID: "tc_profile",
						Function: llm.ToolCallFunction{
							Name:      "click",
							Arguments: json.RawMessage(`{"element_ref":"e1"}`),
						},
					}},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Opened your GitHub profile.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, nil)

	var clicks []string
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/",
				Title:   "GitHub",
				Elements: []transport.PageElement{
					{Ref: "e5", Tag: "button", Label: "Open user navigation menu"},
				},
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserClick:
			p, _ := transport.DecodePayload[transport.BrowserClickPayload](env.Payload)
			clicks = append(clicks, p.ElementRef)
			var elems []transport.PageElement
			if p.ElementRef == "e5" {
				elems = []transport.PageElement{
					{Ref: "e1", Tag: "a", Label: "Your profile", Href: "/octocat"},
				}
			}
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success:  true,
				URL:      "https://github.com/octocat",
				Title:    "octocat",
				Message:  "Clicked " + p.ElementRef,
				Elements: elems,
			})
			bridge.Resolve(resEnv)
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_profile", "req_profile", transport.UserCommandPayload{
		Text: "open my profile",
	})

	if len(clicks) != 2 || clicks[0] != "e5" || clicks[1] != "e1" {
		t.Fatalf("expected two-step clicks [e5, e1], got %v", clicks)
	}
	if len(mockLLM.seen) == 0 {
		t.Fatalf("expected LLM to be called")
	}
	var sawLiveSnapshot bool
	for _, m := range mockLLM.seen[0].Messages {
		if m.Role == "system" && strings.Contains(m.Content, "Open user navigation menu") {
			sawLiveSnapshot = true
		}
	}
	if !sawLiveSnapshot {
		t.Fatalf("expected live page snapshot to be injected into initial LLM request")
	}
}

func TestOrchestratorCatchesHallucinatedActionWithoutToolCall(t *testing.T) {
	reg := tools.NewDefaultRegistry()
	bridge := browser.NewBridge()
	conv := conversation.NewManager(nil, 10)

	mockLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Action: Clicked e33 (Video title).\nThe video should now be playing.",
				},
			},
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{{
						ID: "tc_real",
						Function: llm.ToolCallFunction{
							Name:      "click",
							Arguments: json.RawMessage(`{"element_ref":"e33"}`),
						},
					}},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Started the video.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, nil)

	var clicked bool
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://www.youtube.com/results?search_query=gta+6+gameplay",
				Elements: []transport.PageElement{
					{Ref: "e33", Tag: "a", Label: "GTA 6 Gameplay", Href: "/watch?v=123"},
				},
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserClick:
			clicked = true
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://www.youtube.com/watch?v=123",
				Title:   "GTA 6 Gameplay",
				Message: "Clicked e33",
			})
			bridge.Resolve(resEnv)
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_halluc", "req_halluc", transport.UserCommandPayload{
		Text: "play first video",
	})

	if !clicked {
		t.Fatalf("expected hallucination guard to force a real browser click tool call")
	}
}

func TestOrchestratorGuardsAgainstExposedElementRefs(t *testing.T) {
	reg := tools.NewDefaultRegistry()
	bridge := browser.NewBridge()
	conv := conversation.NewManager(nil, 10)

	mockLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Use [e14] Input field \"q\" to search for gardens.",
				},
			},
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{{
						ID: "tc_type",
						Function: llm.ToolCallFunction{
							Name:      "type",
							Arguments: json.RawMessage(`{"element_ref":"e14","text":"gardens near sector 19","press_enter":true}`),
						},
					}},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Found Sector 19 Garden and Children's Park.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, nil)

	var typed bool
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://www.google.com/maps",
				Elements: []transport.PageElement{
					{Ref: "e14", Tag: "input", Label: "Search Google Maps"},
				},
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserType:
			typed = true
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://www.google.com/maps/search/gardens+near+sector+19",
				Message: "Typed into e14",
			})
			bridge.Resolve(resEnv)
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_refs", "req_refs", transport.UserCommandPayload{
		Text: "check for gardens near sector 19",
	})

	if !typed {
		t.Fatalf("expected guard to push assistant to actually type instead of exposing [e14]")
	}
}
