package tui

import (
	"os"
	"strings"
	"testing"

	"harness/types"
)

func TestStartRejectsNonTerminal(t *testing.T) {
	if isTerminal(int(os.Stdin.Fd())) && isTerminal(int(os.Stdout.Fd())) {
		t.Skip("test runner has a terminal on stdin/stdout")
	}
	err := NewTui(nil, nil).Start()
	if err == nil {
		t.Fatal("Start succeeded without a terminal")
	}
	if !strings.Contains(err.Error(), "not a terminal") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestWrapTo(t *testing.T) {
	got := wrapTo("hello world this is a test", 10)
	if len(got) == 0 {
		t.Fatal("no lines")
	}
	// every line must be <= width
	for _, l := range got {
		if len([]rune(l)) > 10 {
			t.Errorf("line %q exceeds width", l)
		}
	}
}

func TestWrapToMultiline(t *testing.T) {
	got := wrapTo("a\nbb\nccc", 10)
	if len(got) != 3 {
		t.Errorf("got %d lines: %v", len(got), got)
	}
}

func TestCommandToken(t *testing.T) {
	tr := &Tui{buf: []rune(":mod"), cursor: 4}
	if tr.commandToken() != "mod" {
		t.Errorf("token = %q", tr.commandToken())
	}
	tr = &Tui{buf: []rune(":model big"), cursor: 6}
	if tr.commandToken() != "model" {
		t.Errorf("token = %q", tr.commandToken())
	}
}

func TestAutocomplete(t *testing.T) {
	tr := &Tui{buf: []rune(":thi"), cursor: 4}
	tr.autocomplete()
	if string(tr.buf) != ":thinking" {
		t.Errorf("autocomplete buf = %q", string(tr.buf))
	}
}

func TestStatusAndMetaLines(t *testing.T) {
	snap := types.Snapshot{
		Model:         "small-qwen",
		ThinkingLevel: "medium",
		Status:        types.StatusThinking,
		ContextUsed:   100,
		ContextMax:    65536,
	}
	tr := &Tui{width: 80, height: 24}
	if tr.metaLine(snap) == "" {
		t.Error("empty meta line")
	}
	if tr.statusLine(snap) == "" {
		t.Error("empty status line")
	}
}

func TestBuildLinesLayout(t *testing.T) {
	snap := types.Snapshot{
		Model:         "small-qwen",
		ThinkingLevel: "medium",
		Status:        types.StatusIdle,
		Transcript:    []types.Entry{{Role: "user", Content: "hello"}, {Role: "assistant", Content: "hi there"}},
		ShowThinking:  true,
		ShowToolRaw:   true,
	}
	tr := &Tui{width: 40, height: 10, buf: []rune(":model")}
	lines := tr.buildLines(snap)
	if len(lines) != 10 {
		t.Fatalf("expected 10 lines, got %d", len(lines))
	}
	// Bottom three lines: status (autocomplete in command mode), prompt, meta.
	if lines[7] == "" {
		t.Errorf("status line empty")
	}
	if lines[8][:2] != "> " {
		t.Errorf("prompt line = %q", lines[8])
	}
	if lines[9] == "" {
		t.Errorf("meta line empty")
	}
	// Every line must fit the width.
	for i, l := range lines {
		if len([]rune(l)) > 40 {
			t.Errorf("line %d exceeds width: %q", i, l)
		}
	}
}
