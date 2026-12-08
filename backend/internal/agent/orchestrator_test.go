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

func TestOrchestratorInspectScreenWithVisionClient(t *testing.T) {
	reg := tools.NewDefaultRegistry()
	bridge := browser.NewBridge()
	conv := conversation.NewManager(nil, 10)

	mainLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{{
						ID: "tc_vis",
						Function: llm.ToolCallFunction{
							Name:      "inspect_screen",
							Arguments: json.RawMessage(`{"question":"What does the chart show?"}`),
						},
					}},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "The chart shows revenue rising to 42.",
				},
			},
		},
	}

	visionLLM := &fakeLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "A bar chart showing revenue rising to 42.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mainLLM, conv, nil).WithVisionClient(visionLLM)

	var annotated bool
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://example.org/chart",
				Title:   "Revenue Chart",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserInspectScreen:
			p, _ := transport.DecodePayload[transport.BrowserInspectScreenPayload](env.Payload)
			annotated = p.Annotate
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success:     true,
				URL:         "https://example.org/chart",
				Title:       "Revenue Chart",
				ImageBase64: "ZmFrZV9qcGVn",
			})
			bridge.Resolve(resEnv)
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_vis", "req_vis", transport.UserCommandPayload{
		Text: "what does the chart show?",
	})

	if !annotated {
		t.Fatalf("expected inspect_screen to default annotate=true")
	}
	if len(visionLLM.seen) != 1 || len(visionLLM.seen[0].Messages) < 2 || len(visionLLM.seen[0].Messages[1].Images) != 1 {
		t.Fatalf("expected visionLLM to receive base64 image, got %+v", visionLLM.seen)
	}
}

func TestOrchestratorRejectsUnexecutedTypedClaim(t *testing.T) {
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
							ID: "tc_compose",
							Function: llm.ToolCallFunction{
								Name:      "click_text",
								Arguments: json.RawMessage(`{"text":"Compose"}`),
							},
						},
					},
				},
			},
			{
				// Lies that it typed into To without calling type.
				Message: llm.Message{
					Role:    "assistant",
					Content: `Typed "alice@example.com" into the "To" field and pressed Enter.`,
				},
			},
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{
						{
							ID: "tc_type",
							Function: llm.ToolCallFunction{
								Name:      "type",
								Arguments: json.RawMessage(`{"element_ref":"e3","text":"alice@example.com","press_enter":true}`),
							},
						},
					},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Added alice@example.com to the To field.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, nil)

	var typedText string
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://mail.google.com/mail/u/0/#inbox",
				Title:   "Inbox - Gmail",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserClickText:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://mail.google.com/mail/u/0/#inbox?compose=new",
				Title:   "Inbox - Gmail",
				Elements: []transport.PageElement{
					{Ref: "e3", Tag: "input", Region: "overlay", Label: "To recipients", Hints: "typeable"},
				},
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserType:
			p, _ := transport.DecodePayload[transport.BrowserTypePayload](env.Payload)
			typedText = p.Text
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://mail.google.com/mail/u/0/#inbox?compose=new",
				Title:   "Inbox - Gmail",
			})
			bridge.Resolve(resEnv)
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_mail", "req_mail", transport.UserCommandPayload{
		Text: "draft a new mail to alice@example.com",
	})

	if typedText != "alice@example.com" {
		t.Fatalf("expected type tool to be enforced for alice@example.com, got %q", typedText)
	}
}

