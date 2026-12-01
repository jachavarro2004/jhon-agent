package guards

// T301, backported to 0.4.x (T305; odd/tasks/phase2-guards.md L133, L149,
// L156): a guard that never answers is refused by Jhon itself, in time,
// under any runtime (hook.Watch), and ends what it started. The hangs here
// are FIFOs where a hook reads a file: the agent's definition, the
// owner's; the gitdir file a `.git` file names, which a sandboxed command
// can plant (L133, project/repo.go target); and a repository's HEAD, which
// holds the git a guard starts. (Main's test of a FIFO at JHON_SETTINGS is
// not ported: 0.4.x's hooks answer there, 7-10 ms on b6dcfe1's build.)

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t301Deadline is the watchdog's deadline the tests set (hook.DeadlineEnv),
// and t301Outer the bound past which a run counts as hung and is killed.
const (
	t301Deadline = "1500"
	t301Outer    = 15 * time.Second
)

// t301Run is `jhon hook <args>` with stdin and env, killed with every
// process it started past t301Outer; hung is whether it had to be. pgid is
// the run's process group, its own.
func t301Run(t *testing.T, env []string, stdin string, args ...string) (r support.Result, took time.Duration, hung bool) {
	t.Helper()
	r, took, hung, _ = t301RunWithin(t, t301Outer, env, stdin, args...)
	return r, took, hung
}

// t301RunWithin is t301Run killed past outer.
func t301RunWithin(t *testing.T, outer time.Duration, env []string, stdin string, args ...string) (r support.Result, took time.Duration, hung bool, pgid int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), outer)
	defer cancel()
	cmd := exec.CommandContext(ctx, support.Bin(t), append([]string{"hook"}, args...)...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	start := time.Now()
	err := cmd.Start()
	if err != nil {
		t.Fatalf("run %v: %v", args, err)
	}
	pgid = cmd.Process.Pid
	// Whatever the run left in its group is ended by the group's id, the
	// run's own PID.
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
	err = cmd.Wait()
	took = time.Since(start)
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && ctx.Err() == nil {
		t.Fatalf("run %v: %v", args, err)
	}
	code := 0
	if exit != nil {
		code = exit.ExitCode()
	}
	return support.Result{Code: code, Stdout: out.String(), Stderr: errb.String()}, took, ctx.Err() != nil, pgid
}

// fifo makes a FIFO at p; no one ever writes it.
func fifo(t *testing.T, p string) {
	t.Helper()
	mkdir(t, filepath.Dir(p))
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
}

// t301Env is a scratch home with the watchdog's deadline shortened, and
// its extra variables.
func t301Env(t *testing.T, home string, extra ...string) []string {
	t.Helper()
	return support.Env(append([]string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"), "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"), "JHON_SANDBOX_PROJECT=",
		"JHON_HOOK_DEADLINE_MS=" + t301Deadline}, extra...)...)
}

// refusedOnTime fails t unless r is the watchdog's refusal naming guard,
// within the deadline and well before the outer bound.
func refusedOnTime(t *testing.T, what string, r support.Result, took time.Duration, hung bool, guard string) {
	t.Helper()
	if hung {
		t.Fatalf("%s: still running after %v; want a refusal within the %sms watchdog", what, t301Outer, t301Deadline)
	}
	for _, want := range []string{"jhon: " + guard + " did not answer in 1.5s; the call is refused", "Do not run the same call again",
		"the owner lists such files with `find ", "removes the ones a command made that do not belong there, and runs `jhon doctor`; if it lists none, split the call into smaller ones. (The search does not read git's global or system configuration, nor includes past 4 levels or 16 files.)"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("%s: stderr %q lacks %q", what, r.Stderr, want)
		}
	}
	if r.Code != 2 || r.Stdout != "" {
		t.Errorf("%s: exit %d, stdout %q; want 2 and nothing", what, r.Code, r.Stdout)
	}
	if took < 1400*time.Millisecond {
		t.Errorf("%s: answered in %v, before the 1.5s deadline", what, took)
	}
}

func bashPayload(t *testing.T, cwd, command string, extra map[string]any) string {
	t.Helper()
	p := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": command}, "cwd": cwd, "session_id": "s", "permission_mode": "default"}
	for k, v := range extra {
		p[k] = v
	}
	return js(t, p)
}

