package eval_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/browser-copilot/backend/internal/eval"
	"github.com/browser-copilot/backend/internal/llm"
)

type scriptedLLM struct {
	mu      sync.Mutex
	replies []llm.ChatResponse
}

func (s *scriptedLLM) HealthCheck(context.Context) llm.HealthStatus {
	return llm.HealthStatus{Reachable: true, Model: "scripted", ModelInstalled: true}
}

func (s *scriptedLLM) ChatStream(_ context.Context, _ llm.ChatRequest, onDelta func(llm.ChatDelta) error) (llm.ChatResponse, error) {
	s.mu.Lock()
	resp := s.replies[0]
	s.replies = s.replies[1:]
	s.mu.Unlock()
	if resp.Message.Content != "" && onDelta != nil {
		_ = onDelta(llm.ChatDelta{Content: resp.Message.Content})
	}
	return resp, nil
}

func TestEvalRunnerPassesScriptedScenario(t *testing.T) {
	scenarios := eval.DefaultScenarios()
	// Run the YouTube first-video scenario with a scripted LLM.
	yt := scenarios[1]
	mock := &scriptedLLM{
		replies: []llm.ChatResponse{
			{
				Message: llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{{
						ID: "tc_1",
						Function: llm.ToolCallFunction{
							Name:      "click",
							Arguments: json.RawMessage(`{"element_ref":"e12"}`),
						},
					}},
				},
			},
			{
				Message: llm.Message{
					Role:    "assistant",
					Content: "Playing GTA 6 Full Gameplay Walkthrough 4K.",
				},
			},
		},
	}

	results := eval.RunAll(context.Background(), mock, []eval.Scenario{yt})
	if len(results) != 1 || !results[0].Passed {
		t.Fatalf("expected scripted eval scenario to pass, got %+v", results)
	}
}
