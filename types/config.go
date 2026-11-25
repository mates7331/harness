package types

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds every tunable for the harness. It is loaded from
// ~/harness/config.toml (or $HARNESS_HOME/config.toml); missing keys and a
// missing file fall back to DefaultConfig.
type Config struct {
	// LlamaServerURL is the OpenAI-compatible base URL, e.g. "host.docker.internal:9000".
	LlamaServerURL string
	// AppendThinkingToContext controls whether the model's reasoning is fed back
	// into the context of subsequent turns.
	AppendThinkingToContext bool
	// AppendRawToolOutput controls whether raw tool output (vs. the summary) is
	// fed back into the context. The bundled tools keep the payload in raw and
	// only metadata in the summary, so this defaults to true.
	AppendRawToolOutput bool
	// DefaultModel and DefaultThinking are used when the harness starts.
	DefaultModel    string
	DefaultThinking string
	// ToolTimeoutSeconds is the default per-tool execution timeout.
	ToolTimeoutSeconds int
	// MaxToolIterations caps the agentic tool loop per prompt.
	MaxToolIterations int
	// MaxTokens caps each model response.
	MaxTokens int
	// SystemContextFile is the static system prompt.
	SystemContextFile string
	// ToolsDir is the directory scanned for <tool>/<tool>.json pairs.
	ToolsDir string
	// Home is the harness home directory (~/harness).
	Home string
}

// DefaultConfig returns a sensible baseline. It does not read any file.
func DefaultConfig() *Config {
	home := HarnessHome()
	return &Config{
		LlamaServerURL:          "http://host.docker.internal:9000",
		AppendThinkingToContext: false,
		AppendRawToolOutput:     true,
		DefaultModel:            "small-qwen",
		DefaultThinking:         ThinkingMedium,
		ToolTimeoutSeconds:      10,
		MaxToolIterations:       8,
		MaxTokens:               4096,
		SystemContextFile:       filepath.Join(home, "system-context.txt"),
		ToolsDir:                filepath.Join(home, "tools"),
		Home:                    home,
	}
}

// HarnessHome resolves the directory that holds config.toml, system-context.txt
// and tools/. $HARNESS_HOME wins, then ~/harness.
func HarnessHome() string {
	if h := os.Getenv("HARNESS_HOME"); h != "" {
		return h
	}
	if h := os.Getenv("HOME"); h != "" {
		return filepath.Join(h, "harness")
	}
	return "harness"
}

// LoadConfig reads a flat key=value TOML file. Unrecognised keys are ignored so
// the config file can outlive the code. Values are strings, ints or bools.
func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil // no config file: run on defaults
		}
		return nil, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimSpace(sc.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		if i := strings.Index(raw, "#"); i >= 0 {
			raw = strings.TrimSpace(raw[:i])
		}
		eq := strings.Index(raw, "=")
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(raw[:eq])
		val := strings.TrimSpace(raw[eq+1:])
		if err := cfg.set(key, val); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// set applies one key/value pair to the config.
func (c *Config) set(key, val string) error {
	key = strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	switch key {
	case "llama_server_url", "server_url", "url":
		c.LlamaServerURL = unquote(val)
	case "append_thinking_to_context", "append_thinking":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		c.AppendThinkingToContext = b
	case "append_raw_tool_output", "append_raw_output", "append_tool_raw_output":
		b, err := parseBool(val)
		if err != nil {
			return err
		}
		c.AppendRawToolOutput = b
	case "default_model", "model":
		c.DefaultModel = unquote(val)
	case "default_thinking", "thinking", "thinking_level":
		c.DefaultThinking = unquote(val)
	case "tool_timeout_seconds", "tool_timeout", "timeout":
		n, err := parseInt(val)
		if err != nil {
			return err
		}
		c.ToolTimeoutSeconds = n
	case "max_tool_iterations", "max_iterations":
		n, err := parseInt(val)
		if err != nil {
			return err
		}
		c.MaxToolIterations = n
	case "max_tokens":
		n, err := parseInt(val)
		if err != nil {
			return err
		}
		c.MaxTokens = n
	case "system_context_file", "system_context":
		c.SystemContextFile = unquote(val)
	case "tools_dir", "tools_directory":
		c.ToolsDir = unquote(val)
	default:
		// Unknown key: ignore so old configs keep working.
	}
	return nil
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(unquote(s)) {
	case "true", "yes", "on", "1":
		return true, nil
	case "false", "no", "off", "0":
		return false, nil
	}
	return false, fmt.Errorf("invalid bool %q", s)
}

func parseInt(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(unquote(s)))
}
