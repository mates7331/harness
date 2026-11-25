package types

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := LoadConfig("/nonexistent/config.toml")
	if err != nil {
		t.Fatalf("expected nil error for missing file, got %v", err)
	}
	if cfg.DefaultModel != "small-qwen" {
		t.Errorf("default model = %q", cfg.DefaultModel)
	}
	if cfg.LlamaServerURL != "http://host.docker.internal:9000" {
		t.Errorf("default url = %q", cfg.LlamaServerURL)
	}
	if cfg.ToolTimeoutSeconds != 10 {
		t.Errorf("default timeout = %d", cfg.ToolTimeoutSeconds)
	}
	if !cfg.AppendRawToolOutput {
		t.Error("AppendRawToolOutput should default to true (bundled tools put the payload in raw)")
	}
}

func TestLoadConfigParses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := `
# a comment
llama_server_url = "127.0.0.1:9000"
append_thinking_to_context = true
append_raw_tool_output = true
default_model = "big-qwen"
default_thinking = "high"
tool_timeout_seconds = 33
max_tool_iterations = 5
max_tokens = 512
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LlamaServerURL != "127.0.0.1:9000" {
		t.Errorf("url = %q", cfg.LlamaServerURL)
	}
	if !cfg.AppendThinkingToContext || !cfg.AppendRawToolOutput {
		t.Errorf("bools not parsed: %+v", cfg)
	}
	if cfg.DefaultModel != "big-qwen" || cfg.DefaultThinking != "high" {
		t.Errorf("model/thinking = %q/%q", cfg.DefaultModel, cfg.DefaultThinking)
	}
	if cfg.ToolTimeoutSeconds != 33 || cfg.MaxToolIterations != 5 || cfg.MaxTokens != 512 {
		t.Errorf("ints not parsed: %+v", cfg)
	}
}

func TestThinkingLevels(t *testing.T) {
	if len(ThinkingLevels) != 4 {
		t.Errorf("expected 4 levels, got %v", ThinkingLevels)
	}
}
