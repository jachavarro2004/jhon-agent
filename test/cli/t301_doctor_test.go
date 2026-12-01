package cli

// T301, backported to 0.4.x (T305): a guard that does not answer tells the
// owner to run `jhon doctor`, so doctor must answer where the guard did
// not (odd/tasks/phase2-guards.md L133, L178).

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t301Doctor runs `jhon doctor` in dir, killed with its group past 120 s;
// it fails t when doctor had to be, or left a process of its group.
func t301Doctor(t *testing.T, dir string, env []string) (code int, stdout string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, support.Bin(t), "doctor")
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
	err := cmd.Wait()
	if ctx.Err() != nil {
		t.Fatalf("doctor still ran after 120s in %s:\n%s", dir, out.String())
	}
	for end := time.Now().Add(10 * time.Second); syscall.Kill(-pgid, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Errorf("a process of doctor's group %d still runs 10s after it exited", pgid)
			break
		}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	return code, out.String()
}

// A folder whose repository's config includes a FIFO outside it: git, which
// doctor's project check starts, waits on it. The section is a problem that
// names the command listing the FIFO (T305 B1), doctor goes on, and the git
// it left is ended.
func TestT301DoctorAnswersInAFolderWhoseGitConfigIncludesAFIFO(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	planted := filepath.Join(m.home, "elsewhere", "inc")
	support.Write(t, filepath.Dir(planted), map[string]string{"keep": ""})
	if err := syscall.Mkfifo(planted, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(m.proj, ".git", "config")
	support.Write(t, filepath.Dir(cfg), map[string]string{"config": support.Read(t, cfg) + "[include]\n\tpath = " + planted + "\n"})
	support.Write(t, m.home, map[string]string{"settings.toml": ""})
	env := append(append([]string{}, m.env...), "JHON_SETTINGS="+filepath.Join(m.home, "settings.toml"))
	code, stdout := t301Doctor(t, m.proj, env)
	if code != 1 {
		t.Errorf("doctor: exit %d; want 1 (a problem)", code)
	}
	const said = "  FAIL  the project check did not answer in 10s: a file Jhon or git reads for this folder may be a FIFO, a socket or a device that a command made; list them with `"
	_, rest, ok := strings.Cut(stdout, said)
	command, _, closed := strings.Cut(rest, "`")
	if !ok || !closed {
		t.Fatalf("doctor does not name the stalled section with a command:\n%s", stdout)
	}
	if !strings.Contains(rest, "\nversions\n") {
		t.Errorf("doctor stopped at the stalled section:\n%s", stdout)
	}
	found := support.Run(t, support.Cmd{Args: []string{"sh", "-c", command}, Dir: m.home, Env: support.Env()})
	if !strings.Contains(found.Stdout, planted+"\n") {
		t.Errorf("doctor's command %q: exit %d, stdout %q, stderr %q; want the FIFO %s", command, found.Code, found.Stdout, found.Stderr, planted)
	}
}

// On 0.4.1 doctor's sandbox section read the gitdir file a planted `.git`
// file names and waited forever on the FIFO there (L133); that read no
// longer waits (T305 A2), so doctor answers with no section stalled.
func TestT301DoctorAnswersInAFolderWhoseGitdirIsAFIFO(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	planted := filepath.Join(m.home, "planted")
	admin := filepath.Join(m.home, "elsewhere", "wt", "worktrees", "x")
	support.Write(t, planted, map[string]string{".git": "gitdir: " + admin + "\n"})
	support.Write(t, admin, map[string]string{"keep": ""})
	if err := syscall.Mkfifo(filepath.Join(admin, "gitdir"), 0o600); err != nil {
		t.Fatal(err)
	}
	support.Write(t, m.home, map[string]string{"settings.toml": ""})
	env := append(append([]string{}, m.env...), "JHON_SETTINGS="+filepath.Join(m.home, "settings.toml"))
	_, stdout := t301Doctor(t, planted, env)
	if strings.Contains(stdout, "did not answer") || !strings.Contains(stdout, "\nsandbox\n") || !strings.Contains(stdout, "\nversions\n") {
		t.Errorf("doctor in a folder whose gitdir file is a FIFO:\n%s", stdout)
	}
}
