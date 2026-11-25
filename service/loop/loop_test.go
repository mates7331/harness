package loop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"harness/types"
)

type fakeAPI struct {
	models []types.ModelInfo
	usage  types.ContextUsage
}

func (f *fakeAPI) ListModels(context.Context) ([]types.ModelInfo, error) { return f.models, nil }
func (f *fakeAPI) LoadModel(context.Context, string) error               { return nil }
func (f *fakeAPI) ThinkingLevels() []string                              { return types.ThinkingLevels }
func (f *fakeAPI) Chat(context.Context, types.ChatRequest) (*types.ChatResponse, error) {
	return &types.ChatResponse{}, nil
}
func (f *fakeAPI) ChatStream(context.Context, types.ChatRequest, func(types.StreamDelta)) (*types.ChatResponse, error) {
	return &types.ChatResponse{}, nil
}
func (f *fakeAPI) ContextUsage(context.Context, string) (types.ContextUsage, error) {
	return f.usage, nil
}

type fakeTools struct{}

func (f *fakeTools) List() []types.ToolDef { return nil }
func (f *fakeTools) Execute(context.Context, types.ToolCall, time.Duration) (types.ToolResult, error) {
	return types.ToolResult{}, nil
}

func testLoop(t *testing.T) *Loop {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "system-context.txt"), []byte("be concise"), 0o600)

	cfg := types.DefaultConfig()
	cfg.SystemContextFile = filepath.Join(dir, "system-context.txt")
	cfg.ToolsDir = filepath.Join(dir, "tools")
	cfg.DefaultModel = "small-qwen"
	cfg.DefaultThinking = "medium"

	api := &fakeAPI{
		models: []types.ModelInfo{
			{ID: "small-qwen", ContextLength: 65536},
			{ID: "big-qwen", ContextLength: 65536},
		},
		usage: types.ContextUsage{Used: 0, Max: 65536},
	}
	return NewLoop(api, &fakeTools{}, cfg)
}

func TestCommands(t *testing.T) {
	l := testLoop(t)

	if _, err := l.SubmitCommand(":thinking high"); err != nil {
		t.Fatalf("thinking: %v", err)
	}
	if l.Snapshot().ThinkingLevel != "high" {
		t.Errorf("thinking level = %q", l.Snapshot().ThinkingLevel)
	}

	if _, err := l.SubmitCommand(":thinking bogus"); err == nil {
		t.Errorf("expected error for bogus thinking")
	}

	if msg, err := l.SubmitCommand(":model big-qwen"); err != nil || msg == "" {
		t.Errorf("model switch: %q %v", msg, err)
	}
	if l.Snapshot().Model != "big-qwen" {
		t.Errorf("model = %q", l.Snapshot().Model)
	}

	if _, err := l.SubmitCommand(":model nope"); err == nil {
		t.Errorf("expected error for unknown model")
	}

	if _, err := l.SubmitCommand(":hide-thinking"); err != nil {
		t.Errorf("hide-thinking: %v", err)
	}
	if l.Snapshot().ShowThinking {
		t.Errorf("ShowThinking should be false")
	}

	if msg, err := l.SubmitCommand(":context"); err != nil || msg == "" {
		t.Errorf("context: %q %v", msg, err)
	}

	// Seed a transcript entry directly, then clear it.
	l.mu.Lock()
	l.transcript = append(l.transcript, types.Entry{Role: "user", Content: "hello"})
	l.mu.Unlock()
	_, _ = l.SubmitCommand(":clear")
	if len(l.Snapshot().Transcript) != 0 {
		t.Errorf("expected empty transcript after clear, got %d", len(l.Snapshot().Transcript))
	}

	if _, err := l.SubmitCommand(":definitely-not-a-command"); err == nil {
		t.Errorf("expected error for unknown command")
	}
}

func TestSubmitPromptWhileBusy(t *testing.T) {
	l := testLoop(t)
	// Force busy without waiting on a goroutine.
	l.mu.Lock()
	l.busy = true
	l.mu.Unlock()

	if err := l.SubmitPrompt("hi"); err == nil {
		t.Errorf("expected busy error")
	}
}

func TestElapsedFreeze(t *testing.T) {
	l := testLoop(t)

	// Idle: Snapshot must return the frozen elapsed, not a live time.Since.
	l.mu.Lock()
	l.busy = false
	l.startedAt = time.Now().Add(-3 * time.Second)
	l.elapsed = 3 * time.Second
	l.mu.Unlock()
	if got := l.Snapshot().Elapsed; got != 3*time.Second {
		t.Errorf("frozen elapsed = %v, want 3s", got)
	}

	// Busy: Snapshot must return a live elapsed.
	l.mu.Lock()
	l.busy = true
	l.startedAt = time.Now()
	l.mu.Unlock()
	if got := l.Snapshot().Elapsed; got > time.Second {
		t.Errorf("live elapsed too large: %v", got)
	}
}

