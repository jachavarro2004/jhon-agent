package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/render"
)

// T301: doctor warns, never fails, when the installed Claude Code is older
// than the first that honours a hook's onFailure "block", with the fix;
// from that version on it says nothing of it.
func TestDoctorWarnsOfAClaudeCodeThatIgnoresOnFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JHON_SETTINGS", filepath.Join(t.TempDir(), "settings.toml"))
	warn := "is older than 2.1.295, the first Claude Code that honours a hook's onFailure \"block\": there a guard hook that fails or times out lets its call through, and only Jhon's own 9s deadline refuses it — run 'jhon setup', which installs Claude Code " + render.ClaudeCodeVersion
	for version, warns := range map[string]bool{"2.1.273": true, "2.0.999": true, "2.1.295-rc.1": true, "1.9.400": true, "2.1.295": false, "2.1.310": false, render.ClaudeCodeVersion: false, "3.0.0": false} {
		saved := probeVersion
		probeVersion = func(command string) (string, error) {
			if command == "claude" {
				return version + " (Claude Code)\n", nil
			}
			return "", errNotInstalled
		}
		var b strings.Builder
		o := &release.Out{W: &b, E: &b}
		doctor{o: o}.versions()
		probeVersion = saved
		got := b.String()
		if want := "  warn  claude " + version + " " + warn + "\n"; strings.Contains(got, want) != warns {
			t.Errorf("claude %s: warns %v; want %v:\n%s", version, !warns, warns, got)
		}
		if !warns && strings.Contains(got, "onFailure") {
			t.Errorf("claude %s: speaks of onFailure:\n%s", version, got)
		}
		if o.Failed != 0 {
			t.Errorf("claude %s failed doctor: %d", version, o.Failed)
		}
	}
}

// T301: doctor names a FIFO planted where git reads a file of the
// repository (here its HEAD), says what it holds and the command that
// removes it, fails, and runs no git there (git would wait on it).
func TestDoctorNamesAFIFOGitWouldWaitOn(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	head := filepath.Join(dir, ".git", "HEAD")
	if err := os.Remove(head); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(head, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var b strings.Builder
	o := &release.Out{W: &b, E: &b}
	done := make(chan struct{})
	go func() { defer close(done); doctor{o: o}.project() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("doctor's project section did not return in 10s")
	}
	real := filepath.Join(evalDir(t, dir), ".git", "HEAD")
	want := real + " is a FIFO, a socket or a device where git and Jhon's guards read a file: git waits on it forever, and every guarded call from this repository is refused after 9s — if you did not make it, remove it: rm " + real
	if got := b.String(); !strings.Contains(got, want) || o.Failed != 1 {
		t.Errorf("doctor (failed %d):\n%s\nwant %q", o.Failed, got, want)
	}
}

func evalDir(t *testing.T, d string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(d)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
