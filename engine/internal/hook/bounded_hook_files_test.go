//go:build unix

package hook

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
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
func boundedHookFilesPlant(t *testing.T, p, kind string, limit int, text string) {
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
		boundedHookFilesPlant(t, filepath.Join(cwd, "body.md"), kind, bodyLimit, "https://github.com/o/m/pull/7\n")
		var text string
		within(t, kind, func() { text = prText("gh pr create --body-file body.md", cwd) })
		named := strings.Contains(text, "/pull/7")
		if named != (kind == "outside") {
			t.Errorf("%s: the body %q; want the pull request named only through the link", kind, text)
		}
	}
}

// The context notice (Stop) never waits on its band file, nor on the
// transcript, and never writes into a FIFO.
func TestContextNoticeNeverWaitsOnABandOrTranscriptFIFO(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	transcript := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(transcript, []byte(noticeTurn(300_000)), 0o644); err != nil {
		t.Fatal(err)
	}
	boundedHookFilesPlant(t, stateFile("context-notice", "s1"), "fifo", 0, "")
	payload := `{"session_id":"s1","transcript_path":"` + transcript + `"}`
	within(t, "the band file", func() { ContextNotice(nil, IO{strings.NewReader(payload), &bytes.Buffer{}, &bytes.Buffer{}}) })
	fifoTranscript := filepath.Join(t.TempDir(), "f.jsonl")
	boundedHookFilesPlant(t, fifoTranscript, "fifo", 0, "")
	var out bytes.Buffer
	within(t, "the transcript", func() {
		ContextNotice(nil, IO{strings.NewReader(`{"session_id":"s2","transcript_path":"` + fifoTranscript + `"}`), &out, &bytes.Buffer{}})
	})
	if out.Len() != 0 {
		t.Errorf("a FIFO transcript gave %q", out.String())
	}
}

// noticeTurn is a transcript line of an assistant turn at tokens.
func noticeTurn(tokens int) string {
	return `{"type":"assistant","message":{"role":"assistant","usage":{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_read_input_tokens":` + strconv.Itoa(tokens-1010) + `,"output_tokens":50}}}` + "\n"
}

// L149 A1: a sandboxed command links the band file the Stop hook kept in
// the cache, or the full-context mark, to a file of the owner's. The hook
// keeps both in Jhon's state folder now, and writes neither through a link
// planted there (state is read-only to a sandboxed command; the check is
// the second wall): the owner's file keeps its content, and no file is
// created where a dangling link points.
func TestTheHooksNeverWriteThroughALinkAtTheirMarks(t *testing.T) {
	home, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("XDG_STATE_HOME", state)
	owner := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(owner, []byte("# owner\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(transcript, []byte(noticeTurn(300_000)), 0o644); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(home, "created-through-a-link")
	for _, link := range []struct{ at, to string }{
		{filepath.Join(cache, "jhon", "context-notice", "s1"), owner},
		{filepath.Join(cache, "jhon", "full-context", "s1"), gone},
		{stateFile("context-notice", "s2"), owner},
		{stateFile("full-context", "s2"), gone},
	} {
		if err := os.MkdirAll(filepath.Dir(link.at), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link.to, link.at); err != nil {
			t.Fatal(err)
		}
	}
	for _, sess := range []string{"s1", "s2"} {
		var out bytes.Buffer
		ContextNotice(nil, IO{strings.NewReader(`{"session_id":"` + sess + `","transcript_path":"` + transcript + `"}`), &out, &bytes.Buffer{}})
		if !strings.Contains(out.String(), "300K tokens") {
			t.Errorf("%s: no notice: %q", sess, out.String())
		}
		markFull(sess)
	}
	if b, _ := os.ReadFile(owner); string(b) != "# owner\n" {
		t.Errorf("the owner's file became %q", b)
	}
	if _, err := os.Lstat(gone); err == nil {
		t.Errorf("a file was created where a dangling link pointed: %s", gone)
	}
	// Each session's band is kept in the state folder, so the notice is not repeated.
	var again bytes.Buffer
	ContextNotice(nil, IO{strings.NewReader(`{"session_id":"s1","transcript_path":"` + transcript + `"}`), &again, &bytes.Buffer{}})
	if again.Len() != 0 {
		t.Errorf("the same band was told again: %q", again.String())
	}
}

// scope-guard's launch prompt never waits on a sub-agent transcript that is
// a FIFO: none is read, so the writer has no scope.
func TestLaunchPromptNeverWaitsOnATranscriptFIFO(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "m.jsonl")
	boundedHookFilesPlant(t, filepath.Join(dir, "m", "subagents", "agent-a1.jsonl"), "fifo", 0, "")
	var ok bool
	within(t, "launchPrompt", func() { _, ok = launchPrompt(Payload{"transcript_path": main, "agent_id": "a1"}) })
	if ok {
		t.Error("a FIFO transcript gave a launch prompt")
	}
}
