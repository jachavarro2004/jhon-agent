package hook

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// A guard that never answers must not let its call through (T301, L133):
// Claude Code runs a PreToolUse hook that times out as if it had allowed
// the call (unless the hook sets onFailure "block", from v2.1.295), and a
// read that blocks, on a FIFO a sandboxed command planted where Jhon reads a
// project file, cannot be cancelled. So every run of a hook that gates a
// call is watched: past GateDeadline it is refused with a reason the agent
// can act on, and the process exits, whatever its reads are doing.

// GateDeadline is how long a gating hook run may take before Jhon refuses
// its call itself. The gating hooks answer in 67-103 ms (median) and
// 183-315 ms (p99) on the owner's machine under load (T301); the
// longest legitimate wait inside one is route-guard's members check of a
// PR (memberCheckTime and memberGrace, 7 s). It is under pi's 10 s
// (shell/lib/guards.ts HOOK_TIMEOUT_MS) and under the `timeout` the Claude
// Code hooks carry (render: gateTimeout), so Jhon's refusal, which says
// what to do, is the one the agent reads.
const GateDeadline = 9 * time.Second

// DeadlineEnv shortens GateDeadline for tests: a whole number of
// milliseconds below it; any other value is ignored, so it never lengthens
// the deadline.
const DeadlineEnv = "JHON_HOOK_DEADLINE_MS"

// gatingHooks are the hooks whose answer decides whether a tool call runs:
// pre-tool and each guard it runs. agent-hooks gates on PreToolUse only
// (AgentHooks disarms the watchdog for its other events). The hooks that
// follow a call or a turn (format-edit, context-notice, announce-stop,
// return-shape) decide nothing a hang could let through, and merge-gate is
// git's: git waits for it with no timeout, so a hang stops the ref update.
var gatingHooks = []string{"pre-tool", "inspect-guard", "safety-guard", "vcs-guard", "framework-guard", "secrets-guard", "scope-guard", "route-guard", "agent-hooks"}

// Gates is whether a run of hook name is watched.
func Gates(name string) bool { return slices.Contains(gatingHooks, name) }

// exitProcess ends the process; tests replace it.
var exitProcess = os.Exit

// judging names the guard judging now, for the refusal: pre-tool's and
// agent-hooks' loops set it.
var judging atomic.Value

func judgeNow(name string) { judging.Store(name) }

// watchdog is the process's watch over its hook run.
type watchdog struct {
	mu       sync.Mutex
	disarmed bool
	timer    *time.Timer
}

// current is the run's watchdog: one hook runs per process.
var current *watchdog

// gateDeadline is GateDeadline, or DeadlineEnv's shorter value.
func gateDeadline() time.Duration {
	if ms, err := strconv.Atoi(strings.TrimSpace(os.Getenv(DeadlineEnv))); err == nil && ms > 0 {
		if d := time.Duration(ms) * time.Millisecond; d < GateDeadline {
			return d
		}
	}
	return GateDeadline
}

// Watch arms the watchdog for a run of hook name, when it gates a call
// (Gates): if the run has not been disarmed (Disarm) within the deadline,
// it writes the refusal to errw, records it with rec's recorder (when it
// gives one, within a bound), ends the processes this one started, and
// exits 2: the refusal of both runtimes (exit 2 and the reason on stderr).
// Call it before anything the hook reads.
func Watch(name string, errw io.Writer, rec func() Recorder) {
	if !Gates(name) {
		return
	}
	deadline := gateDeadline()
	start := time.Now()
	w := &watchdog{}
	w.timer = time.AfterFunc(deadline, func() {
		w.mu.Lock()
		if w.disarmed {
			w.mu.Unlock()
			return
		}
		why := refusalOnExpiry(name, deadline)
		fmt.Fprintln(errw, why)
		recordExpiry(name, why, time.Since(start), rec)
		killDescendants()
		exitProcess(2)
		// Only a test's exitProcess returns.
		w.disarmed = true
		w.mu.Unlock()
	})
	current = w
}

// Disarm ends the watch: the run answered. It waits for an expiry under way,
// which ends the process.
func Disarm() {
	w := current
	if w == nil {
		return
	}
	w.mu.Lock()
	w.disarmed = true
	w.timer.Stop()
	w.mu.Unlock()
}

// refusalOnExpiry is the refusal of a run of hook name that did not answer
// within deadline: which guard, that the call is refused, not to run it
// again, and what the owner runs.
func refusalOnExpiry(name string, deadline time.Duration) string {
	who := "jhon hook " + name
	if g, _ := judging.Load().(string); g != "" && g != name {
		who = g + " (jhon hook " + name + ")"
	}
	return "jhon: " + who + " did not answer in " + deadline.String() + "; the call is refused, as every call no guard judged is. " +
		"Do not run the same call again: it would wait the same way. " +
		"The owner runs `jhon doctor` to find what is slow or blocked (a file of the project that Jhon reads, made a FIFO or a device, stops a guard)."
}

// recordExpiry records the refusal as a jhon.hook deny, as Recorded would,
// waiting at most expiryRecordTime for the recorder.
func recordExpiry(name, why string, took time.Duration, rec func() Recorder) {
	if rec == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		if r := rec(); r != nil {
			r.Record("jhon.hook", "WARN", map[string]any{
				"jhon.hook.name":    name,
				"jhon.decision":     "deny",
				"process.exit.code": 2,
				"jhon.duration_ms":  took.Milliseconds(),
				"jhon.reason":       clip(why, 300),
				"jhon.hook.timeout": true,
			})
		}
	}()
	select {
	case <-done:
	case <-time.After(expiryRecordTime):
	}
}

const expiryRecordTime = 300 * time.Millisecond

// killDescendants kills, deepest first, every process this one started
// and theirs (a git blocked on the same FIFO), as /proc lists them; nothing
// where there is no /proc.
func killDescendants() {
	var walk func(pid string)
	walk = func(pid string) {
		tasks, _ := filepath.Glob(filepath.Join("/proc", pid, "task", "*", "children"))
		for _, t := range tasks {
			b, err := os.ReadFile(t)
			if err != nil {
				continue
			}
			for _, child := range strings.Fields(string(b)) {
				walk(child)
				if n, err := strconv.Atoi(child); err == nil && n > 1 {
					_ = syscall.Kill(n, syscall.SIGKILL)
				}
			}
		}
	}
	walk(strconv.Itoa(os.Getpid()))
}
