package sandbox

import (
	"bytes"
	"context"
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

// T301 (L133): `jhon sandbox run` reads, outside the sandbox, files a
// sandboxed command can write: the gitdir file a `.git` file names
// (project.ReadRepo) and the LDD config. Made a FIFO, each held the run
// forever; now the run answers, with the planted file read as one that
// cannot be read.
func TestT301APlantedFIFODoesNotHoldSandboxRun(t *testing.T) {
	for _, site := range []struct{ name, fifo, dot string }{
		{"the gitdir file a .git file names", "w/wt/worktrees/x/gitdir", "w/.git"},
		{"the LDD config", "openspec/config.yaml", ""},
	} {
		b := newBox(t)
		dir := b.proj
		if site.dot != "" {
			dir = filepath.Join(b.proj, "w")
			support.Write(t, b.proj, map[string]string{site.dot: "gitdir: " + filepath.Join(b.proj, "w", "wt", "worktrees", "x") + "\n"})
		}
		p := filepath.Join(b.proj, filepath.FromSlash(site.fifo))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, support.Bin(t), "sandbox", "run", "--", "sh", "-c", "echo ran")
		cmd.Dir, cmd.Env = dir, b.env
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = 2 * time.Second
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		hung := ctx.Err() != nil
		cancel()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) && !hung {
			t.Fatal(err)
		}
		if hung {
			t.Errorf("%s: `jhon sandbox run` still ran after 20s; want an answer", site.name)
			continue
		}
		if err != nil || strings.TrimSpace(out.String()) != "ran" {
			t.Errorf("%s: %v, stdout %q, stderr %q; want the command run", site.name, err, out.String(), errb.String())
		}
	}
}
