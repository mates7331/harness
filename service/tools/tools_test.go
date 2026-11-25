package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"harness/types"
)

// A tool that prints plain text (no JSON): raw becomes stdout, summary derived.
func writePlainTool(t *testing.T) string {
	dir := t.TempDir()
	exe := filepath.Join(dir, "echoer")
	script := "#!/bin/sh\ncat\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "echoer.json"), []byte(`{"name":"echoer","description":"echo","parameters":{"type":"object","properties":{}}}`), 0o644)
	return dir
}

func TestExecutePlainTextFallback(t *testing.T) {
	dir := writePlainTool(t)
	tools := NewTools(dir, 5*time.Second)

	defs := tools.List()
	if len(defs) != 1 || defs[0].Name != "echoer" {
		t.Fatalf("List = %+v", defs)
	}

	res, err := tools.Execute(context.Background(), types.ToolCall{
		ID:   "c1",
		Name: "echoer",
		Arguments: map[string]any{
			"msg": "hello",
		},
	}, 5*time.Second)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.Summary == "" {
		t.Errorf("expected a derived summary, got empty")
	}
}

func TestExecuteJSONOutput(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "jsoner")
	script := `#!/bin/sh
printf '{"raw":"FULL","summary":"SHORT","error":""}'
`
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "jsoner.json"), []byte(`{"name":"jsoner","description":"d","parameters":{"type":"object","properties":{}}}`), 0o644)
	tools := NewTools(dir, 5*time.Second)

	res, err := tools.Execute(context.Background(), types.ToolCall{ID: "c2", Name: "jsoner", Arguments: map[string]any{}}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Raw != "FULL" || res.Summary != "SHORT" {
		t.Errorf("res = %+v", res)
	}
}

func TestTimeout(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "sleepy")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nsleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "sleepy.json"), []byte(`{"name":"sleepy","description":"d","parameters":{"type":"object","properties":{}}}`), 0o644)
	tools := NewTools(dir, 5*time.Second)

	start := time.Now()
	res, _ := tools.Execute(context.Background(), types.ToolCall{ID: "c3", Name: "sleepy", Arguments: map[string]any{}}, 300*time.Millisecond)
	if time.Since(start) > 2*time.Second {
		t.Errorf("timeout not enforced")
	}
	if res.Error == "" {
		t.Errorf("expected timeout error, got %+v", res)
	}
}
