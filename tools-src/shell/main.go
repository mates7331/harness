// Command shell is a harness tool. It runs a shell command and reports its
// combined stdout+stderr.
//
// Contract (same for all harness tools):
//
//	stdin:  {"id":"...","name":"shell","arguments":{"command":"ls -la 2>&1"}}
//	stdout: {"raw":"<full output>","summary":"<first 5 lines>","error":"..."}
//
// The summary keeps the first 5 lines and adds an explicit "(N more lines)"
// marker when the output is longer, so the model never mistakes a truncated
// preview for the whole output.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type toolCall struct {
	Arguments map[string]any `json:"arguments"`
}

type result struct {
	Raw     string `json:"raw"`
	Summary string `json:"summary"`
	Error   string `json:"error,omitempty"`
}

func main() {
	var call toolCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		emit(result{Error: "invalid stdin JSON: " + err.Error()})
		return
	}

	cmd, _ := call.Arguments["command"].(string)
	if cmd == "" {
		emit(result{Error: "no 'command' argument provided"})
		return
	}

	out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput()
	raw := string(out)
	res := result{Raw: raw, Summary: summarizeOutput(raw, 5)}
	if err != nil {
		res.Error = err.Error()
	}
	emit(res)
}

// summarizeOutput keeps the first n lines of s as a short summary and appends a
// "(N more lines, M total)" marker when the output is truncated.
func summarizeOutput(s string, n int) string {
	lines := splitLines(s)
	if len(lines) <= n {
		return strings.Join(lines, "\n")
	}
	head := strings.Join(lines[:n], "\n")
	return head + fmt.Sprintf("\n… (%d more lines, %d total)", len(lines)-n, len(lines))
}

// splitLines splits s into lines, dropping a single trailing empty element that
// comes from a final newline, so "a\nb\n" is two lines (matching `wc -l`).
func splitLines(s string) []string {
	lines := strings.Split(s, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

func emit(r result) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(r)
}
