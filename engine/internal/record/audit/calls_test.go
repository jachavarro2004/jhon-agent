package audit

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// T345: the calls `jhon sync` compares the guards over are the owner's
// recent tool calls, read from his sessions as the guards were given them.

// callsHome is a home holding one pi session (a main call, a repeated one,
// a sub-agent's call) and one older pi session outside the window.
func callsHome(t *testing.T) (home, main string) {
	t.Helper()
	home = t.TempDir()
	sessions := filepath.Join(home, ".pi", "jhon", "sessions")
	must(t, os.MkdirAll(sessions, 0o755))
	main = piSessionWith(t, pmain(pbash("git status", "ok")), pmain(pbash("git status", "ok")),
		psub("worker", "Apply task 1.", "done", pbash("go test ./...", "ok")), pmain(pbash("ls", "ok")))
	must(t, os.Rename(filepath.Dir(main), filepath.Join(sessions, "--p--")))
	main = filepath.Join(sessions, "--p--", filepath.Base(main))
	old := piSessionWith(t, pmain(pbash("echo old", "ok")))
	must(t, os.Rename(filepath.Dir(old), filepath.Join(sessions, "--old--")))
	ago := time.Now().Add(-10 * 24 * time.Hour)
	must(t, os.Chtimes(filepath.Join(sessions, "--old--", filepath.Base(old)), ago, ago))
	return home, main
}

func TestRecentCallsAreTheWindowsDistinctCallsWithTheirCaller(t *testing.T) {
	home, main := callsHome(t)
	all := func(Call) bool { return true }
	got := RecentCalls(context.Background(), home, time.Now().Add(-7*24*time.Hour), 300, all)
	bash := func(command string) string { return `{"command":"` + command + `","timeout":120}` }
	s := Call{Runtime: "pi", Tool: "Bash", Cwd: testRoot, Transcript: main, Session: piSessionID}
	sub := s
	sub.Agent, sub.AgentType, sub.Launch, sub.Input = "toolu_p02", "jhon-builder", "Apply task 1.", bash("go test ./...")
	ls, status, agent := s, s, s
	ls.Input, status.Input = bash("ls"), bash("git status")
	agent.Tool, agent.Input = "Agent", `{"subagent_type":"worker","prompt":"Apply task 1."}`
	want := []Call{sub, ls, agent, status}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RecentCalls =\n%+v\nwant\n%+v", got, want)
	}
	// At most max, and keep decides which count.
	if got := RecentCalls(context.Background(), home, time.Now().Add(-7*24*time.Hour), 2, func(c Call) bool { return c.Tool == "Bash" }); !reflect.DeepEqual(got, []Call{sub, ls}) {
		t.Errorf("max 2 of Bash = %+v", got)
	}
	// A window of 14 days takes the older session too.
	if got := RecentCalls(context.Background(), home, time.Now().Add(-14*24*time.Hour), 300, all); len(got) != 5 {
		t.Errorf("14 days: %d calls, want 5", len(got))
	}
	// An ended context reads nothing.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := RecentCalls(ctx, home, time.Now().Add(-7*24*time.Hour), 300, all); len(got) != 0 {
		t.Errorf("an ended context: %+v", got)
	}
}

func TestRecentCallsSkipASessionThatCannotBeRead(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "-p")
	must(t, os.MkdirAll(dir, 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte("{not json\n"), 0o644))
	// A sub-agents folder that is a file makes the reader panic.
	must(t, os.MkdirAll(filepath.Join(dir, "s"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "s", "subagents"), nil, 0o644))
	if got := RecentCalls(context.Background(), home, time.Time{}, 300, func(Call) bool { return true }); len(got) != 0 {
		t.Errorf("an unreadable session gave %+v", got)
	}
}

// F1 (L429): a session whose transcript, sub-agent transcript or meta file
// is no regular file (a FIFO, a link to an endless device) or is over
// 64 MiB is skipped whole, at once.
func TestRecentCallsSkipASessionWithAFileThatIsNotPlain(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, main string){
		"a FIFO sub-agent transcript": func(t *testing.T, main string) {
			child := childFile(t, main, ".jsonl")
			must(t, os.Remove(child))
			must(t, syscall.Mkfifo(child, 0o644))
		},
		"a sub-agent transcript linked to /dev/zero": func(t *testing.T, main string) {
			child := childFile(t, main, ".jsonl")
			must(t, os.Remove(child))
			must(t, os.Symlink("/dev/zero", child))
		},
		"a FIFO meta file": func(t *testing.T, main string) {
			meta := childFile(t, main, ".meta.json")
			must(t, os.Remove(meta))
			must(t, syscall.Mkfifo(meta, 0o644))
		},
		"a transcript over 64 MiB": func(t *testing.T, main string) {
			must(t, os.Truncate(main, 64<<20+1))
		},
		"a transcript that is a link": func(t *testing.T, main string) {
			real := main + ".real"
			must(t, os.Rename(main, real))
			must(t, os.Symlink(real, main))
		},
	} {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("no FIFO")
			}
			home, main := callsHome(t)
			spoil(t, main)
			start := time.Now()
			got := RecentCalls(context.Background(), home, time.Now().Add(-7*24*time.Hour), 300, func(Call) bool { return true })
			if len(got) != 0 || time.Since(start) > 5*time.Second {
				t.Errorf("%d calls after %v: %+v", len(got), time.Since(start), got)
			}
		})
	}
}

// childFile is the sub-agent file of main's session ending in suffix.
func childFile(t *testing.T, main, suffix string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(main, ".jsonl"), "subagents", "*"+suffix))
	for _, f := range files {
		if suffix == ".jsonl" || strings.HasSuffix(f, suffix) {
			return f
		}
	}
	t.Fatalf("no %s under %s", suffix, main)
	return ""
}

// A read the checks cannot bound still ends at the deadline.
func TestRecentCallsEndAtTheDeadline(t *testing.T) {
	home, _ := callsHome(t)
	defer func(f func(string) []Call) { readSession = f }(readSession)
	block := make(chan struct{})
	defer close(block)
	readSession = func(string) []Call { <-block; return nil }
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	RecentCalls(ctx, home, time.Now().Add(-7*24*time.Hour), 300, func(Call) bool { return true })
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("RecentCalls returned after %v; the deadline was 200ms", d)
	}
}
