//go:build unix

package hook

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// within runs f, failing the test when it does not return in 5 s.
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return in 5s", what)
	}
}

// t301Plant makes p a FIFO, a folder, a file over limit, a link to a
// device, or a link to a file outside holding text.
func t301Plant(t *testing.T, p, kind string, limit int, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	var err error
	switch kind {
	case "fifo":
		err = syscall.Mkfifo(p, 0o600)
	case "dir":
		err = os.Mkdir(p, 0o755)
	case "big":
		err = os.WriteFile(p, []byte(text+strings.Repeat(" ", limit+1)), 0o644)
	case "device":
		err = os.Symlink("/dev/zero", p)
	case "outside":
		far := filepath.Join(t.TempDir(), "far")
		if err = os.WriteFile(far, []byte(text), 0o644); err == nil {
			err = os.Symlink(far, p)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

// A PR's body file (gh --body-file), each kind: never waited on; one that
// cannot be read names no pull request, so the PR still waits for its
// members' (membersRefusal); a link is followed, as gh follows it.
func TestPrTextNeverWaitsOnTheBodyFile(t *testing.T) {
	for _, kind := range []string{"fifo", "dir", "big", "device", "outside"} {
		cwd := t.TempDir()
		t301Plant(t, filepath.Join(cwd, "body.md"), kind, bodyLimit, "https://github.com/o/m/pull/7\n")
		var text string
		within(t, kind, func() { text = prText("gh pr create --body-file body.md", cwd) })
		named := strings.Contains(text, "/pull/7")
		if named != (kind == "outside") {
			t.Errorf("%s: the body %q; want the pull request named only through the link", kind, text)
		}
	}
}

// The context notice (Stop) never waits on its band file in the cache,
// which a sandboxed command may write, nor on the transcript, and never
// writes into a FIFO.
func TestContextNoticeNeverWaitsOnACacheOrTranscriptFIFO(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	transcript := filepath.Join(t.TempDir(), "t.jsonl")
	line := `{"type":"assistant","message":{"usage":{"input_tokens":150000,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":1}}}` + "\n"
	if err := os.WriteFile(transcript, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(cache, "jhon", "context-notice", "s1")
	t301Plant(t, state, "fifo", 0, "")
	payload := `{"session_id":"s1","transcript_path":"` + transcript + `"}`
	within(t, "the band file", func() { ContextNotice(nil, IO{strings.NewReader(payload), &bytes.Buffer{}, &bytes.Buffer{}}) })
	fifoTranscript := filepath.Join(t.TempDir(), "f.jsonl")
	t301Plant(t, fifoTranscript, "fifo", 0, "")
	var out bytes.Buffer
	within(t, "the transcript", func() {
		ContextNotice(nil, IO{strings.NewReader(`{"session_id":"s2","transcript_path":"` + fifoTranscript + `"}`), &out, &bytes.Buffer{}})
	})
	if out.Len() != 0 {
		t.Errorf("a FIFO transcript gave %q", out.String())
	}
}

// scope-guard's launch prompt never waits on a sub-agent transcript that is
// a FIFO: none is read, so the writer has no scope.
func TestLaunchPromptNeverWaitsOnATranscriptFIFO(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "m.jsonl")
	t301Plant(t, filepath.Join(dir, "m", "subagents", "agent-a1.jsonl"), "fifo", 0, "")
	var ok bool
	within(t, "launchPrompt", func() { _, ok = launchPrompt(Payload{"transcript_path": main, "agent_id": "a1"}) })
	if ok {
		t.Error("a FIFO transcript gave a launch prompt")
	}
}
