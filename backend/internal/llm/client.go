package llm

import (
	"context"
	"encoding/json"
)

// HealthStatus reports local LLM runtime and model availability.
type HealthStatus struct {
	Reachable       bool     `json:"reachable"`
	Model           string   `json:"model"`
	ModelInstalled  bool     `json:"model_installed"`
	AvailableModels []string `json:"available_models,omitempty"`
	Error           string   `json:"error,omitempty"`
}

// ToolFunction describes a callable tool's name and JSON Schema parameters.
type ToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolDefinition matches the Ollama / OpenAI tool schema shape.
type ToolDefinition struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolCallFunction carries a model-proposed tool invocation.
type ToolCallFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolCall represents a single structured tool call proposed by the LLM.
type ToolCall struct {
	ID       string           `json:"id,omitempty"`
	Type     string           `json:"type,omitempty"`
	Function ToolCallFunction `json:"function"`
}

// Message represents a single chat turn sent to or received from the LLM.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	Images     []string   `json:"images,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolName   string     `json:"tool_name,omitempty"`
}

// ChatRequest configures a streaming chat completion with optional tools.
type ChatRequest struct {
	Model    string
	Messages []Message
	Tools    []ToolDefinition
}

// ChatDelta represents an incremental token chunk during streaming.
type ChatDelta struct {
	Content string
}

// StreamMetrics captures timing and token counts for a single LLM call.
type StreamMetrics struct {
	TTFTMs          int64 `json:"ttft_ms"`
	TotalMs         int64 `json:"total_ms"`
	PromptEvalCount int   `json:"prompt_eval_count,omitempty"`
	EvalCount       int   `json:"eval_count,omitempty"`
}

// ChatResponse is the final assembled response after streaming completes.
type ChatResponse struct {
	Message Message
	Metrics StreamMetrics
}

// Client defines the local LLM interface.
type Client interface {
	HealthCheck(ctx context.Context) HealthStatus
	ChatStream(ctx context.Context, req ChatRequest, onDelta func(ChatDelta) error) (ChatResponse, error)
}
