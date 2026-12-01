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

	"github.com/jachavarro2004/jhon-agent/engine/internal/project"
)

// A guard that never answers must not let its call through (T301, L133;
// backported to 0.4.x by T305): Claude Code runs a PreToolUse hook that
// times out as if it had allowed the call (unless the hook sets onFailure
// "block", from v2.1.295), and a read that blocks, on a FIFO a sandboxed
// command planted where Jhon or git reads a project file, cannot be
// cancelled. So every run of a hook that gates a call is watched: past
// GateDeadline it is refused with a reason the owner can act on, and the
// process exits, whatever its reads are doing.

// GateDeadline is how long a gating hook run may take before Jhon refuses
// its call itself. The gating hooks answer in 67-103 ms (median) and
// 183-315 ms (p99) on the owner's machine under load (T301); the longest
// legitimate wait inside one on 0.4.x is the launch context (2 s and 3 s,
// in parallel) or the sandbox's probe (5 s, once). It is under pi's 10 s
// (shell/lib/guards.ts HOOK_TIMEOUT_MS) and under the `timeout` the Claude
// Code hooks carry (render: gateFields), so Jhon's refusal, which says what
// to do, is the one the agent reads.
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
// agent-hooks' loops set it. judgingIn holds the folders the refusal tells
// the owner to search (BlockingFolders of the payload's cwd).
var judging, judgingIn atomic.Value

func judgeNow(name string) { judging.Store(name) }

// judgeIn records the call's folder for the refusal: first the folder
// itself, then the folders to search, which takes a few Lstat calls and one
// read that does not wait.
func judgeIn(cwd string) {
	if cwd == "" {
		return
	}
	judgingIn.Store([]string{cwd})
	judgingIn.Store(BlockingFolders(cwd))
}

// watchdog is the process's watch over its hook run: disarmed once the run
// answered, fired once the deadline refused it; never both.
type watchdog struct {
	mu       sync.Mutex
	disarmed bool
	fired    bool
	timer    *time.Timer
	expire   func()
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
		w.fired = true
		why := refusalOnExpiry(name, deadline)
		fmt.Fprintln(errw, why)
		recordExpiry(name, why, time.Since(start), rec)
		KillDescendants()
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
	return true
}

// Answer runs hook name as `jhon hook` does (Recorded) and gives its
// answer. A hook that gates a call is watched (Watch), and its stdout is
// held until the watch is disarmed (T305, A1 of odd/tasks/phase2-guards.md
// L178): the runtime gets either the complete answer with the hook's exit
// code, or the watchdog's refusal with exit 2 and nothing on stdout, never
// both.
func Answer(name string, args []string, h Handler, x IO, rec Recorder) int {
	if !Gates(name) {
		return Recorded(name, args, h, x, rec)
	}
	var out bytes.Buffer
	code := Recorded(name, args, h, IO{In: x.In, Out: &out, Err: x.Err}, rec)
	if !Disarm() {
		return 2
	}
	x.Out.Write(out.Bytes())
	return code
}

// refusalOnExpiry is the refusal of a run of hook name that did not answer
// within deadline: which guard, that the call is refused, not to run it
// again, and what holds a guard on 0.4.x, where Jhon and the git it starts
// read the project's files with no bound: a file made a FIFO, a socket or a
// device, which the owner finds with the command it names; or a call too
// large to judge in time (the watchdog cannot tell a wait from work).
func refusalOnExpiry(name string, deadline time.Duration) string {
	who := "jhon hook " + name
	if g, _ := judging.Load().(string); g != "" && g != name {
		who = g + " (jhon hook " + name + ")"
	}
	folders, _ := judgingIn.Load().([]string)
	if len(folders) == 0 {
		if wd, err := os.Getwd(); err == nil && wd != "" {
			folders = BlockingFolders(wd)
		}
	}
	return "jhon: " + who + " did not answer in " + deadline.String() + "; the call is refused, as every call no guard judged is. " +
		"Do not run the same call again: it would wait the same way. " +
		"A file Jhon or git reads for this folder may be a FIFO, a socket or a device that a command made, or the call was too large to judge in time: " +
		"the owner lists such files with " + FindAdvice(folders) + ", removes the ones that do not belong there, and runs `jhon doctor`; if it lists none, split the call into smaller ones."
}

// findTypes are find's tests for the files that hold a read.
const findTypes = `\( -type p -o -type s -o -type b -o -type c \) -print`

// FindBlocking is the command that lists the FIFOs, sockets and devices
// under folders, each quoted for the shell: what holds a read of Jhon's or
// git's.
func FindBlocking(folders []string) string {
	q := make([]string, len(folders))
	for i, f := range folders {
		q[i] = shellQuote(f)
	}
	return "find " + strings.Join(q, " ") + " " + findTypes
}

// FindAdvice is FindBlocking's command in backquotes; with no folder known,
// the same command for the current folder and where to run it, saying
// Jhon could not tell the call's folder.
func FindAdvice(folders []string) string {
	if len(folders) == 0 {
		return "`find . " + findTypes + "` in the project's top folder and in each git folder its `.git` file and git's configuration name (Jhon could not tell the call's folder)"
	}
	return "`" + FindBlocking(folders) + "`"
}

