package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultOllamaURL   = "http://127.0.0.1:11434"
	DefaultOllamaModel = "qwen2.5:7b"
	DefaultVisionModel = "qwen2.5vl:3b"
	defaultKeepAlive   = "15m"
	defaultNumCtx      = 8192
)

// OllamaClient talks to a local Ollama HTTP server.
type OllamaClient struct {
	baseURL    string
	model      string
	httpClient *http.Client
}

// NewOllamaClient creates an OllamaClient targeting baseURL and default model.
func NewOllamaClient(baseURL, model string) *OllamaClient {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultOllamaURL
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = DefaultOllamaModel
	}
	return &OllamaClient{
		baseURL: baseURL,
		model:   model,
		httpClient: &http.Client{
			Timeout: 0, // Per-request deadlines are enforced via ctx.
		},
	}
}

// Model returns the configured default model name.
func (c *OllamaClient) Model() string {
	return c.model
}

type tagsResponse struct {
	Models []struct {
		Name string `json:"name"`
	} `json:"models"`
}

// HealthCheck verifies Ollama reachability and whether the configured model is pulled.
func (c *OllamaClient) HealthCheck(ctx context.Context) HealthStatus {
	status := HealthStatus{
		Model: c.model,
	}

	checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(checkCtx, http.MethodGet, c.baseURL+"/api/tags", nil)
	if err != nil {
		status.Error = err.Error()
		return status
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		status.Error = fmt.Sprintf("ollama unreachable: %v", err)
		return status
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		status.Error = fmt.Sprintf("ollama /api/tags returned HTTP %d", resp.StatusCode)
		return status
	}

	var parsed tagsResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&parsed); err != nil {
		status.Error = fmt.Sprintf("decode ollama tags: %v", err)
		return status
	}

	status.Reachable = true
	for _, m := range parsed.Models {
		status.AvailableModels = append(status.AvailableModels, m.Name)
		if matchesModelName(m.Name, c.model) {
			status.ModelInstalled = true
		}
	}
	if !status.ModelInstalled {
		status.Error = fmt.Sprintf("model %q is not installed; run: ollama pull %s", c.model, c.model)
	}
	return status
}

func matchesModelName(installed, desired string) bool {
	if installed == desired {
		return true
	}
	// Ollama tags often append ":latest" when no tag was specified.
	if !strings.Contains(desired, ":") && installed == desired+":latest" {
		return true
	}
	return false
}

type ollamaChatRequest struct {
	Model     string           `json:"model"`
	Messages  []Message        `json:"messages"`
	Tools     []ToolDefinition `json:"tools,omitempty"`
	Stream    bool             `json:"stream"`
	KeepAlive string           `json:"keep_alive,omitempty"`
	Options   map[string]any   `json:"options,omitempty"`
}

// Warmup preloads the configured model into memory/VRAM so first user prompts stay fast.
func (c *OllamaClient) Warmup(ctx context.Context) error {
	bodyBytes, err := json.Marshal(ollamaChatRequest{
		Model:     c.model,
		Messages:  []Message{},
		Stream:    false,
		KeepAlive: defaultKeepAlive,
		Options: map[string]any{
			"num_ctx":     defaultNumCtx,
			"temperature": 0.1,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal warmup request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/chat", bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("build warmup request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("warmup ollama: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("ollama warmup returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	return nil
}

type ollamaChatChunk struct {
	Message         Message `json:"message"`
	Done            bool    `json:"done"`
	Error           string  `json:"error,omitempty"`
	PromptEvalCount int     `json:"prompt_eval_count,omitempty"`
	EvalCount       int     `json:"eval_count,omitempty"`
}

// ChatStream sends a streaming /api/chat request and invokes onDelta for content chunks.
func (c *OllamaClient) ChatStream(
	ctx context.Context,
	req ChatRequest,
	onDelta func(ChatDelta) error,
) (ChatResponse, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = c.model
	}

	bodyBytes, err := json.Marshal(ollamaChatRequest{
		Model:     model,
		Messages:  req.Messages,
		Tools:     req.Tools,
		Stream:    true,
		KeepAlive: defaultKeepAlive,
		Options: map[string]any{
			"num_ctx":     defaultNumCtx,
			"temperature": 0.1,
		},
	})
	if err != nil {
		return ChatResponse{}, fmt.Errorf("marshal ollama chat request: %w", err)
	}

	start := time.Now()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/chat", bytes.NewReader(bodyBytes))
	if err != nil {
		return ChatResponse{}, fmt.Errorf("build ollama request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return ChatResponse{}, fmt.Errorf("call ollama: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return ChatResponse{}, fmt.Errorf("ollama returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	var contentBuf strings.Builder
	var toolCalls []ToolCall
	var ttftMs int64
	var promptTokens, evalTokens int

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}

		var chunk ollamaChatChunk
		if err := json.Unmarshal(line, &chunk); err != nil {
			return ChatResponse{}, fmt.Errorf("decode ollama stream chunk: %w", err)
		}
		if chunk.Error != "" {
			return ChatResponse{}, errors.New(chunk.Error)
		}

		if ttftMs == 0 && (chunk.Message.Content != "" || len(chunk.Message.ToolCalls) > 0) {
			ttftMs = time.Since(start).Milliseconds()
		}

		if chunk.Message.Content != "" {
			contentBuf.WriteString(chunk.Message.Content)
			if onDelta != nil {
				if err := onDelta(ChatDelta{Content: chunk.Message.Content}); err != nil {
					return ChatResponse{}, err
				}
			}
		}

		if len(chunk.Message.ToolCalls) > 0 {
			toolCalls = append(toolCalls, chunk.Message.ToolCalls...)
		}

		if chunk.Done {
			promptTokens = chunk.PromptEvalCount
			evalTokens = chunk.EvalCount
			break
		}
	}

	if err := scanner.Err(); err != nil {
		return ChatResponse{}, fmt.Errorf("read ollama stream: %w", err)
	}

	totalMs := time.Since(start).Milliseconds()
	if ttftMs == 0 {
		ttftMs = totalMs
	}

	return ChatResponse{
		Message: Message{
			Role:      "assistant",
			Content:   contentBuf.String(),
			ToolCalls: toolCalls,
		},
		Metrics: StreamMetrics{
			TTFTMs:          ttftMs,
			TotalMs:         totalMs,
			PromptEvalCount: promptTokens,
			EvalCount:       evalTokens,
		},
	}, nil
}
