package main

import (
	"testing"
	"errors"
)

func TestSimpleReplace(t *testing.T) {
	original := "hello my name is john"
	search := "john"
	replace := "jane"
	
	want := "hello my name is jane"

	err, edited := findAndReplaceOne(original, search, replace)
	if err != nil {
		t.Errorf("received error %e", err)
	}
	if edited != want {
		t.Errorf("\ngot %q\n, want %q", edited, want)
	}
}

func TestMultiByte(t *testing.T) {
	original := "áéíóú"
	search := "é"
	replace := "á"
	
	want := "ááíóú"

	err, edited := findAndReplaceOne(original, search, replace)
	if err != nil {
		t.Errorf("received error %e", err)
	}
	if edited != want {
		t.Errorf("\ngot %q\n, want %q", edited, want)
	}
}

func TestZeroOccs(t *testing.T) {
	original := "hello my name is john"
	search := "patrick"
	replace := "jane"

	err, _ := findAndReplaceOne(original, search, replace)
	if err == nil {
		t.Errorf("did not return error")
	}
	
	if !errors.Is(err, ErrLessThanOneOccurence) {
		t.Errorf("did not return correct error")
	}
}

func TestTwoOccs(t *testing.T) {
	original := "somewhere sometimes"
	search := "some"
	replace := "many"

	err, _ := findAndReplaceOne(original, search, replace)
	if err == nil {
		t.Errorf("did not return error")
	}
	
	if !errors.Is(err, ErrMoreThanOneOccurence) {
		t.Errorf("did not return correct error")
	}
}

/*func TestSliceLinesWholeFile(t *testing.T) {
	s := "line1\nline2\nline3\n"
	got, total := sliceLines(s, 0, 20)
	if got != s {
		t.Errorf("got %q, want %q", got, s)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
}

func TestSliceLinesOffsetAndCount(t *testing.T) {
	s := "a\nb\nc\nd\ne\n"
	got, total := sliceLines(s, 1, 2)
	if want := "b\nc\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if total != 5 {
		t.Errorf("total = %d, want 5", total)
	}
}

func TestSliceLinesSingleLineMiddle(t *testing.T) {
	s := "a\nb\nc\nd\n"
	got, _ := sliceLines(s, 2, 1)
	if want := "c\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSliceLinesNoTrailingNewline(t *testing.T) {
	s := "a\nb\nc"
	got, _ := sliceLines(s, 1, 2)
	if want := "b\nc"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSliceLinesClampsPastEnd(t *testing.T) {
	got, total := sliceLines("a\nb\nc\n", 10, 5)
	if got != "" {
		t.Errorf("got %q, want empty", got)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
}

func TestSliceLinesCountPastEnd(t *testing.T) {
	got, _ := sliceLines("a\nb\nc\n", 1, 99)
	if want := "b\nc\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFileSizeKB(t *testing.T) {
	cases := []struct {
		bytes int64
		want  string
	}{
		{0, "0 KB"},
		{100, "0 KB"},
		{512, "1 KB"}, // rounds half up
		{1024, "1 KB"},
		{1536, "2 KB"},
		{10 * 1024, "10 KB"},
		{2048 * 1024, "2048 KB"}, // always KB, never MB
	}
	for _, c := range cases {
		if got := fileSizeKB(c.bytes); got != c.want {
			t.Errorf("fileSizeKB(%d) = %q, want %q", c.bytes, got, c.want)
		}
	}
}

func TestSliceLinesDoesNotAddMarkers(t *testing.T) {
	got, _ := sliceLines("first\nsecond\nthird\n", 0, 2)
	if strings.Contains(got, "…") || strings.Contains(got, "more lines") {
		t.Errorf("raw output gained a truncation marker: %q", got)
	}
}*/
