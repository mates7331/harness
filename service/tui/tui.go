// Package tui implements types.TuiInterface as a barebones raw-terminal UI.
// It depends only on types.LoopForTui, never on the concrete loop.
package tui

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"harness/types"
)

const (
	prefix = "> " // prompt prefix (the ":" for commands is typed by the user)
)

// key identifies a non-printable key event.
type key int

const (
	keyRune key = iota
	keyEnter
	keyBackspace
	keyTab
	keyCtrlC
	keyCtrlD
	keyCtrlE
	keyCtrlL
	keyCtrlU
	keyCtrlW
	keyUp
	keyDown
	keyLeft
	keyRight
	keyPageUp
	keyPageDown
	keyOther
)

type keyEvent struct {
	k key
	r rune
}

// logEntry is a command result shown in the chat area. after records how many
// transcript entries existed when it was produced, so output stays in
// chronological order as the conversation grows.
type logEntry struct {
	after int
	text  string
	isErr bool
}

// maxLogEntries caps local command output kept for scrollback.
const maxLogEntries = 100

// Tui is the concrete implementation of types.TuiInterface.
type Tui struct {
	loop types.LoopForTui
	cfg  *types.Config

	term   *termState
	in     *os.File  // stdin (a field so tests can substitute a pipe)
	out    io.Writer // frame output (a field so tests can capture frames)
	keys   chan keyEvent
	resize chan os.Signal
	editor []string // editor command + args from $EDITOR

	// editorDone lets the reader park itself while $EDITOR owns the terminal.
	// The editor runs on the render goroutine (see Start), so the periodic
	// repaint cannot overwrite the editor's screen.
	editorDone chan struct{}

	buf    []rune
	cursor int

	history []string
	histIdx int
	notice  string
	log     []logEntry // command results shown in the chat area
	scroll  int
	help    bool

	width, height int
}

// NewTui builds a Tui over the given narrow loop interface.
func NewTui(loop types.LoopForTui, cfg *types.Config) *Tui {
	return &Tui{
		loop:       loop,
		cfg:        cfg,
		in:         os.Stdin,
		out:        os.Stdout,
		keys:       make(chan keyEvent, 64),
		resize:     make(chan os.Signal, 1),
		editor:     editorArgs(),
		editorDone: make(chan struct{}),
	}
}

// Start implements types.TuiInterface.
func (t *Tui) Start() error {
	// A full-screen raw-mode UI is only meaningful on a real terminal. Bailing
	// out here keeps a piped/redirected run (CI, `compose up`, `up -d`) from
	// spinning forever writing escape sequences into a log stream.
	if !isTerminal(int(os.Stdin.Fd())) || !isTerminal(int(os.Stdout.Fd())) {
		return fmt.Errorf("stdin/stdout is not a terminal: run the TUI attached, e.g. " +
			"`docker compose run --rm harness` or `podman compose run --rm harness` " +
			"(`compose up` cannot drive a full-screen TUI)")
	}

	st, err := enableRaw()
	if err != nil {
		return err
	}
	t.term = st
	defer st.restore()

	// Alternate screen + hidden cursor for clean full-frame redraws.
	fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(os.Stdout, "\x1b[?25h\x1b[?1049l")

	t.width, t.height, _ = getSize()
	if t.width < 10 {
		t.width = 80
	}
	if t.height < 6 {
		t.height = 24
	}

	signal.Notify(t.resize, syscall.SIGWINCH)
	defer signal.Stop(t.resize)

	go t.readLoop()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	t.render()
	for {
		select {
		case ev := <-t.keys:
			if ev.k == keyCtrlE {
				// Run the editor here, on the same goroutine as the ticker
				// below, so no frame can be painted while it is up.
				t.doEditor()
				t.editorDone <- struct{}{}
				t.render()
				continue
			}
			if t.handleKey(ev) {
				return nil
			}
			t.render()
		case <-t.resize:
			t.width, t.height, _ = getSize()
			if t.width < 10 {
				t.width = 80
			}
			if t.height < 6 {
				t.height = 24
			}
			t.render()
		case <-ticker.C:
			t.render()
		}
	}
}

// ---- input -----------------------------------------------------------------

// stdin is the terminal input stream. It is a method so tests can swap the
// stream for a pipe without touching the process-wide os.Stdin.
func (t *Tui) stdin() *os.File {
	if t.in != nil {
		return t.in
	}
	return os.Stdin
}

