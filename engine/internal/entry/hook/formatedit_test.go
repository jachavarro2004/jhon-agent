package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func formatEdit(t *testing.T, payload map[string]any) (int, string) {
	t.Helper()
	// The formatter runs on the host with the sandbox off; with it on it runs
	// through `jhon sandbox run` (T293 U2), which test/sandbox covers.
	sandboxOff(t)
	in, _ := json.Marshal(payload)
	var out, errs bytes.Buffer
	code := FormatEdit([]string{"--agent", "worker"}, IO{bytes.NewReader(in), &out, &errs})
	return code, out.String()
}

func TestFormatEditRewritesTheEditedFileWithItsProjectsFormatter(t *testing.T) {
	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skip("gofmt is not installed")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/x\n"), 0o644)
	file := filepath.Join(dir, "a.go")
	os.WriteFile(file, []byte("package x\nfunc  A( ) int { return 1 }\n"), 0o644)

	code, out := formatEdit(t, map[string]any{"cwd": dir, "tool_name": "Write", "tool_input": map[string]any{"file_path": "a.go"}})
	b, _ := os.ReadFile(file)
	if code != 0 || string(b) != "package x\n\nfunc A() int { return 1 }\n" {
		t.Fatalf("exit %d, file:\n%s", code, b)
	}
	if !strings.Contains(out, `"additionalContext":"jhon: gofmt reformatted a.go; read it again before the next edit"`) || !strings.Contains(out, `"hookEventName":"PostToolUse"`) {
		t.Errorf("the agent is told its copy is stale: %s", out)
	}
	// Already formatted: nothing to say.
	if code, out := formatEdit(t, map[string]any{"cwd": dir, "tool_input": map[string]any{"file_path": file}}); code != 0 || out != "" {
		t.Errorf("unchanged: exit %d, %q", code, out)
	}
}

func TestFormatEditNeverFailsTheEdit(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/x\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "bad.go"), []byte("package x\nfunc {\n"), 0o644)
	for name, payload := range map[string]map[string]any{
		"a syntax error the formatter refuses": {"cwd": dir, "tool_input": map[string]any{"file_path": "bad.go"}},
		"a file no project formats":            {"cwd": dir, "tool_input": map[string]any{"file_path": "notes.txt"}},
		"no file":                              {"cwd": dir, "tool_input": map[string]any{}},
	} {
		if code, out := formatEdit(t, payload); code != 0 || out != "" {
			t.Errorf("%s: exit %d, %q", name, code, out)
		}
	}
	var out bytes.Buffer
	if code := FormatEdit(nil, IO{strings.NewReader("not json"), &out, &out}); code != 0 {
		t.Errorf("a payload that is not JSON: exit %d", code)
	}
}

// sandboxOff points the run's settings at a file of its own with
// sandbox.mode off, which the default turns on where bubblewrap runs.
func sandboxOff(t *testing.T) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "settings.toml")
	if err := os.WriteFile(file, []byte("[sandbox]\nmode = \"off\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JHON_SETTINGS", file)
}

// T293 A1 (L124): a formatter that floods its output cannot hold the hook's
// memory: the hook keeps the last few KiB of what it prints, and returns.
func TestFormatEditKeepsOnlyTheTailOfAFormattersOutput(t *testing.T) {
	sandboxOff(t)
	dir, bin := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/x\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package x\n"), 0o644)
	ran := filepath.Join(bin, "ran")
	os.WriteFile(filepath.Join(bin, "gofmt"), []byte("#!/bin/sh\necho ran > '"+ran+"'\nhead -c 200000000 /dev/zero >&2\nhead -c 200000000 /dev/zero\nexit 1\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	code, out := formatEdit(t, map[string]any{"cwd": dir, "tool_input": map[string]any{"file_path": "a.go"}})
	runtime.ReadMemStats(&after)
	if code != 0 || out != "" {
		t.Errorf("exit %d, %q; want the edit passed silently", code, out)
	}
	if _, err := os.Stat(ran); err != nil {
		t.Fatal("the flooding formatter did not run")
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 32<<20 {
		t.Errorf("the hook allocated %d MiB reading a flooding formatter", grown>>20)
	}
}
