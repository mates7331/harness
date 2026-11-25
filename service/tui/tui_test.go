package tui

import (
	"os"
	"strings"
	"testing"
	"time"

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

// The editor runs on the render goroutine (see Start), so the periodic repaint
// cannot overwrite it. The reader goroutine must park instead of competing with
// the editor for terminal input.
func TestReadLoopParksDuringEditor(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()

	tr := NewTui(nil, nil)
	tr.in = r
	go tr.readLoop()

	if _, err := w.Write([]byte{0x05}); err != nil { // ctrl-e
		t.Fatal(err)
	}
	select {
	case ev := <-tr.keys:
		if ev.k != keyCtrlE {
			t.Fatalf("first event = %v, want keyCtrlE", ev.k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reader did not report ctrl-e")
	}

	// Input typed while the editor is up belongs to the editor and must stay
	// in the terminal buffer.
	if _, err := w.Write([]byte("z")); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-tr.keys:
		t.Fatalf("reader consumed %v while the editor was active", ev.k)
	case <-time.After(50 * time.Millisecond):
	}

	// Once the editor returns, the reader resumes.
	tr.editorDone <- struct{}{}
	select {
	case ev := <-tr.keys:
		if ev.k != keyRune || ev.r != 'z' {
			t.Fatalf("resumed event = %v rune %q, want 'z'", ev.k, ev.r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reader did not resume after the editor")
	}
}

func TestDoEditorAppliesEditedBuffer(t *testing.T) {
	tr := &Tui{
		buf:    []rune("draft"),
		cursor: 5,
		editor: []string{"sh", "-c", `printf 'first line\nsecond line\n\n' > "$1"`, "sh"},
	}
	tr.doEditor()
	if got, want := string(tr.buf), "first line\nsecond line"; got != want {
		t.Fatalf("buf = %q, want %q", got, want)
	}
	if tr.cursor != len(tr.buf) {
		t.Errorf("cursor = %d, want %d", tr.cursor, len(tr.buf))
	}
	if tr.notice != "" {
		t.Errorf("unexpected notice: %q", tr.notice)
	}
}

func TestDoEditorKeepsBufferWhenEditorFails(t *testing.T) {
	tr := &Tui{
		buf:    []rune("keep me"),
		cursor: 7,
		editor: []string{"harness-no-such-editor"},
	}
	tr.doEditor()
	if got := string(tr.buf); got != "keep me" {
		t.Errorf("buf = %q after failed editor, want original", got)
	}
	if !strings.Contains(tr.notice, "editor:") {
		t.Errorf("notice = %q, want an editor error", tr.notice)
	}
}
