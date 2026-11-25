// Command read_file is a harness tool. It reads a file from disk and reports
// its contents.
//
// Contract (same for all harness tools):
//
//	stdin:  {"id":"...","name":"read_file","arguments":{"path":"/abs/path","max_lines":20}}
//	stdout: {"raw":"<full contents>","summary":"<first max_lines lines>","error":"..."}
//
// The summary keeps the first max_lines lines and adds an explicit "(N more
// lines)" marker when the file is longer, so the model never mistakes a
// truncated preview for the whole file.
package main

import (
	"encoding/json"
	"fmt"
	"os"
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

	path, _ := call.Arguments["path"].(string)
	if path == "" {
		emit(result{Error: "missing or empty 'path' argument"})
		return
	}

	maxLines := 20
	if v, ok := call.Arguments["max_lines"].(float64); ok && v >= 1 {
		maxLines = int(v)
	}

	b, err := os.ReadFile(path)
	if err != nil {
		emit(result{Error: "cannot read: " + err.Error()})
		return
	}

	raw := string(b)
	emit(result{Raw: raw, Summary: summarizeOutput(raw, maxLines)})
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