// Claude Code's plugin hook, agent-hooks, on PreToolUse: the agent's own
// definition never answers; refused by the watchdog. On SessionStart it
// gates nothing and is not refused on time (the runtime's own timeout
// applies there).
func TestT301AgentHooksIsRefusedOnTimeOnPreToolUseOnly(t *testing.T) {
	t.Parallel()
	home, proj := realTemp(t), realTemp(t)
	fifo(t, filepath.Join(home, ".claude", "agents", "jhon-orchestrator.md"))
	env := t301Env(t, home)
	r, took, hung := t301Run(t, env, bashPayload(t, proj, "ls", map[string]any{"agent_type": "jhon-orchestrator"}), "agent-hooks", "jhon-orchestrator")
	refusedOnTime(t, "agent-hooks PreToolUse", r, took, hung, "jhon hook agent-hooks")
	if testing.Short() {
		return
	}
	start := js(t, map[string]any{"hook_event_name": "SessionStart", "source": "startup", "cwd": proj, "session_id": "s"})
	ctxEnv := append(env[:len(env):len(env)], "JHON_HOOK_DEADLINE_MS=300")
	r, _, hung, _ = t301RunWithin(t, 4*time.Second, ctxEnv, start, "agent-hooks", "jhon-orchestrator", "--part", "1")
	if !hung || strings.Contains(r.Stderr, "did not answer") {
		t.Errorf("agent-hooks SessionStart: exit %d, stderr %q, stdout %q, hung %v; want no refusal on time (it gates nothing)", r.Code, r.Stderr, r.Stdout, hung)
	}
}

// findOf is the command a refusal names in backquotes after "lists such
// files with".
func findOf(t *testing.T, refusal string) string {
	t.Helper()
	_, rest, ok := strings.Cut(refusal, "lists such files with `")
	command, _, closed := strings.Cut(rest, "`")
	if !ok || !closed {
		t.Fatalf("the refusal names no command: %q", refusal)
	}
	return command
}

// A FIFO at a repository's HEAD holds the git a guard starts, not Jhon's
// own read: the watchdog refuses in time, from a folder below the top, and
// no process the hook started is left behind (the git blocked on the FIFO
// included). The refusal's command, typed, lists the FIFO.
func TestT301AHungGitIsRefusedOnTimeAndLeftNoProcess(t *testing.T) {
	t.Parallel()
	home, proj := realTemp(t), realTemp(t)
	support.GitRepo(t, proj)
	sub := mkdir(t, filepath.Join(proj, "src"))
	head := filepath.Join(proj, ".git", "HEAD")
	if err := os.Remove(head); err != nil {
		t.Fatal(err)
	}
	fifo(t, head)
	env := t301Env(t, home)
	r, took, hung, pgid := t301RunWithin(t, t301Outer, env, bashPayload(t, sub, "git status", nil), "pre-tool", "--agent", "*", "safety-guard", "vcs-guard", ".git", "secrets-guard", "route-guard")
	refusedOnTime(t, "pre-tool", r, took, hung, "safety-guard (jhon hook pre-tool)")
	for end := time.Now().Add(10 * time.Second); syscall.Kill(-pgid, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Errorf("a process of the hook's group %d still runs 10s after it exited", pgid)
			break
		}
	}
	if t.Failed() {
		return
	}
	found := support.Run(t, support.Cmd{Args: []string{"sh", "-c", findOf(t, r.Stderr)}, Dir: home, Env: support.Env()})
	if found.Code != 0 || found.Stdout != head+"\n" {
		t.Errorf("the refusal's command %q: exit %d, stdout %q, stderr %q; want the FIFO %s alone", findOf(t, r.Stderr), found.Code, found.Stdout, found.Stderr, head)
	}
}

// The plugin's hooks (hooks.json): the PreToolUse entry, Claude Code's one
// way to Jhon's guards, blocks its call when the hook fails or times out,
// with a timeout above the guards' own 9 s deadline and far below Claude
// Code's 600 s default. The events that gate nothing keep the defaults:
// onFailure does nothing on Stop and SubagentStop, and a failed
// SessionStart or PostToolUse hook has no call to hold.
func TestT301ThePluginsGuardsEntryBlocksOnFailure(t *testing.T) {
	t.Parallel()
	var hooks struct {
		Hooks map[string][]struct {
			Hooks []map[string]any
		}
	}
	if err := json.Unmarshal([]byte(support.Read(t, support.Path("runtimes", "claude-code", "plugin", "hooks", "hooks.json"))), &hooks); err != nil {
		t.Fatal(err)
	}
	for event, entries := range hooks.Hooks {
		for i, e := range entries {
			for _, h := range e.Hooks {
				timeout, onFailure := h["timeout"], h["onFailure"]
				if event == "PreToolUse" {
					if timeout != float64(15) || onFailure != "block" {
						t.Errorf("PreToolUse entry %d: timeout %v, onFailure %v; want 15 and \"block\"", i, timeout, onFailure)
					}
					continue
				}
				if timeout != nil || onFailure != nil {
					t.Errorf("%s entry %d: timeout %v, onFailure %v; want neither", event, i, timeout, onFailure)
				}
			}
		}
	}
	if len(hooks.Hooks["PreToolUse"]) != 1 {
		t.Errorf("%d PreToolUse entries; want 1", len(hooks.Hooks["PreToolUse"]))
	}
}
