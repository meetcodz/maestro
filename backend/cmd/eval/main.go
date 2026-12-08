package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/browser-copilot/backend/internal/eval"
	"github.com/browser-copilot/backend/internal/llm"
)

func main() {
	model := flag.String("model", llm.DefaultOllamaModel, "Ollama model name to benchmark")
	ollamaURL := flag.String("url", llm.DefaultOllamaURL, "Ollama base URL")
	flag.Parse()

	client := llm.NewOllamaClient(*ollamaURL, *model)
	health := client.HealthCheck(context.Background())
	if !health.Reachable || !health.ModelInstalled {
		fmt.Fprintf(os.Stderr, "Ollama not ready for model %q: %s\n", *model, health.Error)
		os.Exit(1)
	}

	fmt.Printf("Running Maestro eval suite against %s...\n\n", *model)
	results := eval.RunAll(context.Background(), client, eval.DefaultScenarios())

	passed := 0
	for _, r := range results {
		status := "FAIL"
		if r.Passed {
			status = "PASS"
			passed++
		}
		ttft := "-"
		if r.Metrics != nil && r.Metrics.LLMTTFTMs > 0 {
			ttft = fmt.Sprintf("%dms", r.Metrics.LLMTTFTMs)
		}
		fmt.Printf("[%s] %-26s (%5d ms, ttft=%-7s, %d tool calls)\n", status, r.Name, r.DurationMs, ttft, len(r.ToolTraces))
		if !r.Passed {
			fmt.Printf("       reason: %s\n", r.Error)
			fmt.Printf("       reply : %s\n", r.FinalReply)
		}
	}
	fmt.Printf("\nScore: %d/%d passed\n", passed, len(results))
	if passed != len(results) {
		os.Exit(1)
	}
}
