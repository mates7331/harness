// Package loop implements types.LoopInterface. It owns the conversation: it
// builds context, drives the API and tools, and exposes a narrow observer
// surface for the TUI (types.LoopForTui).
package loop

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"harness/types"
)

// Loop is the concrete implementation of types.LoopInterface / types.LoopForTui.
type Loop struct {
	api   types.ApiInterface
	tools types.ToolsInterface
	cfg   *types.Config

	mu            sync.Mutex
	model         string
	thinkingLevel string
	status        types.Status
	startedAt     time.Time
	elapsed       time.Duration // frozen duration of the last completed run
	busy          bool
	ctxUsed       int
	ctxMax        int
	showThinking  bool
	showToolRaw   bool
	transcript    []types.Entry
	systemPrompt  string
	toolDefs      []types.ToolDef
	models        []types.ModelInfo
	cancel        context.CancelFunc
}

// NewLoop wires a loop to its api and tools and loads static context. It returns
// the loop even when optional inputs (system context file, model list) are
// missing, logging warnings instead of failing.
func NewLoop(api types.ApiInterface, tools types.ToolsInterface, cfg *types.Config) *Loop {
	l := &Loop{
		api:           api,
		tools:         tools,
		cfg:           cfg,
		model:         cfg.DefaultModel,
		thinkingLevel: normalizeThinking(cfg.DefaultThinking),
		showThinking:  true,
		showToolRaw:   true,
	}

	if b, err := os.ReadFile(cfg.SystemContextFile); err == nil {
		l.systemPrompt = strings.TrimSpace(string(b))
	} else {
		log.Printf("loop: no system context at %s: %v", cfg.SystemContextFile, err)
	}

	l.toolDefs = tools.List()
	if len(l.toolDefs) == 0 {
		log.Printf("loop: no tools found in %s", cfg.ToolsDir)
	}

	l.refreshModels()
	l.setContextMax(l.model)
	return l
}

// Snapshot implements types.LoopForTui.
func (l *Loop) Snapshot() types.Snapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := types.Snapshot{
		Model:         l.model,
		ThinkingLevel: l.thinkingLevel,
		Status:        l.status,
		StartedAt:     l.startedAt,
		Busy:          l.busy,
		ContextUsed:   l.ctxUsed,
		ContextMax:    l.ctxMax,
		ShowThinking:  l.showThinking,
		ShowToolRaw:   l.showToolRaw,
	}
	if l.busy && !l.startedAt.IsZero() {
		s.Elapsed = time.Since(l.startedAt)
	} else {
		s.Elapsed = l.elapsed // frozen once the run finishes
	}
	s.Transcript = make([]types.Entry, len(l.transcript))
	copy(s.Transcript, l.transcript)
	return s
}

// Models implements types.LoopForTui.
func (l *Loop) Models() []types.ModelInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]types.ModelInfo, len(l.models))
	copy(out, l.models)
	return out
}

// SubmitPrompt implements types.LoopForTui. It runs the agentic loop
// asynchronously so the TUI stays responsive.
func (l *Loop) SubmitPrompt(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	l.mu.Lock()
	if l.busy {
		l.mu.Unlock()
		return errors.New("already working")
	}
	l.busy = true
	l.status = types.StatusThinking
	l.startedAt = time.Now()
	l.elapsed = 0
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	l.transcript = append(l.transcript, types.Entry{Role: "user", Content: text, Time: time.Now()})
	l.mu.Unlock()

	go l.run(ctx, cancel)
	return nil
}

// Interrupt implements types.LoopForTui.
func (l *Loop) Interrupt() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cancel != nil {
		l.cancel()
	}
}

// SubmitCommand implements types.LoopForTui. It handles every ":" command except
// help/quit, which the TUI owns.
func (l *Loop) SubmitCommand(cmd string) (string, error) {
	parts := strings.Fields(cmd)
	if len(parts) == 0 {
		return "", nil
	}
	name := strings.ToLower(strings.TrimPrefix(parts[0], ":"))
	arg := ""
	if len(parts) > 1 {
		arg = strings.Join(parts[1:], " ")
	}

	switch name {
	case "models":
		return l.listModels(), nil
	case "model":
		return l.switchModel(arg)
	case "load":
		return l.loadModel(arg)
	case "thinking":
		return l.setThinking(arg)
	case "thinking-levels", "thinking_levels":
		return "thinking levels: " + strings.Join(types.ThinkingLevels, " "), nil
	case "show-thinking", "show_thinking":
		l.setShowThinking(true)
		return "showing thinking", nil
	case "hide-thinking", "hide_thinking":
		l.setShowThinking(false)
		return "hiding thinking", nil
	case "show-tools", "show_tools":
		l.setShowToolRaw(true)
		return "showing raw tool output", nil
	case "hide-tools", "hide_tools":
		l.setShowToolRaw(false)
		return "showing tool summaries only", nil
	case "context":
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.contextLine(), nil
	case "clear":
		l.mu.Lock()
		l.transcript = l.transcript[:0]
		l.ctxUsed = 0
		l.startedAt = time.Time{}
		l.elapsed = 0
		l.mu.Unlock()
		return "conversation cleared", nil
	default:
		return "", fmt.Errorf("unknown command :%s (try :help)", name)
	}
}

