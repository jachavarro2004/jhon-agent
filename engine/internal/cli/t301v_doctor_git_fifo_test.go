package cli

// T301 verifier (B1): the watchdog's refusal sends the owner to `jhon
// doctor` "to find what is slow or blocked", and the docs say doctor names
// each FIFO where git reads a file of the repository. A sandboxed command
// can append an [include] to .git/config (the sandbox lets it write .git)
// and make the included file a FIFO, or make a work-tree .gitignore or
// .gitattributes a FIFO: git then waits forever, every commit/PR (or every)
// guarded call is refused after 9s, and doctor's project section hangs
// (cli.projectLine -> vcs.GitTopLevel; cli.unignoredToolData) and names
// nothing. Doctor must answer and name the file.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/release"
)

func TestT301VDoctorNamesAGitFIFOOutsideTheGitFolderAndNeverHangs(t *testing.T) {
	for _, c := range []struct {
		name, fifo string
		setup      func(dir, fifo string) error
	}{
		{"an included config file", "inc.fifo", func(dir, fifo string) error {
			f, err := os.OpenFile(filepath.Join(dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.WriteString("[include]\n\tpath = " + fifo + "\n")
			return err
		}},
		{"the work tree's .gitignore", ".gitignore", func(string, string) error { return nil }},
		{"the work tree's .gitattributes", ".gitattributes", func(string, string) error { return nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, args := range [][]string{{"init", "-q", "-b", "main", dir}, {"-C", dir, "-c", "user.email=a@b", "-c", "user.name=n", "commit", "-q", "--allow-empty", "-m", "i"}} {
				if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			fifo := filepath.Join(dir, c.fifo)
			if err := c.setup(dir, fifo); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			// Let a git blocked on the FIFO go when the test ends.
			t.Cleanup(func() {
				for range 20 {
					if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
						f.Close()
					}
					time.Sleep(50 * time.Millisecond)
				}
			})
			t.Chdir(dir)
			var b strings.Builder
			o := &release.Out{W: &b, E: &b}
			done := make(chan struct{})
			go func() { defer close(done); doctor{o: o}.project() }()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Fatalf("%s made a FIFO: doctor's project section did not return in 15s (the refusal sends the owner here)", c.name)
			}
			if real := filepath.Join(evalDir(t, dir), c.fifo); !strings.Contains(b.String(), real) {
				t.Errorf("%s made a FIFO: doctor does not name %s:\n%s", c.name, real, b.String())
			}
		})
	}
}
