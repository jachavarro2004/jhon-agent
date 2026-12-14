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
	judgeWorktree("")
	t.Cleanup(func() {
		Disarm()
		exitProcess, current = old, nil
		judging.Store("")
		judgeWorktree("")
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
// refused with exit 2, naming the guard, saying the call is refused, that
// it may be run once more, and what the owner runs if it is refused again
// (T343).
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
		"Run the same call once more: a first read of a large repository can be slow, and the second is usually not. " +
		"If it is refused the same way again, do not run it a third time: the owner runs `jhon doctor` (and `jhon deliver check <change>` for a PR), " +
		"which name what is slow or blocked (a FIFO, a socket or a device where git or Jhon reads a file of the repository).\n"
	if got := errw.String(); got != want {
		t.Errorf("stderr %q;\nwant %q", got, want)
	}
}

// P45 S5: the deadline comes while route-guard reads a linked worktree to
// name a builder launch's change (builderSlice). The refusal names that
// worktree; the walk reads only worktrees on a branch (about a second, L6),
// so an expiry in it is a cold or stalled read as any other, and the rest
// is RefusedTail's: run it once more, then the owner runs `jhon doctor`.
func TestWatchRefusesAWorktreeWalkNamingTheWorktree(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "pre-tool", "200", &errw)
	never, done := make(chan struct{}), make(chan struct{})
	saved := preToolGuards
	t.Cleanup(func() { preToolGuards = saved })
	preToolGuards = append([]preGuard(nil), saved...)
	for i := range preToolGuards {
		if preToolGuards[i].name == "route-guard" {
			preToolGuards[i].handler = func([]string, IO) int { judgeWorktree("/p-worktrees/c1"); <-never; return 0 }
		}
	}
	go func() {
		defer close(done)
		PreTool([]string{"--agent", "*", "route-guard"}, IO{strings.NewReader(`{"tool_name":"Agent","tool_input":{"subagent_type":"jhon-builder","prompt":"x"},"cwd":"/p"}`), &bytes.Buffer{}, &bytes.Buffer{}})
	}()
	select {
	case code := <-exited:
		if code != 2 {
			t.Errorf("exit %d; want 2", code)
		}
	case <-time.After(5 * time.Second):
		t.Error("no refusal 5s after a 200ms deadline")
	}
	close(never)
	<-done
	want := "jhon: route-guard (jhon hook pre-tool) did not answer in 200ms; the call is refused, as every call no guard judged is. " +
		"It was reading the worktree /p-worktrees/c1 to name the change a builder is launched for. " +
		"Run the same call once more: a first read of a large repository can be slow, and the second is usually not. " +
		"If it is refused the same way again, do not run it a third time: the owner runs `jhon doctor` (and `jhon deliver check <change>` for a PR), " +
		"which name what is slow or blocked (a FIFO, a socket or a device where git or Jhon reads a file of the repository).\n"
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
		t.Errorf("GateDeadline %v is not under pi's 10 s (shell/lib/guards/guards.ts HOOK_TIMEOUT_MS)", GateDeadline)
	}
	// T275: a refused run ends at the latest GateDeadline + recordGrace (an
	// expiry while the run's record is given, after which the watchdog adds
	// no record) or GateDeadline + expiryRecordTime (the watchdog's own
	// record), plus the process's start, its payload read and the kill of
	// what it started: startMargin, 250 ms, over three times the 70 ms that
	// separated a measured 9.62 s refusal from its 9.55 s of waits. That
	// worst case leaves at least half a second of pi's 10 s for pi's own
	// spawn and scheduling.
	const startMargin = 250 * time.Millisecond
	if worst := GateDeadline + max(recordGrace, expiryRecordTime) + startMargin; worst > 10*time.Second-500*time.Millisecond {
		t.Errorf("a refused run may end %v after it starts (GateDeadline %v, recordGrace %v, expiryRecordTime %v, start %v): under half a second short of pi's 10 s",
			worst, GateDeadline, recordGrace, expiryRecordTime, startMargin)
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

// T307: a hook's answer and the watchdog's refusal never both reach the
// runtime. The answer is held until the watch is disarmed; an expiry that
// comes first leaves stdout empty and the exit 2, and one that comes after
// the disarm prints nothing. Held points: the handler has written its
// answer and waits; the expiry is fired by hand.
func TestAnAnswerAndTheRefusalNeverBothReachTheRuntime(t *testing.T) {
	const answer = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"note"}}`
	// The expiry first, while the handler holds its written answer.
	var errw syncBuffer
	exited := watchedRun(t, "safety-guard", "", &errw)
	wrote, release := make(chan struct{}), make(chan struct{})
	h := func(_ []string, x IO) int { x.Out.Write([]byte(answer)); close(wrote); <-release; return 0 }
	var out syncBuffer
	got := make(chan int, 1)
	go func() { got <- Answer("safety-guard", nil, h, IO{strings.NewReader("{}"), &out, &errw}, nil) }()
	<-wrote
	current.expire()
	close(release)
	if code := <-got; code != 2 || <-exited != 2 || out.String() != "" || !strings.Contains(errw.String(), "did not answer") {
		t.Errorf("expiry first: Answer %d, stdout %q, stderr %q; want 2, nothing and the refusal", code, out.String(), errw.String())
	}

	// The answer first: the expiry after the disarm prints nothing.
	errw = syncBuffer{}
	exited = watchedRun(t, "safety-guard", "", &errw)
	out = syncBuffer{}
	w := current
	if code := Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(answer)); return 0 }, IO{strings.NewReader("{}"), &out, &errw}, nil); code != 0 || out.String() != answer {
		t.Errorf("answer first: %d, %q", code, out.String())
	}
	w.expire()
	select {
	case code := <-exited:
		t.Errorf("exited %d after the answer", code)
	default:
	}
	if errw.String() != "" {
		t.Errorf("answer first: stderr %q", errw.String())
	}

	// Both at once, many times: one winner each time.
	for i := 0; i < 500; i++ {
		errw = syncBuffer{}
		exited = watchedRun(t, "safety-guard", "", &errw)
		out = syncBuffer{}
		w := current
		start := make(chan struct{})
		fired := make(chan struct{})
		go func() { <-start; w.expire(); close(fired) }()
		code := Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(answer)); close(start); return 0 }, IO{strings.NewReader("{}"), &out, &errw}, nil)
		<-fired
		refused := strings.Contains(errw.String(), "did not answer")
		var exit = -1
		select {
		case exit = <-exited:
		default:
		}
		switch {
		case refused && (out.String() != "" || code != 2 || exit != 2):
			t.Fatalf("run %d: the refusal with stdout %q, Answer %d, exit %d", i, out.String(), code, exit)
		case !refused && (out.String() != answer || code != 0 || exit != -1):
			t.Fatalf("run %d: no refusal, stdout %q, Answer %d, exit %d", i, out.String(), code, exit)
		}
	}
}

// T307: the refusal of a run whose git read stalled comes alone too: the
// answer the guards gave without reading the repository is not given.
func TestAnAnswerIsNotGivenWithTheRefusalOfAGitStall(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "safety-guard", "", &errw)
	old := gitStalls
	gitStalls = func() []string { return []string{"git status (in /p) did not answer in 5s"} }
	t.Cleanup(func() { gitStalls = old })
	var out syncBuffer
	code := Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(`{"allow":true}`)); return 0 }, IO{strings.NewReader("{}"), &out, &errw}, nil)
	// T343: a stalled read says the call may be run once more, as the
	// watchdog's refusal does.
	want := "jhon: jhon hook safety-guard could not read the repository: git status (in /p) did not answer in 5s and was stopped; the call is refused, as every call no guard judged is. Run the same call once more: a first read of a large repository can be slow, and the second is usually not. If it is refused the same way again, do not run it a third time: the owner runs `jhon doctor` (and `jhon deliver check <change>` for a PR), which name what is slow or blocked (a FIFO, a socket or a device where git or Jhon reads a file of the repository).\n"
	if code != 2 || out.String() != "" || errw.String() != want {
		t.Errorf("Answer %d, stdout %q, stderr %q; want 2, nothing and the stall's refusal %q", code, out.String(), errw.String(), want)
	}
	select {
	case c := <-exited:
		t.Errorf("exited %d; the run returns its refusal", c)
	default:
	}
}

// A hook that gates nothing answers as it writes: its output is not held.
func TestAnAnswerOfAHookThatGatesNothingIsNotHeld(t *testing.T) {
	var out bytes.Buffer
	if code := Answer("format-edit", nil, func(_ []string, x IO) int { x.Out.Write([]byte("x")); return 3 }, IO{strings.NewReader(""), &out, &bytes.Buffer{}}, nil); code != 3 || out.String() != "x" {
		t.Errorf("%d %q", code, out.String())
	}
}