// ---- internals -------------------------------------------------------------

func (l *Loop) run(ctx context.Context, cancel context.CancelFunc) {
	defer func() {
		l.mu.Lock()
		l.busy = false
		l.status = types.StatusIdle
		l.elapsed = time.Since(l.startedAt)
		l.cancel = nil
		l.mu.Unlock()
		cancel()
	}()

	for iter := 0; iter < l.cfg.MaxToolIterations; iter++ {
		msgs := l.buildMessages()

		// Reserve the assistant entry now so the TUI can show live streaming.
		l.mu.Lock()
		l.transcript = append(l.transcript, types.Entry{Role: "assistant", Time: time.Now()})
		ai := len(l.transcript) - 1
		l.mu.Unlock()

		resp, err := l.api.ChatStream(ctx, l.request(msgs), func(d types.StreamDelta) {
			l.mu.Lock()
			e := &l.transcript[ai]
			if d.Content != "" {
				e.Content += d.Content
			}
			if d.Thinking != "" {
				e.Thinking += d.Thinking
			}
			l.mu.Unlock()
		})
		if err != nil {
			l.finishInterrupted(ai, err)
			return
		}

		l.mu.Lock()
		l.transcript[ai].Content = resp.Content
		l.transcript[ai].Thinking = resp.Thinking
		l.transcript[ai].ToolCalls = resp.ToolCalls
		l.mu.Unlock()

		// Refresh the context fill from the server's /slots endpoint: the
		// completion's usage.prompt_tokens is only the increment processed for
		// this request, not the total context in the slot.
		l.refreshContextUsage()

		if len(resp.ToolCalls) == 0 {
			return // assistant answered directly
		}

		// Run each requested tool, then loop so the model can respond to results.
		for _, tc := range resp.ToolCalls {
			l.mu.Lock()
			l.status = types.StatusTool
			l.mu.Unlock()

			res, _ := l.tools.Execute(ctx, tc, time.Duration(l.cfg.ToolTimeoutSeconds)*time.Second)

			l.mu.Lock()
			l.transcript = append(l.transcript, types.Entry{Role: "tool", ToolResult: &res, Time: time.Now()})
			l.status = types.StatusThinking
			l.mu.Unlock()
		}
	}

	l.mu.Lock()
	l.transcript = append(l.transcript, types.Entry{
		Role:    "assistant",
		Content: "(stopped: reached max tool iterations)",
		Time:    time.Now(),
	})
	l.mu.Unlock()
}

func (l *Loop) finishInterrupted(ai int, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := &l.transcript[ai]
	if err == context.Canceled || strings.Contains(err.Error(), "context canceled") {
		if strings.TrimSpace(e.Content) == "" && strings.TrimSpace(e.Thinking) == "" {
			e.Content = "(interrupted)"
		}
		return
	}
	e.Content = fmt.Sprintf("(error: %v)", err)
}

// request builds the API request for the current state.
func (l *Loop) request(msgs []types.ChatMessage) types.ChatRequest {
	l.mu.Lock()
	model, level := l.model, l.thinkingLevel
	l.mu.Unlock()

	tools := make([]types.Tool, 0, len(l.toolDefs))
	for _, d := range l.toolDefs {
		tools = append(tools, types.FunctionTool(d))
	}

	req := types.ChatRequest{
		Model:     model,
		Messages:  msgs,
		Tools:     tools,
		MaxTokens: l.cfg.MaxTokens,
		Stream:    true,
	}
	req.SetThinkingLevel(level)
	return req
}

// buildMessages derives the context from the transcript, honouring the config
// flags for thinking and raw tool output.
func (l *Loop) buildMessages() []types.ChatMessage {
	l.mu.Lock()
	defer l.mu.Unlock()

	msgs := make([]types.ChatMessage, 0, len(l.transcript)+2)
	sys := l.systemPrompt
	if len(l.toolDefs) > 0 {
		sys += "\n\nAvailable tools:\n" + toolsDoc(l.toolDefs)
	}
	msgs = append(msgs, types.ChatMessage{Role: "system", Content: sys})

	for _, e := range l.transcript {
		switch e.Role {
		case "user":
			msgs = append(msgs, types.ChatMessage{Role: "user", Content: e.Content})
		case "assistant":
			content := e.Content
			if l.cfg.AppendThinkingToContext && e.Thinking != "" {
				if content == "" {
					content = e.Thinking
				} else {
					content = "<thinking>\n" + e.Thinking + "\n</thinking>\n\n" + content
				}
			}
			// The server rejects an assistant message with neither content nor
			// tool calls (a turn where the model only reasoned and produced
			// nothing else, e.g. it ran out of tokens mid-think). Skip such
			// entries so they don't poison later requests.
			if content == "" && len(e.ToolCalls) == 0 {
				continue
			}
			m := types.ChatMessage{Role: "assistant", Content: content}
			if len(e.ToolCalls) > 0 {
				m.ToolCalls = make([]types.ToolCallMessage, 0, len(e.ToolCalls))
				for _, tc := range e.ToolCalls {
					m.ToolCalls = append(m.ToolCalls, types.ToolCallMessageFrom(tc))
				}
			}
			msgs = append(msgs, m)
		case "tool":
			if e.ToolResult == nil {
				continue
			}
			content := e.ToolResult.Summary
			if l.cfg.AppendRawToolOutput {
				content = e.ToolResult.Raw
			}
			if e.ToolResult.Error != "" {
				content = "error: " + e.ToolResult.Error + "\n" + content
			}
			msgs = append(msgs, types.ChatMessage{
				Role:       "tool",
				Content:    content,
				ToolCallID: e.ToolResult.ToolCallID,
			})
		}
	}
	return msgs
}

