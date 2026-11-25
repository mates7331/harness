package types

import (
	"context"
	"time"
)

// ToolDef is the model-facing description of a tool: a name, a description and
// a JSON Schema for its parameters. It is loaded from <tool>.json.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolCall is a single invocation the model asked for. It is also the JSON the
// harness pipes into a tool executable on stdin.
type ToolCall struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

// ToolResult is the outcome of executing a tool. Raw is the full payload (for
// the bundled tools: file lines or shell output); Summary is the short metadata
// version (file size or exit code) meant for display, and for context when
// append_raw_tool_output is disabled.
type ToolResult struct {
	ToolCallID string        `json:"tool_call_id"`
	Name       string        `json:"name"`
	Raw        string        `json:"raw"`
	Summary    string        `json:"summary"`
	Error      string        `json:"error,omitempty"`
	Duration   time.Duration `json:"duration"`
}

// ToolsInterface is implemented by service/tools. The loop depends on this
// interface, never on the concrete type.
type ToolsInterface interface {
	// List returns the definitions of every discovered tool.
	List() []ToolDef
	// Execute runs the <tool> executable with the call as JSON on stdin and
	// returns its parsed result. timeout overrides the default; the per-call
	// "timeout" argument (if any) has already been applied by the caller.
	Execute(ctx context.Context, call ToolCall, timeout time.Duration) (ToolResult, error)
}
