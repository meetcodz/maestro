package llm_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/browser-copilot/backend/internal/llm"
)

func TestOllamaHealthCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"models": []map[string]string{
				{"name": "qwen2.5:3b"},
				{"name": "llama3.2:latest"},
			},
		})
	}))
	defer srv.Close()

	client := llm.NewOllamaClient(srv.URL, "qwen2.5:3b")
	st := client.HealthCheck(context.Background())
	if !st.Reachable || !st.ModelInstalled {
		t.Fatalf("expected reachable & model installed, got %+v", st)
	}

	missing := llm.NewOllamaClient(srv.URL, "qwen2.5:7b")
	stMissing := missing.HealthCheck(context.Background())
	if !stMissing.Reachable || stMissing.ModelInstalled {
		t.Fatalf("expected reachable with model not installed, got %+v", stMissing)
	}
}

func TestOllamaChatStreamWithToolCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"Opening "},"done":false}` + "\n"))
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"GitHub.","tool_calls":[{"id":"tc_1","type":"function","function":{"name":"navigate","arguments":{"url":"github.com"}}}]},"done":true}` + "\n"))
	}))
	defer srv.Close()

	client := llm.NewOllamaClient(srv.URL, "qwen2.5:3b")
	var streamed strings.Builder
	resp, err := client.ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{Role: "user", Content: "Can you take me to github?"}},
	}, func(d llm.ChatDelta) error {
		streamed.WriteString(d.Content)
		return nil
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if streamed.String() != "Opening GitHub." {
		t.Fatalf("streamed = %q, want %q", streamed.String(), "Opening GitHub.")
	}
	if len(resp.Message.ToolCalls) != 1 || resp.Message.ToolCalls[0].Function.Name != "navigate" {
		t.Fatalf("unexpected tool calls: %+v", resp.Message.ToolCalls)
	}
}

func TestOllamaChatStreamSendsImages(t *testing.T) {
	var sawImage bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []llm.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			if len(req.Messages) > 0 && len(req.Messages[0].Images) == 1 && req.Messages[0].Images[0] == "ZmFrZQ==" {
				sawImage = true
			}
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"It is a bar chart."},"done":true}` + "\n"))
	}))
	defer srv.Close()

	client := llm.NewOllamaClient(srv.URL, "qwen2.5vl:3b")
	resp, err := client.ChatStream(context.Background(), llm.ChatRequest{
		Messages: []llm.Message{{
			Role:    "user",
			Content: "Describe this chart",
			Images:  []string{"ZmFrZQ=="},
		}},
	}, nil)
	if err != nil {
		t.Fatalf("ChatStream with images: %v", err)
	}
	if !sawImage || resp.Message.Content != "It is a bar chart." {
		t.Fatalf("expected image forwarded and reply parsed, sawImage=%v, content=%q", sawImage, resp.Message.Content)
	}
}
