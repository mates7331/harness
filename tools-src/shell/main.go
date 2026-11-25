// Command shell is a harness tool. It runs a shell command and reports its
// combined stdout+stderr plus the command's return code.
//
// Contract (same for all harness tools):
//
//	stdin:  {"id":"...","name":"shell","arguments":{"command":"ls -la 2>&1"}}
//	stdout: {"raw":"<stdout+stderr>","summary":"<return code>","error":"..."}
//
// The raw output is the full combined stdout+stderr, untouched. The summary is
// the process exit code (0 on success), so a successful command with no output
// still produces a meaningful summary.
//
// When the harness times out (or interrupts) a call it sends SIGTERM to the
// tool's process group. The tool catches that signal, kills the command's own
// process group, and still emits a result: the output produced so far as raw
// and "terminated" as the summary. The harness then reports the timeout.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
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

	command, _ := call.Arguments["command"].(string)
	if command == "" {
		emit(result{Error: "no 'command' argument provided"})
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	emit(runCommand(ctx, command))
}

// runCommand runs command and captures its combined output. If ctx is cancelled
// (timeout or interrupt), it kills the command's process group and returns the
// output captured so far instead of losing it.
func runCommand(ctx context.Context, command string) result {
	if err := ctx.Err(); err != nil {
		return result{Summary: "terminated", Error: "terminated before start"}
	}

	cmd := exec.Command("/bin/sh", "-c", command)
	// A separate process group lets a cancellation kill the shell and every
	// child it spawned; otherwise grandchildren can survive and keep the
	// output pipe open.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	if err := cmd.Start(); err != nil {
		return result{Summary: fmt.Sprintf("exit code %d", -1), Error: err.Error()}
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var runErr error
	terminated := false
	select {
	case runErr = <-done:
	case <-ctx.Done():
		terminated = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		runErr = <-done
	}

	res := result{Raw: out.String()}
	if terminated {
		res.Summary = "terminated"
		res.Error = "terminated by signal"
		return res
	}

	res.Summary = fmt.Sprintf("exit code %d", exitCode(runErr))
	// A non-zero exit is already conveyed by the summary; only a command that
	// could not be started at all (not an *exec.ExitError) is an execution
	// error.
	if runErr != nil && !isExitError(runErr) {
		res.Error = runErr.Error()
	}
	return res
}

// exitCode maps a command error to its process return code: 0 for success and
// -1 when the process never ran (or was killed by a signal, where Go reports
// -1).
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

func isExitError(err error) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee)
}

func emit(r result) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(r)
}
