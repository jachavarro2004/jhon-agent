package hook

import (
	"bytes"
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

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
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
// (shell/lib/guards/guards.ts HOOK_TIMEOUT_MS) and under the `timeout` the Claude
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

// walking names the linked worktree route-guard reads to name a builder
// launch's change (builderSlice), for the refusal; "" when it reads none.
var walking atomic.Value

func judgeWorktree(path string) { walking.Store(path) }

// watchdog is the process's watch over its hook run.
type watchdog struct {
	mu       sync.Mutex
	disarmed bool
	// fired is that the expiry came before the disarm: the run is refused.
	fired  bool
	timer  *time.Timer
	expire func()
	// recording is open while Answer gives the run's telemetry record
	// (beginRecord), closed by the disarm that follows it.
	recording chan struct{}
}

// recordGrace is how long an expiry that comes while Answer gives the
// run's record waits for that record and the disarm after it; a record
// that takes longer (a hung file system) is refused as any run past its
// deadline is, with no additional watchdog record (expire). A refused run ends by GateDeadline
// plus this or plus expiryRecordTime, never both: a test holds that worst
// case, with the process's start, half a second under pi's 10 s.
const recordGrace = 200 * time.Millisecond

// gitStalls is project.GitStalls; tests replace it.
var gitStalls = project.GitStalls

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
// Call it before anything the hook reads, and run the hook with Answer.
func Watch(name string, errw io.Writer, rec func() Recorder) {
	if !Gates(name) {
		return
	}
	deadline := gateDeadline()
	start := time.Now()
	w := &watchdog{}
	w.expire = func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.disarmed || w.fired {
			return
		}
		// held: the run's own record was being given when the deadline came.
		held := false
		if ch := w.recording; ch != nil {
			w.mu.Unlock()
			select {
			case <-ch:
			case <-time.After(recordGrace):
			}
			w.mu.Lock()
			if w.disarmed || w.fired {
				return
			}
			held = true
		}
		w.fired = true
		why := refusalOnExpiry(name, deadline, runningGit())
		fmt.Fprintln(errw, why)
		// A record still being given past the grace holds the recorder (one
		// lock in telemetry): a deny written now would land after it, an
		// allow then a deny for a run the runtime got refused. So the
		// watchdog adds none and exits at once. The held write cannot be
		// cancelled: it may leave a record, but a held allow is provisional.
		if !held {
			recordExpiry(name, why, time.Since(start), rec)
		}
		killDescendants()
		// A read started while the first pass ran is ended too.
		killDescendants()
		exitProcess(2)
		// Only a test's exitProcess returns.
	}
	w.timer = time.AfterFunc(deadline, w.expire)
	current = w
}

