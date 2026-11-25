package main

import "testing"

func TestSummarizeOutputNoTruncation(t *testing.T) {
	got := summarizeOutput("a\nb\nc\n", 5)
	if got != "a\nb\nc" {
		t.Errorf("got %q, want %q", got, "a\nb\nc")
	}
}

func TestSummarizeOutputTruncated(t *testing.T) {
	// 17 files, exactly like `find . -name "*.go"`.
	s := "f1\nf2\nf3\nf4\nf5\nf6\nf7\nf8\nf9\nf10\nf11\nf12\nf13\nf14\nf15\nf16\nf17\n"
	got := summarizeOutput(s, 5)
	want := "f1\nf2\nf3\nf4\nf5\n… (12 more lines, 17 total)"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSplitLines(t *testing.T) {
	got := splitLines("a\nb\n")
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("trailing newline: got %q", got)
	}
	got = splitLines("a\nb")
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("no trailing newline: got %q", got)
	}
	got = splitLines("")
	if len(got) != 0 {
		t.Errorf("empty string: got %q", got)
	}
}