func (t *Tui) readLoop() {
	for {
		ev, err := readKey(t.stdin())
		if err != nil {
			return
		}
		if ev.k == keyCtrlE {
			// Hand Ctrl-E to the render goroutine and stop reading stdin:
			// the editor owns the terminal (and its input) until it exits.
			// Reading on would steal keystrokes from the editor.
			t.keys <- ev
			<-t.editorDone
			continue
		}
		t.keys <- ev
	}
}

// doEditor runs $EDITOR on the current buffer and stores the result. It is
// called from Start's event loop, i.e. the goroutine that also repaints the
// TUI, so nothing is rendered while the editor owns the screen.
func (t *Tui) doEditor() {
	seed := string(t.buf)

	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("harness-prompt-%d.txt", os.Getpid()))
	if err := os.WriteFile(tmp, []byte(seed+"\n"), 0o600); err != nil {
		t.notice = "editor: " + err.Error()
		return
	}
	defer os.Remove(tmp)

	// Give the terminal back to the editor: leave the alternate screen, show
	// the cursor and restore cooked mode. Skipped when no terminal is attached
	// (unit tests), where there is nothing to hand over.
	if t.term != nil {
		fmt.Fprint(os.Stdout, "\x1b[?25h\x1b[?1049l")
		t.term.restore()
	}

	if len(t.editor) == 0 {
		t.notice = "editor: $EDITOR is empty"
		return
	}

	args := append(append([]string{}, t.editor[1:]...), tmp)
	cmd := exec.Command(t.editor[0], args...)
	cmd.Stdin = t.stdin()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()

	// Take the terminal back. Clear the alternate screen on re-entry so a
	// frame left over from before the editor cannot flash before the next
	// render.
	if t.term != nil {
		t.term.setRaw()
		fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[2J\x1b[H\x1b[?25l")
	}

	if runErr != nil {
		t.notice = "editor: " + runErr.Error() // keep the prompt as it was
		return
	}

	b, err := os.ReadFile(tmp)
	if err != nil {
		t.notice = "editor: " + err.Error()
		return
	}
	t.buf = []rune(normalizePrompt(string(b)))
	t.cursor = len(t.buf)
}

func editorArgs() []string {
	e := os.Getenv("EDITOR")
	if e == "" {
		e = os.Getenv("VISUAL")
	}
	args := strings.Fields(e)
	if len(args) == 0 {
		args = []string{"vi"}
	}
	return args
}

// ---- key handling ----------------------------------------------------------

// handleKey mutates state; it returns true to quit.
func (t *Tui) handleKey(ev keyEvent) bool {
	if t.help {
		t.help = false
		return false
	}

	switch ev.k {
	case keyCtrlD:
		return true
	case keyCtrlC:
		if t.loop.Snapshot().Busy {
			t.loop.Interrupt()
			t.notice = "interrupted"
		} else {
			return true
		}
	case keyEnter:
		return t.submit()
	case keyBackspace:
		if t.cursor > 0 {
			t.buf = append(t.buf[:t.cursor-1], t.buf[t.cursor:]...)
			t.cursor--
		}
	case keyTab:
		t.autocomplete()
	case keyLeft:
		if t.cursor > 0 {
			t.cursor--
		}
	case keyRight:
		if t.cursor < len(t.buf) {
			t.cursor++
		}
	case keyUp:
		t.historyUp()
	case keyDown:
		t.historyDown()
	case keyCtrlU:
		t.buf = t.buf[t.cursor:]
		t.cursor = 0
	case keyCtrlW:
		t.deleteWord()
	case keyCtrlL:
		t.scroll = 0
		t.render()
	case keyPageUp:
		t.scroll += (t.height / 2)
	case keyPageDown:
		t.scroll -= (t.height / 2)
		if t.scroll < 0 {
			t.scroll = 0
		}
	case keyRune:
		t.insert(ev.r)
	}
	return false
}

func (t *Tui) insert(r rune) {
	rs := make([]rune, 0, len(t.buf)+1)
	rs = append(rs, t.buf[:t.cursor]...)
	rs = append(rs, r)
	rs = append(rs, t.buf[t.cursor:]...)
	t.buf = rs
	t.cursor++
}

func (t *Tui) deleteWord() {
	i := t.cursor
	for i > 0 && t.buf[i-1] == ' ' {
		i--
	}
	for i > 0 && t.buf[i-1] != ' ' {
		i--
	}
	t.buf = append(t.buf[:i], t.buf[t.cursor:]...)
	t.cursor = i
}

func (t *Tui) historyUp() {
	if len(t.history) == 0 {
		return
	}
	if t.histIdx > 0 {
		t.histIdx--
	}
	t.buf = []rune(t.history[t.histIdx])
	t.cursor = len(t.buf)
}

func (t *Tui) historyDown() {
	if t.histIdx < len(t.history) {
		t.histIdx++
	}
	if t.histIdx >= len(t.history) {
		t.buf = t.buf[:0]
		t.cursor = 0
		return
	}
	t.buf = []rune(t.history[t.histIdx])
	t.cursor = len(t.buf)
}

func (t *Tui) submit() bool {
	text := strings.TrimSpace(string(t.buf))
	t.buf = t.buf[:0]
	t.cursor = 0
	if text == "" {
		return false
	}
	t.history = append(t.history, text)
	t.histIdx = len(t.history)
	t.scroll = 0
	t.notice = ""

	switch {
	case text == ":quit" || text == ":q" || text == ":exit":
		return true
	case text == ":help" || text == ":h":
		t.help = true
	default:
		if strings.HasPrefix(text, ":") {
			if commandName(text) == "clear" {
				t.log = nil
			}
			msg, err := t.loop.SubmitCommand(text)
			t.appendLog(err, msg)
		} else {
			if err := t.loop.SubmitPrompt(text); err != nil {
				t.notice = "error: " + err.Error()
			}
		}
	}
	return false
}

// appendLog records command output for the chat area. Output can be multi-line
// (e.g. :models), so it is wrapped there rather than forced into the one-line
// status bar — newlines in the status bar used to corrupt the whole frame.
func (t *Tui) appendLog(err error, msg string) {
	if err != nil {
		msg = "error: " + err.Error()
	}
	if strings.TrimSpace(msg) == "" {
		return
	}
	t.log = append(t.log, logEntry{
		after: len(t.loop.Snapshot().Transcript),
		text:  msg,
		isErr: err != nil,
	})
	if len(t.log) > maxLogEntries {
		t.log = t.log[len(t.log)-maxLogEntries:]
	}
}

// commandName extracts the command word from a ":" line.
func commandName(text string) string {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, ":")
	if i := strings.IndexAny(text, " \t"); i >= 0 {
		text = text[:i]
	}
	return strings.ToLower(text)
}

func (t *Tui) inCommand() bool {
	return len(t.buf) > 0 && t.buf[0] == ':'
}

// commandToken returns the command word after ":" up to the cursor.
func (t *Tui) commandToken() string {
	if !t.inCommand() {
		return ""
	}
	end := t.cursor
	if end > len(t.buf) {
		end = len(t.buf)
	}
	i := 1
	for i < end && t.buf[i] != ' ' {
		i++
	}
	return string(t.buf[1:i])
}

func (t *Tui) autocomplete() {
	if !t.inCommand() {
		return
	}
	token := t.commandToken()
	var matches []string
	for _, c := range types.Commands {
		if strings.HasPrefix(c.Name, token) {
			matches = append(matches, c.Name)
		}
	}
	if len(matches) == 0 {
		return
	}
	if len(matches) == 1 {
		t.replaceCommandToken(matches[0] + " ")
		return
	}
	cp := matches[0]
	for _, m := range matches[1:] {
		cp = commonPrefix(cp, m)
	}
	if len(cp) > len(token) {
		t.replaceCommandToken(cp)
	}
}

func (t *Tui) replaceCommandToken(s string) {
	end := t.cursor
	if end > len(t.buf) {
		end = len(t.buf)
	}
	i := 1
	for i < end && t.buf[i] != ' ' {
		i++
	}
	nr := make([]rune, 0, len(t.buf)+len(s))
	nr = append(nr, t.buf[:1]...)
	nr = append(nr, []rune(s)...)
	nr = append(nr, t.buf[i:]...)
	t.buf = nr
	t.cursor = 1 + len([]rune(s))
}

func commonPrefix(a, b string) string {
	ra, rb := []rune(a), []rune(b)
	n := len(ra)
	if len(rb) < n {
		n = len(rb)
	}
	i := 0
	for i < n && ra[i] == rb[i] {
		i++
	}
	return string(ra[:i])
}

// ---- rendering -------------------------------------------------------------

func (t *Tui) render() {
	snap := t.loop.Snapshot()

	var b strings.Builder
	b.WriteString("\x1b[H")

	lines := t.buildLines(snap)
	promptRow := t.height - 1
	cursorCol := 1
	for i, ln := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		// A line must never contain a raw newline or a terminal control
		// sequence: one stray '\n' shifts every following row and leaves stale
		// text behind (the "duplicate text" corruption).
		ln = truncate(sanitizeLine(ln), t.width)
		b.WriteString(ln)
		b.WriteString("\x1b[K")
		if i == promptRow-1 { // prompt line (0-based)
			off := 0
			if t.hscroll() > 0 {
				off = 1 // the "…" marker shown in promptLine
			}
			cursorCol = len(prefix) + off + t.cursor - t.hscroll() + 1
			if cursorCol < 1 {
				cursorCol = 1
			}
			if cursorCol > t.width {
				cursorCol = t.width
			}
		}
	}
	b.WriteString("\x1b[J")
	b.WriteString(fmt.Sprintf("\x1b[%d;%dH\x1b[?25h", promptRow, cursorCol))
	fmt.Fprint(t.stdout(), b.String())
}