// BlockingFolders are the folders to search for a file planted where Jhon
// or git reads for a call in dir (T301, T305 B1): the project's top (the
// first folder from dir up that holds a `.git` entry, else dir), the git
// folder a `.git` file there names, the common git folder its commondir
// file names, and the folders of the files git's configuration there
// names: include.path and includeIf.*.path (an included file's own
// includes too), core.excludesFile and core.attributesFile. A folder inside
// one already named is left out, and one holding a folder already named
// takes its place. Nothing here waits: the `.git` entries are only
// Lstat'ed, and every file is read only when it is regular, without
// blocking and bounded (project.ReadRegular); one that cannot be read
// adds nothing.
func BlockingFolders(dir string) []string {
	top, found := dir, false
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			top, found = d, true
			break
		}
		if d == filepath.Dir(d) {
			break
		}
	}
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		var kept []string
		for _, o := range out {
			if project.Within(p, o) {
				return
			}
			if !project.Within(o, p) {
				kept = append(kept, o)
			}
		}
		out = append(kept, p)
	}
	add(top)
	if !found {
		return out
	}
	dot := filepath.Join(top, ".git")
	gitdir := ""
	if fi, err := os.Lstat(dot); err == nil && fi.IsDir() {
		gitdir = dot
	} else {
		gitdir = gitdirOf(dot)
	}
	if gitdir == "" {
		return out
	}
	add(gitdir)
	common := gitdir
	if b, err := project.ReadRegular(filepath.Join(gitdir, "commondir"), 4096); err == nil {
		if line, _, _ := strings.Cut(string(b), "\n"); strings.TrimSpace(line) != "" {
			common = absFrom(gitdir, strings.TrimSpace(line))
			add(common)
		}
	}
	read := map[string]bool{}
	var config func(file string, depth int)
	config = func(file string, depth int) {
		if depth > 4 || len(read) >= 16 || read[file] {
			return
		}
		read[file] = true
		b, err := project.ReadRegular(file, 1<<20)
		if err != nil {
			return
		}
		for _, e := range configPaths(string(b)) {
			p := expandHome(e.value)
			if p == "" {
				continue
			}
			if e.include {
				p = absFrom(filepath.Dir(file), p)
			} else {
				p = absFrom(top, p)
			}
			add(filepath.Dir(p))
			if e.include {
				config(p, depth+1)
			}
		}
	}
	config(filepath.Join(gitdir, "config"), 0)
	config(filepath.Join(common, "config"), 0)
	return out
}

// absFrom is p resolved against base when relative.
func absFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// expandHome is a git path value with a leading `~/` expanded to HOME, as
// git does; "" for `~user/` and for an empty value, which name nothing
// Jhon can place.
func expandHome(v string) string {
	switch {
	case v == "":
		return ""
	case v == "~" || strings.HasPrefix(v, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, strings.TrimPrefix(v, "~"))
	case strings.HasPrefix(v, "~"):
		return ""
	}
	return v
}

// configPath is a path git's configuration names: include says whether it
// is a file git reads as more configuration.
type configPath struct {
	value   string
	include bool
}

// configPaths are the include.path, includeIf.*.path, core.excludesFile
// and core.attributesFile values of a git config file's text, in order,
// read by hand (no git runs): sections and keys case-insensitively, a value
// unquoted, its escapes read and its comment dropped.
func configPaths(text string) []configPath {
	var out []configPath
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				section = ""
				continue
			}
			name, _, _ := strings.Cut(strings.TrimSpace(line[1:end]), " ")
			name, _, _ = strings.Cut(name, ".")
			section = strings.ToLower(strings.TrimSpace(name))
			if line = strings.TrimSpace(line[end+1:]); line == "" {
				continue
			}
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		switch {
		case (section == "include" || section == "includeif") && key == "path":
			out = append(out, configPath{configValue(value), true})
		case section == "core" && (key == "excludesfile" || key == "attributesfile"):
			out = append(out, configPath{configValue(value), false})
		}
	}
	return out
}

// configValue is a git config value as git reads it: quotes removed,
// `\"`, `\\`, `\t` and `\n` read, a `#` or `;` outside quotes ending it,
// and the spaces around it dropped.
func configValue(v string) string {
	var b strings.Builder
	quoted := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '\\' && i+1 < len(v):
			i++
			switch v[i] {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			default:
				b.WriteByte(v[i])
			}
		case c == '"':
			quoted = !quoted
		case !quoted && (c == '#' || c == ';'):
			return strings.TrimSpace(b.String())
		default:
			b.WriteByte(c)
		}
	}
	return strings.TrimSpace(b.String())
}

// gitdirOf is the folder a regular `.git` file names after `gitdir:`,
// relative to the file's folder; "" for anything else. It is read only as
// a regular file, without waiting (project.ReadRegular).
func gitdirOf(dot string) string {
	if fi, err := os.Lstat(dot); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	b, err := project.ReadRegular(dot, 4096)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	p, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	if p = strings.TrimSpace(p); !ok || p == "" {
		return ""
	}
	return absFrom(filepath.Dir(dot), p)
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

// KillDescendants kills, deepest first, every process this one started
// and theirs (a git blocked on the same FIFO), as /proc lists them; nothing
// where there is no /proc.
func KillDescendants() {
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
