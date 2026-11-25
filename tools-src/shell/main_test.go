package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestRunCommandSuccess(t *testing.T) {
	res := runCommand(context.Background(), "printf hello")
	if res.Raw != "hello" {
		t.Errorf("raw = %q, want %q", res.Raw, "hello")
	}
	if res.Summary != "exit code 0" {
		t.Errorf("summary = %q, want %q", res.Summary, "exit code 0")
	}
	if res.Error != "" {
		t.Errorf("error = %q, want empty", res.Error)
	}
}

func TestRunCommandNonZero(t *testing.T) {
	res := runCommand(context.Background(), "echo oops; exit 4")
	if res.Raw != "oops\n" {
		t.Errorf("raw = %q, want %q", res.Raw, "oops\n")
	}
	if res.Summary != "exit code 4" {
		t.Errorf("summary = %q, want %q", res.Summary, "exit code 4")
	}
	if res.Error != "" {
		t.Errorf("error = %q, want empty (exit code carries the failure)", res.Error)
	}
}

func TestRunCommandCancellationPreservesPartialOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	res := runCommand(ctx, "echo partial; sleep 5; echo never")

	if !strings.Contains(res.Raw, "partial") {
		t.Errorf("raw = %q, want the output produced before cancellation", res.Raw)
	}
	if strings.Contains(res.Raw, "never") {
		t.Errorf("raw = %q, command should not have run to completion", res.Raw)
	}
	if res.Summary != "terminated" {
		t.Errorf("summary = %q, want %q", res.Summary, "terminated")
	}
	if res.Error == "" {
		t.Error("expected an error explaining the termination")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("cancellation took %s, want well under 3s", elapsed)
	}
}

func TestExitCodeSuccess(t *testing.T) {
	if got := exitCode(nil); got != 0 {
		t.Errorf("exitCode(nil) = %d, want 0", got)
	}
}

func TestExitCodeFromShell(t *testing.T) {
	err := exec.Command("/bin/sh", "-c", "exit 7").Run()
	if got := exitCode(err); got != 7 {
		t.Errorf("exitCode(exit 7) = %d, want 7", got)
	}
}

func TestExitCodeNonExitError(t *testing.T) {
	if got := exitCode(exec.ErrNotFound); got != -1 {
		t.Errorf("exitCode(ErrNotFound) = %d, want -1", got)
	}
}

func TestIsExitError(t *testing.T) {
	if isExitError(nil) {
		t.Error("isExitError(nil) = true")
	}
	err := exec.Command("/bin/sh", "-c", "exit 1").Run()
	if !isExitError(err) {
		t.Errorf("isExitError(%v) = false, want true", err)
	}
}