// stdout is where frames go. NewTui sets it; the fallback keeps a zero-value
// Tui usable from tests.
func (t *Tui) stdout() io.Writer {
	if t.out != nil {
		return t.out
	}
	return os.Stdout
}

// hscroll returns the horizontal offset keeping the cursor visible.
func (t *Tui) hscroll() int {
	avail := t.width - len(prefix) - 1
	if avail < 1 {
		avail = 1
	}
	if t.cursor < avail {
		return 0
	}
	return t.cursor - avail + 1
}

func (t *Tui) buildLines(snap types.Snapshot) []string {
	lines := make([]string, t.height)
	chatH := t.height - 3
	if chatH < 1 {
		chatH = 1
	}

	var raw []string
	if t.help {
		raw = t.helpLines()
	} else {
		raw = t.chatLines(snap)
	}

	maxScroll := 0
	if len(raw) > chatH {
		maxScroll = len(raw) - chatH
	}
	if t.scroll > maxScroll {
		t.scroll = maxScroll
	}
	if t.scroll < 0 {
		t.scroll = 0
	}
	end := len(raw) - t.scroll
	start := end - chatH
	if start < 0 {
		start = 0
	}
	cnt := end - start
	for i := 0; i < cnt; i++ {
		lines[chatH-cnt+i] = raw[start+i]
	}

	lines[t.height-3] = truncate(t.statusLine(snap), t.width)
	lines[t.height-2] = truncate(t.promptLine(), t.width)
	lines[t.height-1] = truncate(t.metaLine(snap), t.width)
	return lines
}

