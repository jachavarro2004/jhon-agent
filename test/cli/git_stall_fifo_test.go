package cli

// T301, L149: what the owner and the agent run on a repository where a
// sandboxed command left a FIFO where git or Jhon reads a file.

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

// jhonKilledPast is `jhon <args>` in dir with env, killed with its process
// group past outer; hung is whether it had to be.
func jhonKilledPast(t *testing.T, outer time.Duration, dir string, env []string, args ...string) (r support.Result, hung bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), outer)
	defer cancel()
	cmd := exec.CommandContext(ctx, support.Bin(t), args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && ctx.Err() == nil {
		t.Fatalf("jhon %v: %v", args, err)
	}
	code := 0
	if exit != nil {
		code = exit.ExitCode()
	}
	return support.Result{Code: code, Stdout: out.String(), Stderr: errb.String()}, ctx.Err() != nil
}

// stallRepo is an LDD repository with a change c1, and a scratch home.
func stallRepo(t *testing.T) (home, proj string, env []string) {
	t.Helper()
	base, err := os.MkdirTemp("", "jhon-t301-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	if base, err = filepath.EvalSymlinks(base); err != nil {
		t.Fatal(err)
	}
	home, proj = filepath.Join(base, "home"), filepath.Join(base, "proj")
	for _, d := range []string{home, proj} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	support.GitRepo(t, proj)
	support.Write(t, proj, map[string]string{"openspec/config.yaml": "schema: spec-driven\n", "openspec/changes/c1/tasks.md": "## Intent\nx\nDelivers: y\n"})
	support.Git(t, proj, "add", "-A")
	support.Git(t, proj, "commit", "-q", "-m", "init")
	env = support.Env("HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		"XDG_STATE_HOME="+filepath.Join(home, ".local", "state"), "XDG_DATA_HOME="+filepath.Join(home, ".local", "share"), "JHON_ROOT="+support.Root())
	return home, proj, env
}

// leftIn are the processes still running whose command line names dir.
func leftIn(dir string) []string {
	var out []string
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if e.Name()[0] < '0' || e.Name()[0] > '9' {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err == nil && strings.Contains(string(b), dir) {
			out = append(out, e.Name()+": "+strings.ReplaceAll(string(b), "\x00", " "))
		}
	}
	return out
}

// L149 A2: `jhon status`, `jhon risk` and `jhon executions run --dry-run`
// waited forever on a FIFO planted as .git/HEAD, and the status bar's
// refresh left a blocked git each time. Each answers now, says which git
// stalled and what the owner runs, and leaves no git running.
func TestACommandSaysWhichGitStalledAndLeavesNone(t *testing.T) {
	home, proj, env := stallRepo(t)
	if err := os.Rename(filepath.Join(proj, ".git", "HEAD"), filepath.Join(home, "HEAD.real")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(proj, ".git", "HEAD"), 0o600); err != nil {
		t.Fatal(err)
	}
	env = append(env, "JHON_GIT_READ_MS=500")
	for _, args := range [][]string{{"status"}, {"risk"}, {"executions", "run", "c1", "--dry-run"}} {
		r, hung := jhonKilledPast(t, 30*time.Second, proj, env, args...)
		if hung {
			t.Errorf("jhon %v: still running after 30s", args)
			continue
		}
		for _, want := range []string{"jhon: git ", "(in " + proj + ") did not answer in 500ms and was stopped", "run `jhon doctor`"} {
			if !strings.Contains(r.Stderr, want) {
				t.Errorf("jhon %v: stderr %q lacks %q", args, r.Stderr, want)
			}
		}
	}
	if left := leftIn(proj); len(left) > 0 {
		t.Errorf("processes left running: %v", left)
	}
}

// A jhon killed while its git read waits on a FIFO (pi's status bar kills
// `jhon status` past 15 s) leaves no git behind: git dies with it.
func TestAKilledJhonLeavesNoGit(t *testing.T) {
	home, proj, env := stallRepo(t)
	if err := os.Rename(filepath.Join(proj, ".git", "HEAD"), filepath.Join(home, "HEAD.real")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(proj, ".git", "HEAD"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(support.Bin(t), "risk")
	cmd.Dir, cmd.Env = proj, env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Ended in any case, with whatever it left, by the test.
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		for _, l := range leftIn(proj) {
			if pid, err := strconv.Atoi(strings.SplitN(l, ":", 2)[0]); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	// Its git is waiting once a git of it names the folder.
	for i := 0; i < 200 && len(leftIn(proj)) == 0; i++ {
		time.Sleep(25 * time.Millisecond)
	}
	if len(leftIn(proj)) == 0 {
		t.Fatal("no git of jhon's started")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	for i := 0; i < 200 && len(leftIn(proj)) > 0; i++ {
		time.Sleep(25 * time.Millisecond)
	}
	if left := leftIn(proj); len(left) > 0 {
		t.Errorf("left running after jhon was killed: %v", left)
	}
}

// L149 A4: a linked LDD config is said the same way, with its limit and
// the fix, by settings, risk, status and deliver check.
func TestALinkedLddConfigIsSaidWithItsFixEverywhere(t *testing.T) {
	home, proj, env := stallRepo(t)
	real := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(real, []byte("schema: spec-driven\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(proj, "openspec", "config.yaml")
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, config); err != nil {
		t.Fatal(err)
	}
	want := config + " is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at " + config + " in place of the link (it points to " + real + ")"
	for _, args := range [][]string{{"settings"}, {"risk"}, {"status"}, {"deliver", "check", "c1"}} {
		r, hung := jhonKilledPast(t, 60*time.Second, proj, env, args...)
		if hung || !strings.Contains(r.Stdout+r.Stderr, want) {
			t.Errorf("jhon %v (hung %v): %q; want %q", args, hung, r.Stdout+r.Stderr, want)
		}
	}
}
