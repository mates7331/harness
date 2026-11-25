package main

import (
	"context"
	"os"
	"testing"
	"time"

	"harness/service/api"
	"harness/service/loop"
	"harness/service/tools"
	"harness/types"
)

// Smoke test against the live llama server. Run with SMOKE=1.
func testConfig() *types.Config {
	cfg := types.DefaultConfig()
	cfg.LlamaServerURL = "http://host.docker.internal:9000"
	cfg.SystemContextFile = "/root/h/harness/system-context.txt"
	cfg.ToolsDir = "/root/h/harness/tools"
	cfg.DefaultModel = "small-qwen"
	cfg.DefaultThinking = "medium"
	cfg.MaxTokens = 256
	cfg.MaxToolIterations = 4
	return cfg
}

func TestListModels(t *testing.T) {
	if os.Getenv("SMOKE") == "" {
		t.Skip("SMOKE not set")
	}
	a := api.NewApi("http://host.docker.internal:9000")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	models, err := a.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	for _, m := range models {
		t.Logf("model %q aliases=%v ctx=%d loaded=%v", m.ID, m.Aliases, m.ContextLength, m.Loaded)
	}
}

func TestChatStreamToolCalls(t *testing.T) {
	if os.Getenv("SMOKE") == "" {
		t.Skip("SMOKE not set")
	}
	a := api.NewApi("http://host.docker.internal:9000")
	req := types.ChatRequest{
		Model:    "small-qwen",
		Messages: []types.ChatMessage{{Role: "user", Content: "Use the read_file tool to read /root/h/harness/system-context.txt"}},
		Tools: []types.Tool{types.FunctionTool(types.ToolDef{
			Name:        "read_file",
			Description: "read a file",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []any{"path"}},
		})},
		MaxTokens: 256,
	}
	req.SetThinkingLevel("low")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	resp, err := a.ChatStream(ctx, req, func(d types.StreamDelta) {
		t.Logf("delta: content=%q thinking=%q", d.Content, d.Thinking)
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	t.Logf("content=%q thinking=%q finish=%s promptTokens=%d", resp.Content, resp.Thinking, resp.FinishReason, resp.PromptTokens)
	for _, tc := range resp.ToolCalls {
		t.Logf("tool call: %s %v", tc.Name, tc.Arguments)
	}
}

func TestLoopEndToEnd(t *testing.T) {
	if os.Getenv("SMOKE") == "" {
		t.Skip("SMOKE not set")
	}
	cfg := testConfig()
	a := api.NewApi(cfg.LlamaServerURL)
	tools := tools.NewTools(cfg.ToolsDir, time.Duration(cfg.ToolTimeoutSeconds)*time.Second)
	l := loop.NewLoop(a, tools, cfg)

	t.Logf("tools listed: %d", len(tools.List()))
	for _, d := range tools.List() {
		t.Logf("  tool %q: %s", d.Name, d.Description)
	}

	if err := l.SubmitPrompt("Use the read_file tool to read /root/h/harness/system-context.txt and tell me the first line."); err != nil {
		t.Fatalf("SubmitPrompt: %v", err)
	}

	deadline := time.Now().Add(180 * time.Second)
	for {
		s := l.Snapshot()
		if !s.Busy || time.Now().After(deadline) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}

	s := l.Snapshot()
	t.Logf("status=%s elapsed=%s ctx=%d/%d model=%s thinking=%s", s.Status, s.Elapsed, s.ContextUsed, s.ContextMax, s.Model, s.ThinkingLevel)
	for i, e := range s.Transcript {
		t.Logf("entry[%d] role=%s content=%q thinking=%q toolCalls=%d", i, e.Role, e.Content, e.Thinking, len(e.ToolCalls))
		if e.ToolResult != nil {
			t.Logf("         toolResult name=%s summary=%q raw=%q err=%q", e.ToolResult.Name, e.ToolResult.Summary, e.ToolResult.Raw, e.ToolResult.Error)
		}
	}
}
