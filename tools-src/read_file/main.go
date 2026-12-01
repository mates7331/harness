// Command read_file is a harness tool. It reads a range of lines from a file
// and reports those lines plus the file's size.
//
// Contract (same for all harness tools):
//
//	stdin:  {"id":"...","name":"read_file","arguments":{"path":"/abs/path","offset":0,"lines":20}}
//	stdout: {"raw":"<requested lines>","summary":"<size in KB> KB","error":"..."}
//
// The raw output is exactly the requested lines, with no elision markers;
// offset is zero-based and lines defaults to 20. The summary is the whole
// file's size rounded to the nearest kilobyte, so the model can gauge a file
// without pulling all of it into context.
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
)

// defaultLines is how many lines a call returns when it omits "lines".
const defaultLines = 20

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

	offset := intArg(call.Arguments["offset"], 0)
	if offset < 0 {
		offset = 0
	}
	lines := intArg(call.Arguments["lines"], defaultLines)
	if lines < 1 {
		lines = defaultLines
	}
	// max_lines was the old argument name; keep accepting it so prompts built
	// against the previous spec still work.
	if _, ok := call.Arguments["lines"]; !ok {
		if v, ok := call.Arguments["max_lines"]; ok {
			lines = intArg(v, defaultLines)
			if lines < 1 {
				lines = defaultLines
			}
		}
	}

	b, err := os.ReadFile(path)
	if err != nil {
		emit(result{Error: "cannot read: " + err.Error()})
		return
	}

	raw, total := sliceLines(string(b), offset, lines)
	res := result{Raw: raw, Summary: fileSizeKB(int64(len(b)))}
	if offset > total {
		res.Error = fmt.Sprintf("offset %d is past the end of the file (%d lines)", offset, total)
	}
	emit(res)
}

// sliceLines returns lines [offset, offset+count) joined by newlines and the
// total number of lines in s. Out-of-range values are clamped. A trailing
// newline is preserved when the final selected line was terminated in the
// original file, so the raw output is byte-for-byte the corresponding range
// and never gains an invented marker.
func sliceLines(s string, offset, count int) (string, int) {
	lines := splitLines(s)
	total := len(lines)
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + count
	if count < 0 || end > total {
		end = total
	}
	if offset >= end {
		return "", total
	}
	out := strings.Join(lines[offset:end], "\n")
	if end < total || strings.HasSuffix(s, "\n") {
		out += "\n"
	}
	return out, total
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

// fileSizeKB reports n bytes rounded to the nearest whole kilobyte.
func fileSizeKB(n int64) string {
	kb := int64(math.Round(float64(n) / 1024))
	return fmt.Sprintf("%d KB", kb)
}

// intArg reads an integer argument from the decoded JSON. encoding/json yields
// float64 for numbers, but int and json.Number are accepted too so the helper
// stays usable if the decoder changes.
func intArg(v any, def int) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return def
}

func emit(r result) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(r)
}