func (t *Tui) chatLines(snap types.Snapshot) []string {
	var out []string
	li := 0
	for i, e := range snap.Transcript {
		// Flush command output that was produced before this entry.
		for li < len(t.log) && t.log[li].after <= i {
			out = append(out, t.logLines(t.log[li])...)
			li++
		}
		out = append(out, t.entryLines(e, snap)...)
	}
	for ; li < len(t.log); li++ {
		out = append(out, t.logLines(t.log[li])...)
	}
	return out
}

func (t *Tui) logLines(le logEntry) []string {
	prefix := "· "
	if le.isErr {
		prefix = "! "
	}
	return wrapTo(prefix+le.text, t.width)
}

func (t *Tui) entryLines(e types.Entry, snap types.Snapshot) []string {
	var out []string
	switch e.Role {
	case "user":
		out = append(out, wrapTo("You> "+e.Content, t.width)...)
	case "assistant":
		if snap.ShowThinking && e.Thinking != "" {
			out = append(out, wrapTo("[thinking] "+e.Thinking, t.width)...)
		}
		if e.Content != "" {
			out = append(out, wrapTo(e.Content, t.width)...)
		}
		for _, tc := range e.ToolCalls {
			out = append(out, wrapTo("[call] "+tc.Name+"("+prettyArgs(tc.Arguments)+")", t.width)...)
		}
	case "tool":
		tr := e.ToolResult
		if tr == nil {
			break
		}
		if snap.ShowToolRaw {
			out = append(out, wrapTo("[tool] "+tr.Name+" (raw)", t.width)...)
			out = append(out, wrapTo(tr.Raw, t.width)...)
		} else {
			out = append(out, wrapTo("[tool] "+tr.Name+" -> "+tr.Summary, t.width)...)
		}
		if tr.Error != "" {
			out = append(out, wrapTo("[tool-error] "+tr.Error, t.width)...)
		}
	}
	return out
}

