//go:build unix

package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/suitepriority"
)

// T0 (L5): a git read groupKill started gets the parent-death signal
// (dieWithJhon), which the kernel sends when the THREAD that forked it ends,
// and Go ends a thread as soon as the goroutine locked to it returns, which
// suitepriority.startLowered does on purpose (P33, #215). A read through this
// package is held on its OS thread from Start until Wait returns, so each one
// reaches its own deadline instead of dying with the thread that forked it
// ("signal: killed", L5).
func TestAGitReadIsNotKilledWithTheThreadThatForkedIt(t *testing.T) {
	const reads, suites = 40, 200
	t.Setenv(GitReadTimeEnv, "500")
	// A read of a FIFO where HEAD lies waits for its deadline: its child is
	// alive, as the record readers of L5 were, while the suites' threads are
	// retired.
	dirs := make([]string, reads)
	for i := range dirs {
		dir := t.TempDir()
		git(t, dir, "init", "-q")
		git(t, dir, "commit", "-q", "--allow-empty", "-m", "x")
		if err := os.Rename(filepath.Join(dir, ".git", "HEAD"), filepath.Join(dir, ".git", "HEAD.real")); err != nil {
			t.Fatal(err)
		}
		plant(t, filepath.Join(dir, ".git", "HEAD"), "fifo", 0, "")
		dirs[i] = dir
	}
	before := len(GitStalls())
	finished := make(chan struct{})
	close(finished)
	policy := new(suitepriority.Policy)
	var readers, started sync.WaitGroup
	for _, dir := range dirs {
		readers.Add(1)
		go func() {
			defer readers.Done()
			if _, ok := ReadGit(dir, "rev-parse", "HEAD"); ok {
				t.Errorf("a read of a FIFO HEAD answered")
			}
		}()
	}
	for range suites {
		started.Add(1)
		go func() {
			defer started.Done()
			cmd := exec.Command("true")
			if policy.Start(cmd, finished) == nil {
				_ = cmd.Wait()
			}
		}()
	}
	readers.Wait()
	started.Wait()
	if got := len(GitStalls()) - before; got != reads {
		t.Errorf("%d of %d reads reached their deadline; the rest were killed with the thread that forked them", got, reads)
	}
}
