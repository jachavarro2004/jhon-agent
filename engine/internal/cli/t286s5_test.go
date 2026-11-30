package cli

// T286 S5 part C (odd/tasks/phase2-guards.md L120's follow-up): what jhon
// reads outside the sandbox of a file the project controls, which a
// sandboxed command can replace with a FIFO, a device or a huge file, is
// read without blocking and within a limit.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// within fails t when f has not returned by the bound: a bound for a hung
// read, not a timing (the reads here return at once).
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatalf("%s: still blocked after 60 s", what)
	}
}

// claudeBashRulesIn: a FIFO, a device and a file over the limit (a Bash
// deny rule followed by 64 MiB of spaces, which a whole read counts) are
// unread and named; a small file is read as before.
func TestT286S5ClaudeBashRulesAreReadBounded(t *testing.T) {
	dir := t.TempDir()
	fifo, huge, small := filepath.Join(dir, "fifo.json"), filepath.Join(dir, "huge.json"), filepath.Join(dir, "small.json")
	must(t, syscall.Mkfifo(fifo, 0o644))
	must(t, os.WriteFile(huge, []byte(`{"permissions": {"deny": ["Bash(rm:*)"]}}`+strings.Repeat(" ", 64<<20)), 0o644))
	must(t, os.WriteFile(small, []byte(`{"permissions": {"deny": ["Bash(rm:*)", "Read"], "ask": ["Bash"]}}`), 0o644))
	var r *claudeBashRules
	within(t, "claudeBashRulesIn", func() {
		r = claudeBashRulesIn([]string{fifo, "/dev/zero", huge, small, filepath.Join(dir, "absent.json")})
	})
	if r.Deny != 1 || r.Ask != 1 || !slices.Equal(r.Unreadable, []string{fifo, "/dev/zero", huge}) {
		t.Errorf("rules %+v; want 1 deny and 1 ask of the small file, the FIFO, the device and the huge file unread", r)
	}
}

// children (the start hook's signer, outside the sandbox): a folder a
// sandboxed command swapped for a FIFO after its stat is no folder, and the
// open does not wait for a writer.
func TestT286S5HookChildrenNeverBlockOnAFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "hooks")
	must(t, syscall.Mkfifo(fifo, 0o644))
	var err error
	within(t, "children", func() { _, err = children(fifo) })
	if err == nil {
		t.Error("children of a FIFO: no error; want it refused as no folder")
	}
}