func (t *Tui) statusLine(snap types.Snapshot) string {
	if t.inCommand() {
		return t.autocompleteLine()
	}
	switch snap.Status {
	case types.StatusThinking:
		return fmt.Sprintf("working: thinking… %s", formatDur(snap.Elapsed))
	case types.StatusTool:
		return fmt.Sprintf("working: running tool… %s", formatDur(snap.Elapsed))
	default:
		if t.notice != "" {
			return t.notice
		}
		if !snap.StartedAt.IsZero() && snap.Elapsed > 0 {
			return fmt.Sprintf("done in %s", formatDur(snap.Elapsed))
		}
		return "idle — type a prompt, or :help"
	}
}

func (t *Tui) autocompleteLine() string {
	token := t.commandToken()
	var matches []string
	for _, c := range types.Commands {
		if token == "" || strings.HasPrefix(c.Name, token) {
			matches = append(matches, c.Name)
		}
	}
	return ":" + strings.Join(matches, " ")
}

func (t *Tui) promptLine() string {
	start := t.hscroll()
	rs := t.buf
	avail := t.width - len(prefix) - 1
	if avail < 1 {
		avail = 1
	}
	end := start + avail
	if end > len(rs) {
		end = len(rs)
	}
	seg := make([]rune, end-start)
	for i, r := range rs[start:end] {
		seg[i] = promptRune(r)
	}
	s := prefix + string(seg)
	if start > 0 {
		s = prefix + "…" + string(seg)
	}
	return s
}

// promptRune maps one buffer rune to exactly one printable rune, so a buffer
// with embedded newlines/tabs (a document written via Ctrl-E) still occupies a
// single row and the cursor column stays aligned with t.cursor.
func promptRune(r rune) rune {
	switch {
	case r == '\n':
		return '⏎'
	case r == '\t' || r == '\r':
		return ' '
	case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
		return '?'
	}
	return r
}

func (t *Tui) metaLine(snap types.Snapshot) string {
	ctx := "ctx ?"
	if snap.ContextMax > 0 {
		pct := 0
		if snap.ContextMax > 0 {
			pct = snap.ContextUsed * 100 / snap.ContextMax
		}
		ctx = fmt.Sprintf("ctx %d/%d (%d%%)", snap.ContextUsed, snap.ContextMax, pct)
	} else if snap.ContextUsed > 0 {
		ctx = fmt.Sprintf("ctx %d/?", snap.ContextUsed)
	}
	return fmt.Sprintf("model %s | %s | thinking %s", snap.Model, ctx, snap.ThinkingLevel)
}

func (t *Tui) helpLines() []string {
	var out []string
	out = append(out, "commands (prefix with :):")
	for _, c := range types.Commands {
		s := "  :" + c.Name
		if c.Args != "" {
			s += " " + c.Args
		}
		if c.Desc != "" {
			s += " — " + c.Desc
		}
		out = append(out, wrapTo(s, t.width)...)
	}
	out = append(out, "ctrl-e  edit prompt in $EDITOR")
	out = append(out, "tab     autocomplete command")
	out = append(out, "up/down history · pgup/pgdn scroll · ctrl-c interrupt · ctrl-d quit")
	return out
}

func prettyArgs(args map[string]any) string {
	if len(args) == 0 {
		return ""
	}
	var sb strings.Builder
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sortStrings(keys)
	for i, k := range keys {
		if i > 0 {
			sb.WriteString(", ")
		}
		fmt.Fprintf(&sb, "%s=%v", k, args[k])
	}
	return sb.String()
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ---- helpers ---------------------------------------------------------------

func formatDur(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

func truncate(s string, w int) string {
	rs := []rune(s)
	if len(rs) > w {
		return string(rs[:w])
	}
	return s
}

// wrapTo hard-wraps text to the given width, breaking at spaces when possible.
func wrapTo(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		out = append(out, wrapOne(sanitizeLine(line), width)...)
	}
	return out
}

// sanitizeLine makes s safe to write as one terminal row: tabs become spaces,
// newlines/carriage returns become spaces, other control characters and ANSI
// escape sequences are dropped. Without this, model/tool/command output can
// move the terminal cursor and scramble the fixed-height frame.
func sanitizeLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == 0x1b:
			i = skipEscape(s, i)
		case r == '\t':
			b.WriteString("    ")
		case r == '\n' || r == '\r':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// drop other C0/C1 control characters
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// skipEscape returns the index just past the ANSI escape sequence whose ESC
// byte was already consumed (i points at the byte after ESC).
func skipEscape(s string, i int) int {
	if i >= len(s) {
		return i
	}
	switch s[i] {
	case '[': // CSI: parameter/intermediate bytes, then a final byte 0x40-0x7e
		i++
		for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
			i++
		}
		if i < len(s) {
			i++
		}
		return i
	case ']': // OSC: terminated by BEL or ST (ESC \)
		i++
		for i < len(s) {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b {
				if i+1 < len(s) {
					return i + 2
				}
				return len(s)
			}
			i++
		}
		return i
	default: // two-byte escape
		return i + 1
	}
}

