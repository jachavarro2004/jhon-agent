//go:build linux

package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// T276: the cost of a guarded call. A bounded writer's scope is read from its
// own transcript, which grows with the run (20 MB in a long one) and was read
// whole on each of its Bash, Edit and Write calls. A shell line that writes
// nothing has the same verdict under any scope, so its call reads none of
// the transcript; a call whose verdict depends on the scope reads it as
// before, and the verdicts stay as they were.

// rchar is the bytes this process has read through read(2) and its kin
// (/proc/self/io), files and pipes alike.
func rchar(t *testing.T) int64 {
	t.Helper()
	b, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Skipf("no /proc/self/io: %v", err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "rchar: "); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Skip("/proc/self/io has no rchar")
	return 0
}

// t276Transcript is a sub-agent transcript launched with the surfaces
// src/a.ts and src/parse/, followed by at least size bytes of turns.
func scopeTranscriptCostTranscript(t *testing.T, size int) (repo, main, id string) {
	t.Helper()
	dir := t.TempDir()
	repo = filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	main, id = filepath.Join(dir, "s1.jsonl"), "a1"
	if err := os.WriteFile(main, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	line := func(v any) []byte {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return append(b, '\n')
	}
	var b bytes.Buffer
	b.Write(line(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "Apply task 1.\n\n## Allowed edit surfaces\n- src/a.ts\n- src/parse/\n"}}))
	turn := line(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": strings.Repeat("y", 4000)}}}})
	for b.Len() < size {
		b.Write(turn)
	}
	sub := filepath.Join(dir, "s1", "subagents", "agent-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(sub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sub, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return repo, main, id
}

// Not parallel: rchar counts every read of the process.
func TestScopeGuardReadsTheTranscriptOnlyWhenTheScopeDecides(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	const size = 8 << 20
	repo, main, id := scopeTranscriptCostTranscript(t, size)
	call := func(tool string, input map[string]any) (code int, out, errs string, read int64) {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"tool_name": tool, "tool_input": input, "cwd": repo, "agent_type": "worker", "agent_id": id, "transcript_path": main})
		if err != nil {
			t.Fatal(err)
		}
		var o, e bytes.Buffer
		before := rchar(t)
		code = ScopeGuard([]string{"--agent", "worker"}, IO{bytes.NewReader(payload), &o, &e})
		return code, o.String(), e.String(), rchar(t) - before
	}
	// Lines that write nothing: allowed, silent, the transcript not read.
	for _, command := range []string{"ls src", "git status --short && grep -rn x src | head", "go test ./... 2>&1 | tail -20"} {
		code, out, errs, read := call("Bash", map[string]any{"command": command})
		if code != 0 || out != "" || errs != "" {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want 0 and nothing", command, code, out, errs)
		}
		if read >= size/2 {
			t.Errorf("%q: the call read %d bytes; a line that writes nothing reads none of the %d-byte transcript", command, read, size)
		}
	}
	// A tool no scope judges: allowed, silent, not read.
	if code, out, errs, read := call("Read", map[string]any{"file_path": filepath.Join(repo, "elsewhere.txt")}); code != 0 || out != "" || errs != "" || read >= size/2 {
		t.Errorf("Read: exit %d, stdout %q, stderr %q, read %d; want 0, nothing, no transcript", code, out, errs, read)
	}
	// Verdicts the scope decides: as before, the transcript read.
	cases := []struct {
		tool  string
		input map[string]any
		code  int
		says  string
	}{
		{"Bash", map[string]any{"command": "echo x > src/a.ts"}, 0, ""},
		{"Bash", map[string]any{"command": "echo x > other.txt"}, 2, "the command writes " + filepath.Join(repo, "other.txt") + ", outside the allowed edit surfaces (src/a.ts, src/parse/)"},
		{"Bash", map[string]any{"command": "python3 -c \"open(name, 'w')\""}, 0, "which the guard cannot hold to the allowed edit surfaces (src/a.ts, src/parse/)"},
		{"Edit", map[string]any{"file_path": filepath.Join(repo, "src", "parse", "p.ts")}, 0, ""},
		{"Write", map[string]any{"file_path": filepath.Join(repo, "README.md")}, 2, "Write " + filepath.Join(repo, "README.md") + " is outside the allowed edit surfaces (src/a.ts, src/parse/)"},
	}
	for _, c := range cases {
		code, out, errs, read := call(c.tool, c.input)
		if code != c.code || !strings.Contains(out+errs, c.says) || (c.says == "" && out+errs != "") {
			t.Errorf("%s %v: exit %d, stdout %q, stderr %q; want %d saying %q", c.tool, c.input, code, out, errs, c.code, c.says)
		}
		if read < size {
			t.Errorf("%s %v: read %d bytes; the scope that decides it is read from the whole %d-byte transcript", c.tool, c.input, read, size)
		}
	}
}
