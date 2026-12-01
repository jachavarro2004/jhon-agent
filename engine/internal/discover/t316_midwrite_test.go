package discover

// T316, the third look's B1: a signal that arrives while the tree is still
// being written leaves nothing of it. The child writes a base of several
// thousand files and signals itself when it has written entry K, then goes
// on writing as a writer the signal did not stop would; the folder must be
// gone and the child ended by the signal, for SIGHUP, SIGINT and SIGTERM.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestT316ASignalMidWriteLeavesNothing(t *testing.T) {
	if os.Getenv("JHON_T316_MIDWRITE") != "" {
		return
	}
	files := map[string]string{}
	for d := range 60 {
		for f := range 60 {
			files[fmt.Sprintf("d%02d/s/f%02d.md", d, f)] = "x\n"
		}
	}
	root, commit := committedRepo(t, files, nil)
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		for _, k := range []int{0, 900, 2700} {
			t.Run(fmt.Sprintf("%v at entry %d", sig, k), func(t *testing.T) {
				if signal.Ignored(sig) {
					t.Skipf("%v is ignored here, so the child would inherit it ignored", sig)
				}
				tmp := t.TempDir()
				c := exec.Command(os.Args[0], "-test.run=^TestT316MidWriteChild$")
				c.Env = append(os.Environ(), "JHON_T316_MIDWRITE="+root+"|"+commit+"|"+strconv.Itoa(int(sig))+"|"+strconv.Itoa(k), "TMPDIR="+tmp)
				out, err := c.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != sig {
					t.Errorf("the child was not ended by %v: %v\n%s", sig, err, out)
				}
				left, _ := filepath.Glob(filepath.Join(tmp, commitPrefix+"*"))
				for _, l := range left {
					n := 0
					filepath.WalkDir(l, func(string, os.DirEntry, error) error { n++; return nil })
					t.Errorf("left behind: %s (%d entries)", l, n)
				}
			})
		}
	}
}

// TestT316MidWriteChild is the child of TestT316ASignalMidWriteLeavesNothing.
func TestT316MidWriteChild(t *testing.T) {
	arg := os.Getenv("JHON_T316_MIDWRITE")
	if arg == "" {
		t.Skip("run by TestT316ASignalMidWriteLeavesNothing")
	}
	f := strings.Split(arg, "|")
	sig, _ := strconv.Atoi(f[2])
	k, _ := strconv.Atoi(f[3])
	onEntry = func(i int) {
		switch {
		case i == k:
			_ = syscall.Kill(os.Getpid(), syscall.Signal(sig))
		case i > k:
			// Writing on, as a writer the signal did not stop would.
			time.Sleep(20 * time.Microsecond)
		}
	}
	_, _ = ProjectsAtCommit(f[0], f[1])
	// The signal ends the process; reaching here at all is the failure the
	// parent sees as the wrong exit.
	time.Sleep(10 * time.Second)
}
