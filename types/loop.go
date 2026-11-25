package types

import "time"

// Status is the coarse phase the loop is in, shown by the TUI.
type Status string

const (
	StatusIdle     Status = "idle"
	StatusThinking Status = "thinking" // model is generating
	StatusTool     Status = "tool"     // a tool is running
)

// Entry is one item of the transcript, the single source of truth for both the
// TUI display and (derived) the context sent to the model.
type Entry struct {
	Role       string      // "user" | "assistant" | "tool"
	Content    string      // user prompt, or assistant text
	Thinking   string      // assistant reasoning
	ToolCalls  []ToolCall  // tool calls an assistant entry requested
	ToolResult *ToolResult // output of a "tool" entry
	Time       time.Time
}

// Snapshot is an immutable copy of the loop's observable state, taken under
// lock so the TUI can render without racing the loop goroutine.
type Snapshot struct {
	Model         string
	ThinkingLevel string
	Status        Status
	Elapsed       time.Duration // since the current prompt was sent
	StartedAt     time.Time
	Busy          bool
	ContextUsed   int
	ContextMax    int
	Transcript    []Entry
	ShowThinking  bool
	ShowToolRaw   bool
}

// Command describes one ":" command shared by the TUI (autocomplete) and the
// loop (dispatch).
type Command struct {
	Name string // e.g. "model"
	Args string // human-readable argument hint, e.g. "<name>"
	Desc string // one-line description
}

// Commands is the canonical list of commands the harness understands.
var Commands = []Command{
	{Name: "help", Args: "", Desc: "show this help"},
	{Name: "models", Args: "", Desc: "list available models"},
	{Name: "model", Args: "<name>", Desc: "switch the active model"},
	{Name: "load", Args: "<name>", Desc: "load a model into memory"},
	{Name: "thinking", Args: "<off|low|medium|high>", Desc: "set thinking level"},
	{Name: "thinking-levels", Args: "", Desc: "list thinking levels"},
	{Name: "show-thinking", Args: "", Desc: "show model reasoning"},
	{Name: "hide-thinking", Args: "", Desc: "hide model reasoning"},
	{Name: "show-tools", Args: "", Desc: "show raw tool output"},
	{Name: "hide-tools", Args: "", Desc: "show tool summaries only"},
	{Name: "context", Args: "", Desc: "show context usage"},
	{Name: "clear", Args: "", Desc: "clear the conversation"},
	{Name: "quit", Args: "", Desc: "exit the harness"},
}

// LoopForTui is the narrow "import" interface the TUI depends on. It exposes
// only observers and the two actions the TUI needs; the TUI never sees the
// concrete loop, so its scope is clearly defined.
type LoopForTui interface {
	// Observers.
	Snapshot() Snapshot
	Models() []ModelInfo

	// Actions.
	SubmitPrompt(text string) error
	SubmitCommand(cmd string) (string, error)
	Interrupt()
}

// LoopInterface is the full interface implemented by service/loop. The main
// wiring only needs LoopForTui for the TUI; LoopInterface is the complete
// contract so other consumers can hold the loop without reaching for internals.
type LoopInterface interface {
	LoopForTui
}

// TuiInterface is implemented by service/tui. main only calls Start.
type TuiInterface interface {
	Start() error
}
