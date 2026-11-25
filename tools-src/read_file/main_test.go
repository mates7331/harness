package main

import (
	"strconv"
	"testing"
)

func TestSummarizeOutputNoTruncation(t *testing.T) {
	got := summarizeOutput("line1\nline2\nline3\n", 20)
	if got != "line1\nline2\nline3" {
		t.Errorf("got %q", got)
	}
}

func TestSummarizeOutputTruncated(t *testing.T) {
	s := ""
	for i := 1; i <= 25; i++ {
		s += "line" + strconv.Itoa(i) + "\n"
	}
	got := summarizeOutput(s, 20)
	want := "line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\nline11\nline12\nline13\nline14\nline15\nline16\nline17\nline18\nline19\nline20\n… (5 more lines, 25 total)"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