func TestOrchestratorRejectsUnverifiedNavClaim(t *testing.T) {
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
							ID: "tc_repos",
							Function: llm.ToolCallFunction{
								Name:      "click",
								Arguments: json.RawMessage(`{"element_ref":"e15"}`),
							},
						},
					},
				},
			},
			{
				// Lies that it navigated to ?tab=repositories even though latest URL is /meetcodz.
				Message: llm.Message{
					Role:    "assistant",
					Content: "Navigated to your repositories page at https://github.com/meetcodz?tab=repositories.",
				},
			},
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{
						{
							ID: "tc_nav",
							Function: llm.ToolCallFunction{
								Name:      "navigate",
								Arguments: json.RawMessage(`{"url":"https://github.com/meetcodz?tab=repositories"}`),
							},
						},
					},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Navigated to https://github.com/meetcodz?tab=repositories.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, nil)

	var finalText string
	var sawRepoNav bool
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/meetcodz",
				Title:   "meetcodz",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserClick:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/meetcodz",
				Title:   "meetcodz",
				Message: "Clicked e15 (URL unchanged).",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserNavigate:
			p, _ := transport.DecodePayload[transport.BrowserNavigatePayload](env.Payload)
			sawRepoNav = strings.Contains(p.URL, "tab=repositories")
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/meetcodz?tab=repositories",
				Title:   "meetcodz / Repositories",
			})
			bridge.Resolve(resEnv)
		case transport.TypeAssistantMessage:
			p, _ := transport.DecodePayload[transport.AssistantMessagePayload](env.Payload)
			if p.Final {
				finalText = p.Text
			}
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_nav", "req_nav", transport.UserCommandPayload{
		Text: "open my repos",
	})

	if !sawRepoNav {
		t.Fatalf("expected unverified nav claim to trigger real navigation to ?tab=repositories")
	}
	if !strings.Contains(finalText, "tab=repositories") {
		t.Fatalf("expected final response after verified navigation, got %q", finalText)
	}
}

func TestOrchestratorSemanticTypeTargetFindElementsAndCloseTab(t *testing.T) {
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
							ID: "tc_find",
							Function: llm.ToolCallFunction{
								Name:      "find_elements",
								Arguments: json.RawMessage(`{"text":"maestro"}`),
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
							ID: "tc_type",
							Function: llm.ToolCallFunction{
								Name:      "type",
								Arguments: json.RawMessage(`{"target":"Find a repository","text":"maestro","press_enter":true}`),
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
							ID: "tc_key",
							Function: llm.ToolCallFunction{
								Name:      "press_key",
								Arguments: json.RawMessage(`{"key":"Escape"}`),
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
							ID: "tc_close",
							Function: llm.ToolCallFunction{
								Name:      "close_tab",
								Arguments: json.RawMessage(`{}`),
							},
						},
					},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Located maestro and closed the tab.",
				},
			},
		},
	}

	orch := agent.NewOrchestrator(reg, bridge, mockLLM, conv, nil)

	var foundQuery, typedTarget, pressedKey string
	var closedTab bool
	send := func(env transport.Envelope) error {
		switch env.Type {
		case transport.TypeBrowserGetPageContent:
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/meetcodz?tab=repositories",
				Title:   "Repositories",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserFindElements:
			p, _ := transport.DecodePayload[transport.BrowserTextTargetPayload](env.Payload)
			foundQuery = p.Text
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/meetcodz?tab=repositories",
				Elements: []transport.PageElement{
					{Ref: "e61", Tag: "a", Region: "main", Label: "maestro"},
				},
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserType:
			p, _ := transport.DecodePayload[transport.BrowserTypePayload](env.Payload)
			typedTarget = p.Target
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/meetcodz?tab=repositories",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserPressKey:
			p, _ := transport.DecodePayload[transport.BrowserPressKeyPayload](env.Payload)
			pressedKey = p.Key
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				URL:     "https://github.com/meetcodz?tab=repositories",
			})
			bridge.Resolve(resEnv)
		case transport.TypeBrowserCloseTab:
			closedTab = true
			resEnv, _ := transport.NewEnvelope(transport.TypeBrowserResult, env.RequestID, env.SessionID, transport.BrowserResultPayload{
				Success: true,
				Message: "Closed tab.",
			})
			bridge.Resolve(resEnv)
		}
		return nil
	}

	orch.HandleCommand(context.Background(), send, "sess_tools", "req_tools", transport.UserCommandPayload{
		Text: "find maestro, filter, escape, and close tab",
	})

	if foundQuery != "maestro" || typedTarget != "Find a repository" || pressedKey != "Escape" || !closedTab {
		t.Fatalf("unexpected tool dispatch: find=%q target=%q key=%q closed=%v", foundQuery, typedTarget, pressedKey, closedTab)
	}
}