// ---- command helpers -------------------------------------------------------

func (l *Loop) refreshModels() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if models, err := l.api.ListModels(ctx); err == nil {
		l.mu.Lock()
		l.models = models
		l.mu.Unlock()
	} else {
		log.Printf("loop: listing models: %v", err)
	}
}

func (l *Loop) listModels() string {
	l.refreshModels()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.models) == 0 {
		return "no models reported"
	}
	parts := make([]string, 0, len(l.models))
	for _, m := range l.models {
		state := "unloaded"
		if m.Loaded {
			state = "loaded"
		}
		parts = append(parts, fmt.Sprintf("%s (%s, ctx %d)", m.ID, state, m.ContextLength))
	}
	return strings.Join(parts, "\n")
}

func (l *Loop) switchModel(arg string) (string, error) {
	if arg == "" {
		return "", errors.New("usage: :model <name>")
	}
	l.mu.Lock()
	found := false
	for _, m := range l.models {
		if m.ID == arg {
			found = true
			break
		}
	}
	l.mu.Unlock()
	if !found {
		return "", fmt.Errorf("unknown model %q (see :models)", arg)
	}
	l.mu.Lock()
	l.model = arg
	l.ctxUsed = 0
	l.mu.Unlock()
	l.setContextMax(arg)
	return fmt.Sprintf("model: %s", arg), nil
}

func (l *Loop) loadModel(arg string) (string, error) {
	if arg == "" {
		return "", errors.New("usage: :load <name>")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := l.api.LoadModel(ctx, arg); err != nil {
		return "", fmt.Errorf("load %s: %w", arg, err)
	}
	return fmt.Sprintf("loaded %s", arg), nil
}

func (l *Loop) setThinking(arg string) (string, error) {
	arg = strings.ToLower(strings.TrimSpace(arg))
	level := normalizeThinking(arg)
	if level == "" {
		return "", fmt.Errorf("invalid thinking level %q (choose %s)", arg, strings.Join(types.ThinkingLevels, "|"))
	}
	l.mu.Lock()
	l.thinkingLevel = level
	l.mu.Unlock()
	return fmt.Sprintf("thinking: %s", level), nil
}

func (l *Loop) setShowThinking(v bool) {
	l.mu.Lock()
	l.showThinking = v
	l.mu.Unlock()
}

func (l *Loop) setShowToolRaw(v bool) {
	l.mu.Lock()
	l.showToolRaw = v
	l.mu.Unlock()
}

func (l *Loop) setContextMax(model string) {
	// Start from the model's advertised context length, then prefer the
	// server's actual context window (its --ctx-size) when available.
	max := 0
	l.mu.Lock()
	for _, m := range l.models {
		if m.ID == model {
			max = m.ContextLength
			break
		}
	}
	l.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if u, err := l.api.ContextUsage(ctx, model); err == nil && u.Max > 0 {
		max = u.Max
	}

	l.mu.Lock()
	l.ctxMax = max
	l.mu.Unlock()
}

// refreshContextUsage pulls the authoritative context fill from the server's
// /slots endpoint and updates the displayed used/max figures. The completion's
// usage.prompt_tokens is not suitable here because it only counts the tokens
// newly evaluated for the current request (so it undercounts under prompt
// caching). Best-effort: on any error the previous figures are left unchanged.
func (l *Loop) refreshContextUsage() {
	l.mu.Lock()
	model := l.model
	l.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, err := l.api.ContextUsage(ctx, model)
	if err != nil {
		return
	}

	l.mu.Lock()
	if u.Max > 0 {
		l.ctxMax = u.Max
	}
	l.ctxUsed = u.Used
	l.mu.Unlock()
}

func (l *Loop) contextLine() string {
	if l.ctxMax <= 0 {
		return fmt.Sprintf("context: %d tokens used (window unknown)", l.ctxUsed)
	}
	pct := 0
	if l.ctxMax > 0 {
		pct = l.ctxUsed * 100 / l.ctxMax
	}
	return fmt.Sprintf("context: %d / %d (%d%%)", l.ctxUsed, l.ctxMax, pct)
}

func normalizeThinking(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, lvl := range types.ThinkingLevels {
		if s == lvl {
			return lvl
		}
	}
	return ""
}

func toolsDoc(defs []types.ToolDef) string {
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, "- "+d.Name+": "+d.Description)
	}
	sort.Strings(names)
	return strings.Join(names, "\n")
}