// Disarm ends the watch: the run answered. It waits for an expiry under way,
// which ends the process; it is false only where the expiry came first and
// the process goes on (a test's exitProcess), and then the run's answer
// must not be given.
func Disarm() bool {
	w := current
	if w == nil {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fired {
		return false
	}
	w.disarmed = true
	w.timer.Stop()
	if w.recording != nil {
		close(w.recording)
		w.recording = nil
	}
	return true
}

// beginRecord reports whether Answer can give its record and whether the
// watch was still armed at the start of recording. If the watch already
// fired, only the watchdog can record the run.
func beginRecord() (ok, armed bool) {
	w := current
	if w == nil {
		return true, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fired {
		return false, false
	}
	if !w.disarmed {
		w.recording = make(chan struct{})
		return true, true
	}
	return true, false
}

// Answer runs hook name as `jhon hook` does (Recorded) and gives its
// answer. A hook that gates a call is watched (Watch), and its stdout is
// held until the watch is disarmed (T307): the runtime gets either the
// complete answer with the hook's exit code, or a refusal (the watchdog's,
// or a stalled git read's) with exit 2 and nothing on stdout, never both.
// Its telemetry record holds the hook's decision, or for a stalled git
// read the refusal (a deny with exit 2 and jhon.hook.stalled). An allow
// given to the recorder while armed is provisional, not a runtime receipt.
//
// The order: the record is given while the watch is still armed, so a
// record that cannot be written (a FIFO at the day's file, a hung file
// system) is refused at the deadline as any run that does not answer;
// only then the disarm, and stdout is written only after the disarm
// succeeds. A watchdog that fires first refuses the run and records its
// own deny, the run's only record: Answer then gives none. An expiry that
// comes while the record is given waits recordGrace for it and the disarm;
// past it the run is refused with no additional record, since the
// watchdog's deny would land after the held one.
func Answer(name string, args []string, h Handler, x IO, rec Recorder) int {
	if !Gates(name) {
		return Recorded(name, args, h, x, rec)
	}
	var out bytes.Buffer
	var held *heldRecord
	var r Recorder
	if rec != nil {
		held = &heldRecord{}
		r = held
	}
	code := Recorded(name, args, h, IO{In: x.In, Out: &out, Err: x.Err}, r)
	stalled, refusal := gitStallRefusal(name)
	if held != nil && held.set {
		ok, armed := beginRecord()
		if !ok {
			return 2
		}
		held.give(rec, refusal, armed)
	}
	if !Disarm() {
		return 2
	}
	if stalled {
		fmt.Fprintln(x.Err, refusal)
		return 2
	}
	x.Out.Write(out.Bytes())
	return code
}

// heldRecord is a run's telemetry record, held until its answer is given.
type heldRecord struct {
	name, severity string
	attrs          map[string]any
	set            bool
}

func (h *heldRecord) Record(name, severity string, attrs map[string]any) {
	h.name, h.severity, h.attrs, h.set = name, severity, attrs, true
}

// give records a stall's refusal or the hook's decision. Only an allow
// that the armed watchdog can still replace gets the provisional marker.
func (h *heldRecord) give(rec Recorder, refusal string, armed bool) {
	if h == nil || !h.set {
		return
	}
	if refusal != "" {
		h.severity = "WARN"
		h.attrs["jhon.decision"] = "deny"
		h.attrs["process.exit.code"] = 2
		h.attrs["jhon.reason"] = clip(refusal, 300)
		h.attrs["jhon.hook.stalled"] = true
	} else if armed && h.attrs["jhon.decision"] == "allow" {
		h.attrs["jhon.decision.status"] = "provisional"
	}
	rec.Record(h.name, h.severity, h.attrs)
}

// refusalOnExpiry is the refusal of a run of hook name that did not answer
// within deadline: which guard, the git still running for it, that the
// call is refused, that it may be run once more, and what the owner runs
// if it is refused again; or, while route-guard reads a linked worktree to
// name a builder launch's change (walking, P45 S5), the worktree, a read
// that costs the same on every run.
func refusalOnExpiry(name string, deadline time.Duration, running []string) string {
	g, _ := judging.Load().(string)
	if w, _ := walking.Load().(string); w != "" {
		return expiryRefusal(Who(name, g), deadline, running, walkTail(w))
	}
	return ExpiryRefusal(Who(name, g), deadline, running)
}

// Who is how a refusal of a run of hook name names what did not answer:
// "jhon hook <name>", or "<judging> (jhon hook <name>)" for the guard (or
// the step, "the sandbox wrap") judging when it stopped.
func Who(name, judging string) string {
	if judging != "" && judging != name {
		return judging + " (jhon hook " + name + ")"
	}
	return "jhon hook " + name
}

// The words of both refusals of a run that could not judge, which `jhon
// audit` counts as hook timeouts (T275): JhonLead, then what did not answer
// (Who), then NoAnswer and the deadline, or NoRepository, the git reads that
// stalled and Stopped; then RefusedTail.
const (
	JhonLead     = "jhon: "
	NoAnswer     = " did not answer in "
	NoRepository = " could not read the repository: "
	Stopped      = " and was stopped"
)

// ExpiryRefusal is the watchdog's refusal of a run that did not answer
// within deadline, naming who and the git still running for it.
func ExpiryRefusal(who string, deadline time.Duration, running []string) string {
	return expiryRefusal(who, deadline, running, RefusedTail)
}

// expiryRefusal is ExpiryRefusal ending with tail.
func expiryRefusal(who string, deadline time.Duration, running []string, tail string) string {
	waiting := ""
	if len(running) > 0 {
		waiting = " (" + strings.Join(running, "; ") + " was still running)"
	}
	return JhonLead + who + NoAnswer + deadline.String() + waiting + tail
}

// StallRefusal is the refusal of a run whose git reads stalled, naming
// who and up to three of them.
func StallRefusal(who string, stalls []string) string {
	return JhonLead + who + NoRepository + strings.Join(stalls[:min(len(stalls), 3)], "; ") + Stopped + RefusedTail
}

// RefusedTail ends both refusals of a run that could not judge: the
// watchdog's and a stalled git read's. The call may be run once more (T343,
// L360: a merge's first, cold read of a large tree passed 9 s and the same
// read finished later); a second refusal goes to the owner. Nothing is kept
// between the two runs: the second is judged in full, as any call is.
const RefusedTail = refusedLead +
	"Run the same call once more: a first read of a large repository can be slow, and the second is usually not. " +
	"If it is refused the same way again, do not run it a third time: the owner runs `jhon doctor` (and `jhon deliver check <change>` for a PR), " +
	"which name what is slow or blocked (a FIFO, a socket or a device where git or Jhon reads a file of the repository)."

// refusedLead opens RefusedTail and walkTail: `jhon audit` counts a hook
// timeout by its first words ("; the call is refused").
const refusedLead = "; the call is refused, as every call no guard judged is. "

// walkTail ends the watchdog's refusal of a run that expired while
// route-guard read worktree w (P45 S5, L1): the walk reads every worktree
// on a branch (L5) and takes as long on every run, so neither a second run
// nor `jhon doctor` is the remedy.
func walkTail(w string) string {
	return refusedLead + "It was reading the worktree " + w + ": to name the change a builder is launched for, it reads every worktree on a branch, " +
		"which takes as long on every run: the same call is refused the same way again, so tell the owner, naming that worktree."
}

// gitStallRefusal is whether a git read of this gating run was stopped at
// its deadline (project.GitStalls, L149 B1), with the refusal: the guards
// judged with a repository they could not read, so the run is refused as
// the watchdog refuses (exit 2). Never for a run already disarmed.
func gitStallRefusal(name string) (bool, string) {
	w := current
	if w == nil {
		return false, ""
	}
	w.mu.Lock()
	armed := !w.disarmed
	w.mu.Unlock()
	stalls := gitStalls()
	if !armed || len(stalls) == 0 {
		return false, ""
	}
	g, _ := judging.Load().(string)
	return true, StallRefusal(Who(name, g), stalls)
}

// runningGit is the command line of each git this process started that is
// still running, as /proc shows it; none where there is no /proc.
func runningGit() []string {
	var out []string
	tasks, _ := filepath.Glob(filepath.Join("/proc", strconv.Itoa(os.Getpid()), "task", "*", "children"))
	for _, t := range tasks {
		b, err := os.ReadFile(t)
		if err != nil {
			continue
		}
		for _, child := range strings.Fields(string(b)) {
			comm, _ := os.ReadFile(filepath.Join("/proc", child, "comm"))
			line, _ := os.ReadFile(filepath.Join("/proc", child, "cmdline"))
			if strings.TrimSpace(string(comm)) != "git" || len(line) == 0 {
				continue
			}
			words := strings.Split(strings.TrimRight(string(line), "\x00"), "\x00")
			out = append(out, clip(strings.Join(words, " "), 200))
			if len(out) == 3 {
				return out
			}
		}
	}
	return out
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

const expiryRecordTime = 200 * time.Millisecond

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
