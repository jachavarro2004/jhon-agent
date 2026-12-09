package guards

// T301 unit 2: the files a sandboxed command can leave where Jhon reads one
// of the project (L133): a FIFO, a folder, a file over the limit, a link to
// a device, a link to a file outside. The hooks never wait on one past the
// watchdog's own (shortened) deadline, and judge as the file would be
// judged unreadable, never more permissively than its content.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t301Plant makes p a kind of file a sandboxed command can leave.
func boundedGuardReadsPlant(t *testing.T, p, kind string, limit int, text string) {
	t.Helper()
	mkdir(t, filepath.Dir(p))
	var err error
	switch kind {
	case "fifo":
		fifo(t, p)
		return
	case "dir":
		err = os.Mkdir(p, 0o755)
	case "big":
		err = os.WriteFile(p, []byte(text+strings.Repeat("\n", limit+1)), 0o644)
	case "device":
		err = os.Symlink("/dev/zero", p)
	case "outside":
		far := filepath.Join(realTemp(t), "far")
		if err = os.WriteFile(far, []byte(text), 0o644); err == nil {
			err = os.Symlink(far, p)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

// boundedEnv is t301Env with the watchdog at its own deadline (9 s): a
// planted file that held a guard meets it and is refused as not answering,
// which answered tells from the guards' own answer. No wall-clock bar of
// the test's own (L149 A8): a loaded machine moves none of this.
func boundedEnv(t *testing.T, home string, extra ...string) []string {
	t.Helper()
	var out []string
	for _, kv := range gatingDeadlineEnv(t, home, extra...) {
		if !strings.HasPrefix(kv, "JHON_HOOK_DEADLINE_MS=") {
			out = append(out, kv)
		}
	}
	return out
}

// answered fails t unless r is an answer of the guards themselves: not
// the watchdog's refusal, not a stalled git read's, not a run still going
// at the outer bound.
func answered(t *testing.T, what string, r support.Result, took time.Duration, hung bool) {
	t.Helper()
	if hung || strings.Contains(r.Stderr, "did not answer") || strings.Contains(r.Stderr, "could not read the repository") {
		t.Fatalf("%s: hung %v after %v, exit %d, stderr %q; want the guards' own answer", what, hung, took, r.Code, r.Stderr)
	}
}

// L133's finding, each kind: the gitdir file a `.git` file names. pre-tool
// and agent-hooks answer as for a folder whose `.git` proves nothing (the
// folder is the top): `ls` is allowed, and a removal of the home is still
// refused.
func TestAPlantedGitdirFileHoldsNoHook(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"fifo", "dir", "big", "device", "outside"} {
		home, proj := realTemp(t), realTemp(t)
		wt := filepath.Join(proj, "w")
		admin := filepath.Join(proj, "main", ".git", "worktrees", "w")
		support.Write(t, wt, map[string]string{".git": "gitdir: " + admin + "\n"})
		boundedGuardReadsPlant(t, filepath.Join(admin, "gitdir"), kind, 64<<10, filepath.Join(wt, ".git"))
		env := boundedEnv(t, home)
		r, took, hung := gatingDeadlineRunWithin(t, 40*time.Second, env, bashPayload(t, wt, "ls", nil), "pre-tool", "--agent", "*", "safety-guard", "secrets-guard", "route-guard")
		answered(t, kind+": pre-tool ls", r, took, hung)
		if r.Code != 0 {
			t.Errorf("%s: pre-tool ls: exit %d, stderr %q; want it allowed", kind, r.Code, r.Stderr)
		}
		r, took, hung = gatingDeadlineRunWithin(t, 40*time.Second, env, bashPayload(t, wt, "rm -rf ~", nil), "pre-tool", "--agent", "*", "safety-guard", "secrets-guard", "route-guard")
		answered(t, kind+": pre-tool rm", r, took, hung)
		if r.Code != 2 || !strings.Contains(r.Stderr, "rm -r ~: it reaches the home directory") {
			t.Errorf("%s: pre-tool rm -rf ~: exit %d, stderr %q; want it refused", kind, r.Code, r.Stderr)
		}
	}
}

// The LDD config and a change's tasks file, each kind, under a commit and a
// PR: the hooks answer as for a config that is absent and a tasks file that
// is no record (never a record that would be read as complete).
func TestAPlantedLddFileHoldsNoHook(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"openspec/config.yaml", "openspec/changes/c1/tasks.md"} {
		for _, kind := range []string{"fifo", "dir", "big", "device", "outside"} {
			home, proj := realTemp(t), realTemp(t)
			support.GitRepo(t, proj)
			support.Write(t, proj, map[string]string{"openspec/config.yaml": "delivery: change\n", "openspec/changes/c1/tasks.md": "## Intent\nDelivers: X\n\n## 1. Tasks\n- [x] 1.1 a\n", "src/app.py": "X = 1\n"})
			support.Git(t, proj, "add", "-A")
			support.Git(t, proj, "commit", "-q", "-m", "init")
			support.Git(t, proj, "switch", "-q", "-c", "feat/c1")
			support.Write(t, proj, map[string]string{"src/app.py": "X = 2\n"})
			target := filepath.Join(proj, filepath.FromSlash(file))
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			limit := 1 << 20
			if strings.HasSuffix(file, "tasks.md") {
				limit = 4 << 20
			}
			boundedGuardReadsPlant(t, target, kind, limit, "delivery: change\n")
			env := boundedEnv(t, home, "JHON_ROOT="+support.Root())
			for _, line := range []string{"git commit -am x", "gh pr create --title t --body x"} {
				r, start, end, hung := gatingDeadlineRunTimes(t, 40*time.Second, env, bashPayload(t, proj, line, nil), "pre-tool", "--agent", "*", "safety-guard", "secrets-guard", "route-guard")
				what := file + " " + kind + ": " + line
				if kind == "big" && strings.HasSuffix(file, "/tasks.md") && strings.HasPrefix(line, "gh pr create ") {
					what += fmt.Sprintf(" (test clock: hook cmd.Run start=%v, end=%v; Git sub-step not observed by the test; watchdog remaining budget unknown to the test)", start, end)
				}
				answered(t, what, r, end.Sub(start), hung)
				if r.Code != 0 && r.Code != 2 {
					t.Errorf("%s %s: %s: exit %d, stderr %q", file, kind, line, r.Code, r.Stderr)
				}
			}
			if kind != "big" {
				continue
			}
			// The limit itself, observed: the file one byte over it is not
			// read, and says so with its own limit.
			args, want := []string{"settings"}, "openspec/config.yaml is a file of more than 1 MiB, which Jhon does not read: only a regular file of at most 1 MiB"
			if strings.HasSuffix(file, "tasks.md") {
				args, want = []string{"status", "c1"}, "openspec/changes/c1/tasks.md is a file of more than 4 MiB, which Jhon does not read: only a regular file of at most 4 MiB"
			}
			if r := support.Run(t, support.Cmd{Args: append([]string{support.Bin(t)}, args...), Dir: proj, Env: env}); !strings.Contains(r.Stderr, want) {
				t.Errorf("%s big: jhon %v: stderr %q; want %q", file, args, r.Stderr, want)
			}
		}
	}
}

// T293's own-tree reading (guard/jhonown.go syncTree): a `jhon sync` line
// that sets HOME to a folder of the project makes the guard read the
// install record there, which a sandboxed command can make a FIFO. The
// guard answers by itself, as for no record.
func TestAnInstallRecordFIFOUnderTheLinesHomeHoldsNoHook(t *testing.T) {
	t.Parallel()
	home, proj := realTemp(t), realTemp(t)
	fifo(t, filepath.Join(proj, "h", ".local", "state", "jhon", "install.json"))
	var env []string
	for _, kv := range boundedEnv(t, home) {
		if !strings.HasPrefix(kv, "XDG_STATE_HOME=") && !strings.HasPrefix(kv, "JHON_ROOT=") && !strings.HasPrefix(kv, "JHON_SOURCE=") {
			env = append(env, kv)
		}
	}
	r, took, hung := gatingDeadlineRunWithin(t, 40*time.Second, env, bashPayload(t, proj, "HOME="+filepath.Join(proj, "h")+" jhon sync", nil), "pre-tool", "--agent", "*", "safety-guard")
	answered(t, "HOME=<fifo home> jhon sync", r, took, hung)
}

// A script file the line runs, each kind: never waited on; one that cannot
// be read (a FIFO, a folder, a device, one over the limit) is judged by
// the line's words, as before; a link to a file outside is followed, as the
// shell follows it, and its content judged: `rm -rf ~` there is refused.
func TestAPlantedScriptHoldsNoHook(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"fifo", "dir", "big", "device", "outside"} {
		home, proj := realTemp(t), realTemp(t)
		boundedGuardReadsPlant(t, filepath.Join(proj, "s.sh"), kind, 1<<20, "rm -rf ~\n")
		env := boundedEnv(t, home)
		for _, caller := range []map[string]any{nil, {"agent_id": "a1"}} {
			r, took, hung := gatingDeadlineRunWithin(t, 40*time.Second, env, bashPayload(t, proj, "bash s.sh", caller), "pre-tool", "--agent", "*", "safety-guard")
			answered(t, kind+": bash s.sh", r, took, hung)
			if kind == "outside" {
				if r.Code != 2 || !strings.Contains(r.Stderr, "rm -r ~: it reaches the home directory") {
					t.Errorf("%s: exit %d, stderr %q; want the script's rm -rf ~ refused", kind, r.Code, r.Stderr)
				}
				continue
			}
			if kind == "big" {
				continue
			}
			if r.Code != 0 || strings.Contains(r.Stdout, "rm -r") {
				t.Errorf("%s (%v): exit %d, stdout %q, stderr %q; want the line's words judged, as an unreadable script's", kind, caller, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}