// blockingAPI blocks ChatStream until the context is cancelled, so tests can
// observe loop state without the run goroutine racing ahead.
type blockingAPI struct{ fakeAPI }

func (b *blockingAPI) ChatStream(ctx context.Context, req types.ChatRequest, onDelta func(types.StreamDelta)) (*types.ChatResponse, error) {
	<-ctx.Done()
	return &types.ChatResponse{}, ctx.Err()
}

func TestContextFreezeOnSubmit(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "system-context.txt"), []byte("be concise"), 0o600)
	cfg := types.DefaultConfig()
	cfg.SystemContextFile = filepath.Join(dir, "system-context.txt")
	cfg.ToolsDir = filepath.Join(dir, "tools")

	api := &blockingAPI{fakeAPI{
		models: []types.ModelInfo{{ID: "small-qwen", ContextLength: 65536}},
		usage:  types.ContextUsage{Max: 65536},
	}}
	l := NewLoop(api, &fakeTools{}, cfg)

	l.mu.Lock()
	l.ctxUsed = 1234
	l.mu.Unlock()

	if err := l.SubmitPrompt("hi"); err != nil {
		t.Fatal(err)
	}
	// The run goroutine is blocked in ChatStream; ctx must still be the frozen
	// previous value, not reset to 0.
	if got := l.Snapshot().ContextUsed; got != 1234 {
		t.Errorf("ctx reset on submit: got %d, want 1234", got)
	}

	l.Interrupt()
	for i := 0; i < 200 && l.Snapshot().Busy; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if l.Snapshot().Busy {
		t.Errorf("loop did not stop after interrupt")
	}
}

func TestRefreshContextUsage(t *testing.T) {
	l := testLoop(t)

	// Simulate the misleading incremental value the completion would report.
	l.mu.Lock()
	l.ctxUsed = 59
	l.mu.Unlock()

	api := l.api.(*fakeAPI)
	api.usage = types.ContextUsage{Used: 900, Max: 65536}

	l.refreshContextUsage()

	s := l.Snapshot()
	if s.ContextUsed != 900 {
		t.Errorf("ContextUsed = %d, want 900", s.ContextUsed)
	}
	if s.ContextMax != 65536 {
		t.Errorf("ContextMax = %d, want 65536", s.ContextMax)
	}
}

func assistantMessages(msgs []types.ChatMessage) []types.ChatMessage {
	var out []types.ChatMessage
	for _, m := range msgs {
		if m.Role == "assistant" {
			out = append(out, m)
		}
	}
	return out
}

func TestBuildMessagesSkipsEmptyAssistant(t *testing.T) {
	l := testLoop(t)
	l.mu.Lock()
	l.transcript = []types.Entry{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "", Thinking: "just pondering", ToolCalls: nil}, // thinking-only turn
		{Role: "assistant", Content: "real answer"},
	}
	l.mu.Unlock()

	got := assistantMessages(l.buildMessages())
	if len(got) != 1 {
		t.Fatalf("expected 1 assistant message, got %d: %+v", len(got), got)
	}
	if got[0].Content != "real answer" {
		t.Errorf("content = %q, want %q", got[0].Content, "real answer")
	}
}

func TestBuildMessagesThinkingOnlyIncludedWhenEnabled(t *testing.T) {
	l := testLoop(t)
	l.cfg.AppendThinkingToContext = true
	l.mu.Lock()
	l.transcript = []types.Entry{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "", Thinking: "pondering", ToolCalls: nil},
	}
	l.mu.Unlock()

	got := assistantMessages(l.buildMessages())
	if len(got) != 1 {
		t.Fatalf("expected 1 assistant message, got %d", len(got))
	}
	if got[0].Content != "pondering" {
		t.Errorf("content = %q, want %q", got[0].Content, "pondering")
	}
}

func TestBuildMessagesKeepsToolCallOnlyAssistant(t *testing.T) {
	l := testLoop(t)
	l.mu.Lock()
	l.transcript = []types.Entry{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "", Thinking: "", ToolCalls: []types.ToolCall{{ID: "c1", Name: "shell", Arguments: map[string]any{"command": "pwd"}}}},
	}
	l.mu.Unlock()

	got := assistantMessages(l.buildMessages())
	if len(got) != 1 {
		t.Fatalf("expected 1 assistant message, got %d", len(got))
	}
	if len(got[0].ToolCalls) != 1 {
		t.Errorf("expected 1 tool call, got %d", len(got[0].ToolCalls))
	}
}
