package guards

// T305, the round's fixes on the 0.4.x backport (odd/tasks/phase2-guards.md
// L178): the settings file never answering (A3), the gitdir file a `.git`
// file names that is no file (A2: a FIFO, a link to an endless device, a
// folder, a file past the limit), and a refusal's command that types
// where a folder's name holds a space and a single quote (B1).

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// A3: the settings file never answers, named by JHON_SETTINGS or found at
// XDG_CONFIG_HOME/jhon/settings.toml: pi's pre-tool run and a guard alone
// are refused by the watchdog. Every hook run reads the settings before it
// judges, to know whether telemetry is on (cli.telemetryOn); the suite
// turns telemetry off (test/support), so these runs set JHON_TELEMETRY
// empty, as a session does.
func TestT305ASettingsFileThatNeverAnswersIsRefusedOnTime(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"JHON_SETTINGS", "XDG_CONFIG_HOME"} {
		home, proj, cfg := realTemp(t), realTemp(t), realTemp(t)
		settings := filepath.Join(cfg, "jhon", "settings.toml")
		fifo(t, settings)
		extra := []string{"JHON_TELEMETRY="}
		if how == "JHON_SETTINGS" {
			extra = append(extra, "JHON_SETTINGS="+settings)
		} else {
			extra = append(extra, "XDG_CONFIG_HOME="+cfg)
		}
		env := t301Env(t, home, extra...)
		payload := bashPayload(t, proj, "ls", nil)
		r, took, hung := t301Run(t, env, payload, "pre-tool", "--agent", "*", "safety-guard", "secrets-guard", "route-guard")
		refusedOnTime(t, how+": pre-tool", r, took, hung, "jhon hook pre-tool")
		r, took, hung = t301Run(t, env, payload, "safety-guard")
		refusedOnTime(t, how+": safety-guard alone", r, took, hung, "jhon hook safety-guard")
	}
}

// t305RunCapped is t301RunWithin that also ends the run, with every process
// of its group, once its resident memory passes capMiB: ate says so.
func t305RunCapped(t *testing.T, env []string, stdin string, args ...string) (r support.Result, hung, ate bool) {
	t.Helper()
	const capMiB = 256
	ctx, cancel := context.WithTimeout(context.Background(), t301Outer)
	defer cancel()
	cmd := exec.CommandContext(ctx, support.Bin(t), append([]string{"hook"}, args...)...)
	cmd.Env, cmd.Stdin = env, strings.NewReader(stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	for waiting := true; waiting; {
		select {
		case err = <-done:
			waiting = false
		case <-time.After(5 * time.Millisecond):
			if rssMiB(pgid) > capMiB {
				ate = true
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			}
		}
	}
	var exit *exec.ExitError
	code := 0
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	return support.Result{Code: code, Stdout: out.String(), Stderr: errb.String()}, ctx.Err() != nil, ate
}

// rssMiB is process pid's resident memory in MiB, 0 when it is gone.
func rssMiB(pid int) int {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "VmRSS:" {
			kb, _ := strconv.Atoi(f[1])
			return kb / 1024
		}
	}
	return 0
}

// A2 and L133: the gitdir file a `.git` file names is a FIFO, a link to
// /dev/zero, a folder or a file past the limit. The Claude Code agent's
// pre-tool (whose sandbox wrap reads it) and the plugin's agent-hooks
// answer by themselves, at once: no wait for the watchdog, no memory eaten
// (0.4.1 waited forever on the FIFO and read /dev/zero until it was
// killed, an exit an older Claude Code lets the call through on).
func TestT305AGitdirFileThatIsNoFileHoldsNoHook(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"fifo", "device", "dir", "big"} {
		home, proj, elsewhere := realTemp(t), realTemp(t), realTemp(t)
		admin := filepath.Join(elsewhere, "wt", "worktrees", "x")
		support.Write(t, proj, map[string]string{".git": "gitdir: " + admin + "\n"})
		planted := filepath.Join(mkdir(t, admin), "gitdir")
		switch kind {
		case "fifo":
			fifo(t, planted)
		case "device":
			symlink(t, "/dev/zero", planted)
		case "dir":
			mkdir(t, planted)
		case "big":
			support.Write(t, admin, map[string]string{"gitdir": filepath.Join(proj, ".git") + "\n" + strings.Repeat("x", 128<<10)})
		}
		command := "'" + support.Bin(t) + "' 'hook' 'pre-tool' '--agent' 'jhon-orchestrator' 'safety-guard' 'secrets-guard' 'route-guard'"
		support.Write(t, home, map[string]string{".claude/agents/jhon-orchestrator.md": "---\nname: jhon-orchestrator\nhooks:\n  PreToolUse:\n" +
			"    - matcher: \"Bash\"\n      hooks:\n        - type: command\n          command: " + js(t, command) + "\n          timeout: 15\n          onFailure: \"block\"\n---\nbody\n"})
		env := t301Env(t, home)
		for _, run := range []struct {
			what    string
			payload string
			args    []string
		}{
			{"pre-tool", bashPayload(t, proj, "ls", nil), []string{"pre-tool", "--agent", "jhon-orchestrator", "safety-guard", "secrets-guard", "route-guard"}},
			{"agent-hooks", bashPayload(t, proj, "ls", map[string]any{"agent_type": "jhon-orchestrator"}), []string{"agent-hooks", "jhon-orchestrator"}},
		} {
			r, hung, ate := t305RunCapped(t, env, run.payload, run.args...)
			if hung || ate || strings.Contains(r.Stderr, "did not answer") || (r.Code != 0 && r.Code != 2) {
				t.Errorf("%s, gitdir a %s: hung %v, ate memory %v, exit %d, stderr %q; want the guards' own answer", run.what, kind, hung, ate, r.Code, r.Stderr)
			}
		}
	}
}

// B1: a folder git reads from, outside the project, whose name holds a
// space and a single quote (an `[include] path` written quoted): the
// refusal's command types as it reads and lists the FIFO there.
func TestT305TheRefusalsFindTypesWithASpaceAndAQuoteInAFolder(t *testing.T) {
	t.Parallel()
	home, proj, elsewhere := realTemp(t), realTemp(t), realTemp(t)
	support.GitRepo(t, proj)
	planted := filepath.Join(mkdir(t, filepath.Join(elsewhere, "a b'c")), "inc")
	fifo(t, planted)
	cfg := filepath.Join(proj, ".git", "config")
	support.Write(t, filepath.Dir(cfg), map[string]string{"config": support.Read(t, cfg) + "[include]\n\tpath = \"" + planted + "\"\n"})
	t305vRefusedThenFound(t, home, proj, planted)
}
