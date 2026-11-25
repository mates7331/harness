package types

import (
	"context"
	"encoding/json"
)

// Thinking levels supported by the harness. low/medium/high map to the
// OpenAI-compatible "reasoning_effort" parameter; off is best-effort (it sets
// enable_thinking=false, which a server may or may not honour).
const (
	ThinkingOff    = "off"
	ThinkingLow    = "low"
	ThinkingMedium = "medium"
	ThinkingHigh   = "high"
)

// ThinkingLevels is the ordered list of supported thinking strengths.
var ThinkingLevels = []string{ThinkingOff, ThinkingLow, ThinkingMedium, ThinkingHigh}

// ModelInfo describes one model as reported by the llama server.
type ModelInfo struct {
	ID            string   `json:"id"`
	Aliases       []string `json:"aliases"`
	ContextLength int      `json:"context_length"`
	Loaded        bool     `json:"loaded"`
}

// ToolCallMessage is an assistant tool call in the OpenAI request wire format.
// Arguments is a JSON string (not an object), as the wire format requires.
type ToolCallMessage struct {
	ID       string `json:"id"`
	Type     string `json:"type"` // "function"
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// ToolCallMessageFrom converts a parsed ToolCall (map arguments) into its wire
// form (string arguments).
func ToolCallMessageFrom(call ToolCall) ToolCallMessage {
	args, _ := json.Marshal(call.Arguments)
	m := ToolCallMessage{ID: call.ID, Type: "function"}
	m.Function.Name = call.Name
	m.Function.Arguments = string(args)
	return m
}

// ChatMessage is a single context message in OpenAI format.
type ChatMessage struct {
	Role       string            `json:"role"`                   // system|user|assistant|tool
	Content    string            `json:"content,omitempty"`      // text (or reasoning+text)
	ToolCallID string            `json:"tool_call_id,omitempty"` // role=tool
	ToolCalls  []ToolCallMessage `json:"tool_calls,omitempty"`   // role=assistant
}

// Tool is a tool in the OpenAI request wire format.
type Tool struct {
	Type     string  `json:"type"` // "function"
	Function ToolDef `json:"function"`
}

// FunctionTool wraps a ToolDef for inclusion in a ChatRequest.
func FunctionTool(def ToolDef) Tool {
	return Tool{Type: "function", Function: def}
}

// ChatRequest is the body sent to /v1/chat/completions.
type ChatRequest struct {
	Model           string        `json:"model"`
	Messages        []ChatMessage `json:"messages"`
	Tools           []Tool        `json:"tools,omitempty"`
	MaxTokens       int           `json:"max_tokens,omitempty"`
	Temperature     float64       `json:"temperature,omitempty"`
	TopP            float64       `json:"top_p,omitempty"`
	Stream          bool          `json:"stream"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	EnableThinking  *bool         `json:"enable_thinking,omitempty"`
}

// SetThinkingLevel translates a logical level (off|low|medium|high) into the
// request fields the server understands.
func (r *ChatRequest) SetThinkingLevel(level string) {
	switch level {
	case ThinkingLow, ThinkingMedium, ThinkingHigh:
		r.ReasoningEffort = level
		r.EnableThinking = nil
	default:
		r.ReasoningEffort = ""
		off := false
		r.EnableThinking = &off
	}
}

// StreamDelta is a single streaming increment pushed to the callback.
type StreamDelta struct {
	Content  string // assistant text
	Thinking string // reasoning text
}

// ChatResponse is the assembled result of one completion.
type ChatResponse struct {
	Content          string
	Thinking         string
	ToolCalls        []ToolCall
	FinishReason     string
	PromptTokens     int
	CompletionTokens int
}

// ContextUsage reports how much of the context window is in use.
type ContextUsage struct {
	Used int
	Max  int
}

// ApiInterface is implemented by service/api. It encapsulates all communication
// with the llama server's OpenAI-compatible endpoint.
type ApiInterface interface {
	// ListModels returns every available model and its load state.
	ListModels(ctx context.Context) ([]ModelInfo, error)
	// LoadModel forces a model into memory (the server autoloads on request;
	// this issues a minimal completion to warm it up).
	LoadModel(ctx context.Context, modelID string) error
	// ThinkingLevels returns the thinking strengths the harness supports.
	ThinkingLevels() []string
	// Chat performs a single non-streaming completion.
	Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error)
	// ChatStream performs a streaming completion, invoking onDelta for every
	// content/reasoning increment, and returns the assembled response.
	ChatStream(ctx context.Context, req ChatRequest, onDelta func(StreamDelta)) (*ChatResponse, error)
	// ContextUsage returns the context fill for a model, best-effort.
	ContextUsage(ctx context.Context, modelID string) (ContextUsage, error)
}
