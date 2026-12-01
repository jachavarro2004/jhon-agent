package hook

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
)

// watchedRun arms the watchdog for name as a run of it would, with
// exitProcess replaced: exited receives the code it would exit with.
func watchedRun(t *testing.T, name, deadlineMS string, errw *syncBuffer) (exited chan int) {
	t.Helper()
	t.Setenv(DeadlineEnv, deadlineMS)
	exited = make(chan int, 1)
	old := exitProcess
	exitProcess = func(code int) { exited <- code }
	current = nil
	judging.Store("")
	t.Cleanup(func() {
		Disarm()
		exitProcess, current = old, nil
		judging.Store("")
	})
	Watch(name, errw, nil)
	return exited
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A guard pre-tool runs that never answers: past the deadline the run is
// refused with exit 2, naming the guard, saying the call is refused, not to
// repeat it, and what the owner runs.
func TestWatchRefusesAGateThatNeverAnswersNamingTheGuard(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "pre-tool", "200", &errw)
	never, done := make(chan struct{}), make(chan struct{})
	saved := preToolGuards
	t.Cleanup(func() { preToolGuards = saved })
	preToolGuards = append([]preGuard(nil), saved...)
	for i := range preToolGuards {
		if preToolGuards[i].name == "safety-guard" {
			preToolGuards[i].handler = func([]string, IO) int { <-never; return 0 }
		}
	}
	go func() {
		defer close(done)
		PreTool([]string{"--agent", "*", "safety-guard"}, IO{strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"ls"},"cwd":"/"}`), &bytes.Buffer{}, &bytes.Buffer{}})
	}()
	select {
	case code := <-exited:
		if code != 2 {
			t.Errorf("exit %d; want 2", code)
		}
	case <-time.After(5 * time.Second):
		t.Error("no refusal 5s after a 200ms deadline")
	}
	// The process would have ended; here the guard is let go and the run
	// finishes before the test does.
	close(never)
	<-done
	want := "jhon: safety-guard (jhon hook pre-tool) did not answer in 200ms; the call is refused, as every call no guard judged is. " +
		"Do not run the same call again: it would wait the same way. " +
		"The owner runs `jhon doctor` (and `jhon deliver check <change>` for a PR) to find what is slow or blocked: " +
		"its project section names a FIFO, a socket or a device where git or Jhon reads a file of the repository.\n"
	if got := errw.String(); got != want {
		t.Errorf("stderr %q;\nwant %q", got, want)
	}
}

// A run that answers in time is never refused, and a hook that gates no
// call (format-edit, context-notice, announce-stop, return-shape,
// merge-gate) is not watched.
func TestWatchLeavesAnAnsweredRunAndTheHooksThatGateNothing(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "safety-guard", "100", &errw)
	Disarm()
	for _, name := range []string{"format-edit", "context-notice", "announce-stop", "return-shape", "merge-gate", "session-brief"} {
		if Gates(name) {
			t.Errorf("%s is watched; it gates no call", name)
		}
		current = nil
		Watch(name, &errw, nil)
		if current != nil {
			t.Errorf("%s armed a watchdog", name)
		}
	}
	select {
	case code := <-exited:
		t.Errorf("exited %d after the run answered", code)
	case <-time.After(400 * time.Millisecond):
	}
	if errw.String() != "" {
		t.Errorf("stderr %q; want nothing", errw.String())
	}
}

// DeadlineEnv only shortens the deadline: a longer value, zero, a negative
// or a non-number leaves GateDeadline.
func TestTheDeadlineIsOnlyShortened(t *testing.T) {
	for value, want := range map[string]time.Duration{"1500": 1500 * time.Millisecond, "": GateDeadline, "60000": GateDeadline, "9000": GateDeadline, "0": GateDeadline, "-5": GateDeadline, "1s": GateDeadline} {
		t.Setenv(DeadlineEnv, value)
		if got := gateDeadline(); got != want {
			t.Errorf("%s=%q: %v; want %v", DeadlineEnv, value, got, want)
		}
	}
	if GateDeadline >= 10*time.Second {
		t.Errorf("GateDeadline %v is not under pi's 10 s (shell/lib/guards.ts HOOK_TIMEOUT_MS)", GateDeadline)
	}
	// route-guard's members check, its longest legitimate wait, fits.
	if memberCheckTime+memberGrace+time.Second > GateDeadline {
		t.Errorf("the members check (%v + %v) leaves under a second of GateDeadline %v", memberCheckTime, memberGrace, GateDeadline)
	}
	if codeMapTime+time.Second > GateDeadline || decisionsTime+time.Second > GateDeadline {
		t.Errorf("the launch context (%v, %v) does not fit GateDeadline %v", decisionsTime, codeMapTime, GateDeadline)
	}
}

// agent-hooks gates on PreToolUse only: on any other event it disarms, so
// a slow SessionStart is never refused on time.
func TestAgentHooksDisarmsOffPreToolUse(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "agent-hooks", "150", &errw)
	t.Setenv("HOME", t.TempDir())
	AgentHooks([]string{"jhon-orchestrator"}, IO{strings.NewReader(`{"hook_event_name":"Stop","cwd":"/"}`), &bytes.Buffer{}, &bytes.Buffer{}})
	select {
	case code := <-exited:
		t.Errorf("exited %d on Stop", code)
	case <-time.After(500 * time.Millisecond):
	}
	if errw.String() != "" {
		t.Errorf("stderr %q", errw.String())
	}
}
