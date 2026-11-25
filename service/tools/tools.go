// Package tools implements types.ToolsInterface. Tools live in a directory as
// two files each: an executable <name> and a <name>.json definition. The
// executable receives the tool call as JSON on stdin and prints JSON on stdout:
//
//	{"raw": "...", "summary": "...", "error": "..."}
//
// Plain text on stdout is accepted too: it becomes the raw output and a summary
// is derived from its first lines.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"harness/types"
)

// toolTermGrace is how long a tool gets to handle SIGTERM and flush a final
// result before its process group is force-killed.
const toolTermGrace = 500 * time.Millisecond

// Tools is the concrete implementation of types.ToolsInterface.
type Tools struct {
	dir            string
	defaultTimeout time.Duration
}

// NewTools scans dir for tool definitions. missing dirs are tolerated.
func NewTools(dir string, defaultTimeout time.Duration) *Tools {
	if defaultTimeout <= 0 {
		defaultTimeout = 10 * time.Second
	}
	return &Tools{dir: dir, defaultTimeout: defaultTimeout}
}

// List implements types.ToolsInterface. It reads every <name>.json and keeps
// only those with a matching executable next to them.
func (t *Tools) List() []types.ToolDef {
	entries, err := os.ReadDir(t.dir)
	if err != nil {
		return nil
	}
	var defs []types.ToolDef
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		base := strings.TrimSuffix(name, ".json")
		if base == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(t.dir, base)); err != nil {
			continue // no executable sibling
		}
		def, err := t.loadDef(filepath.Join(t.dir, name))
		if err != nil {
			continue
		}
		def.Name = base // the filename is authoritative
		defs = append(defs, def)
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	return defs
}

// loadDef reads a tool's <name>.json and returns the model-facing definition.
func (t *Tools) loadDef(path string) (types.ToolDef, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return types.ToolDef{}, err
	}
	var raw struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return types.ToolDef{}, fmt.Errorf("%s: %w", path, err)
	}
	return types.ToolDef{
		Name:        raw.Name,
		Description: raw.Description,
		Parameters:  raw.Parameters,
	}, nil
}

// Execute implements types.ToolsInterface.
func (t *Tools) Execute(ctx context.Context, call types.ToolCall, timeout time.Duration) (types.ToolResult, error) {
	res := types.ToolResult{ToolCallID: call.ID, Name: call.Name}
	start := time.Now()

	// Timeout precedence: per-call "timeout" argument > per-tool timeout_seconds
	// > caller-supplied default > global default.
	timeout = t.resolveTimeout(call, timeout)
	delete(call.Arguments, "timeout")

	exe := filepath.Join(t.dir, call.Name)
	if fi, err := os.Stat(exe); err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		res.Error = fmt.Sprintf("tool %q not found or not executable in %s", call.Name, t.dir)
		res.Raw = res.Error
		res.Summary = res.Error
		return res, nil
	}

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var inBuf bytes.Buffer
	enc := json.NewEncoder(&inBuf)
	enc.SetEscapeHTML(false) // keep <, >, & literal so tools see plain text
	if err := enc.Encode(call); err != nil {
		res.Error = err.Error()
		res.Raw = res.Error
		res.Summary = res.Error
		return res, err
	}
	in := inBuf.Bytes()

	cmd := exec.Command(exe)
	// Put the tool in its own process group so a timeout can kill the whole
	// tree (a shell tool's `sleep`/subprocesses inherit the pipe, which would
	// otherwise keep cmd.Wait blocking until they finish on their own).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdin = bytes.NewReader(in)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		res.Error = err.Error()
		res.Raw = res.Error
		res.Summary = res.Error
		return res, err
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var runErr error
	timedOut := false
	select {
	case runErr = <-done:
	case <-cctx.Done():
		timedOut = true
		// Ask the tool to stop gracefully so it can flush a final result (the
		// shell tool reports partial output this way), then force-kill the
		// whole group if it does not comply in time.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case runErr = <-done:
		case <-time.After(toolTermGrace):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			runErr = <-done
		}
	}
	res.Duration = time.Since(start)

	applyOutput(&res, stdout.String())

	if res.Error == "" && stderr.Len() > 0 {
		res.Error = strings.TrimSpace(stderr.String())
	}
	if timedOut {
		if errors.Is(cctx.Err(), context.DeadlineExceeded) {
			res.Error = fmt.Sprintf("timeout after %s", timeout)
		} else if res.Error == "" {
			res.Error = "interrupted"
		}
	} else if runErr != nil {
		if res.Error == "" {
			res.Error = runErr.Error()
		}
	}
	return res, nil
}

// resolveTimeout applies the timeout precedence documented on Execute.
func (t *Tools) resolveTimeout(call types.ToolCall, fallback time.Duration) time.Duration {
	if v, ok := call.Arguments["timeout"]; ok {
		if secs, ok := toFloatSeconds(v); ok && secs > 0 {
			return time.Duration(secs * float64(time.Second))
		}
	}
	if tt := t.toolTimeout(call.Name); tt > 0 {
		return tt
	}
	if fallback > 0 {
		return fallback
	}
	return t.defaultTimeout
}

// toolTimeout reads a tool's optional top-level "timeout_seconds" from its .json.
func (t *Tools) toolTimeout(name string) time.Duration {
	b, err := os.ReadFile(filepath.Join(t.dir, name+".json"))
	if err != nil {
		return 0
	}
	var raw struct {
		TimeoutSeconds int `json:"timeout_seconds"`
	}
	if err := json.Unmarshal(b, &raw); err != nil || raw.TimeoutSeconds <= 0 {
		return 0
	}
	return time.Duration(raw.TimeoutSeconds) * time.Second
}

// applyOutput parses stdout as the tool's JSON contract, falling back to plain
// text when it is not valid JSON.
func applyOutput(res *types.ToolResult, stdout string) {
	stdout = strings.TrimSpace(stdout)
	if stdout == "" {
		res.Raw = ""
		res.Summary = ""
		return
	}
	var parsed struct {
		Raw     string `json:"raw"`
		Summary string `json:"summary"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err == nil {
		res.Raw = parsed.Raw
		if res.Raw == "" {
			res.Raw = stdout
		}
		res.Summary = parsed.Summary
		if res.Summary == "" {
			res.Summary = summarize(res.Raw)
		}
		res.Error = parsed.Error
		return
	}
	// Plain text: everything is raw, summary is the first few lines.
	res.Raw = stdout
	res.Summary = summarize(stdout)
}

// summarize reduces a blob to a short, single-line summary.
func summarize(s string) string {
	lines := strings.Split(s, "\n")
	nonEmpty := make([]string, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			nonEmpty = append(nonEmpty, ln)
		}
	}
	kept := make([]string, 0, 3)
	for _, ln := range nonEmpty {
		if len(kept) >= 3 {
			break
		}
		kept = append(kept, truncate(ln, 200))
	}
	out := strings.Join(kept, " | ")
	if len(nonEmpty) > 3 {
		out += fmt.Sprintf(" | … (%d more lines)", len(nonEmpty)-3)
	}
	return out
}

func truncate(s string, n int) string {
	rs := []rune(s)
	if len(rs) > n {
		return string(rs[:n]) + "…"
	}
	return s
}

func toFloatSeconds(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}