// normalizePrompt cleans text returned by $EDITOR: CRLF/CR become LF, other
// control characters are dropped, and trailing newlines are trimmed.
func normalizePrompt(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// drop other control characters
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func wrapOne(s string, width int) []string {
	rs := []rune(s)
	if len(rs) == 0 {
		return []string{""}
	}
	var out []string
	for len(rs) > width {
		cut := width
		for i := width - 1; i >= 1; i-- {
			if rs[i] == ' ' {
				cut = i + 1
				break
			}
		}
		out = append(out, string(rs[:cut]))
		rs = rs[cut:]
		for len(rs) > 0 && rs[0] == ' ' {
			rs = rs[1:]
		}
	}
	if len(rs) > 0 {
		out = append(out, string(rs))
	}
	return out
}

// readKey reads a single key (rune or control/escape sequence) from stdin.
func readKey(stdin *os.File) (keyEvent, error) {
	var b [1]byte
	if _, err := stdin.Read(b[:]); err != nil {
		return keyEvent{}, err
	}
	switch b[0] {
	case 0x03:
		return keyEvent{k: keyCtrlC}, nil
	case 0x04:
		return keyEvent{k: keyCtrlD}, nil
	case 0x05:
		return keyEvent{k: keyCtrlE}, nil
	case 0x09:
		return keyEvent{k: keyTab}, nil
	case 0x0c:
		return keyEvent{k: keyCtrlL}, nil
	case 0x15:
		return keyEvent{k: keyCtrlU}, nil
	case 0x17:
		return keyEvent{k: keyCtrlW}, nil
	case 0x0d, 0x0a:
		return keyEvent{k: keyEnter}, nil
	case 0x7f, 0x08:
		return keyEvent{k: keyBackspace}, nil
	case 0x1b:
		return readEscape(stdin)
	default:
		r, _, err := decodeRune(stdin, b[0])
		if err != nil || r == utf8.RuneError {
			return keyEvent{k: keyOther}, nil
		}
		return keyEvent{k: keyRune, r: r}, nil
	}
}

func readEscape(stdin *os.File) (keyEvent, error) {
	_ = stdin.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
	defer stdin.SetReadDeadline(time.Time{})

	seq := make([]byte, 0, 4)
	tmp := make([]byte, 1)
	for len(seq) < 4 {
		n, _ := stdin.Read(tmp)
		if n == 0 {
			break
		}
		seq = append(seq, tmp[0])
	}
	if len(seq) == 0 || seq[0] != '[' {
		return keyEvent{k: keyOther}, nil
	}
	if len(seq) < 2 {
		return keyEvent{k: keyOther}, nil
	}
	switch seq[1] {
	case 'A':
		return keyEvent{k: keyUp}, nil
	case 'B':
		return keyEvent{k: keyDown}, nil
	case 'C':
		return keyEvent{k: keyRight}, nil
	case 'D':
		return keyEvent{k: keyLeft}, nil
	case '5':
		if len(seq) >= 3 && seq[2] == '~' {
			return keyEvent{k: keyPageUp}, nil
		}
	case '6':
		if len(seq) >= 3 && seq[2] == '~' {
			return keyEvent{k: keyPageDown}, nil
		}
	}
	return keyEvent{k: keyOther}, nil
}

func decodeRune(stdin *os.File, lead byte) (rune, int, error) {
	var n int
	switch {
	case lead < 0x80:
		return rune(lead), 1, nil
	case lead&0xE0 == 0xC0:
		n = 2
	case lead&0xF0 == 0xE0:
		n = 3
	case lead&0xF8 == 0xF0:
		n = 4
	default:
		return rune(lead), 1, nil
	}
	buf := make([]byte, n)
	buf[0] = lead
	for i := 1; i < n; i++ {
		if _, err := stdin.Read(buf[i : i+1]); err != nil {
			break
		}
	}
	r, _ := utf8.DecodeRune(buf)
	if r == utf8.RuneError {
		return rune(lead), 1, nil
	}
	return r, n, nil
}
