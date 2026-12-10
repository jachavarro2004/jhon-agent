//go:build unix

package vcs

import (
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/suitepriority"
)

// P41 (S2, S4): TreeDiffEach (vcs.go) streams a git's output between Start
// and Wait, and the kernel sends the child the parent-death signal when the
// THREAD that forked it ends, which suitepriority's does on purpose (P33,
// #215). The command keeps this goroutine on its OS thread for the whole
// read, so a git still writing when its deadline comes reaches that deadline
// instead of dying with the thread: its stall is recorded (GitStalls).
func TestTreeDiffEachKeepsItsThreadUntilGitIsReaped(t *testing.T) {
	const suites = 200
	root := repo(t, true)
	slowDiffGit(t)
	t.Setenv(project.GitReadTimeEnv, "300")
	stalls := len(project.GitStalls())
	done := make(chan bool, 1)
	go func() { done <- TreeDiffEach(root, "a", "b", func(string) bool { return true }) }()
	finished := make(chan struct{})
	close(finished)
	policy := new(suitepriority.Policy)
	var started sync.WaitGroup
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
	ok := <-done
	started.Wait()
	after := project.GitStalls()
	if ok {
		t.Error("ok = true for a git cut at its deadline")
	}
	if len(after) != stalls+1 || !strings.Contains(after[stalls], "diff") {
		t.Errorf("stalls = %q; want the diff's recorded, not lost with the thread that forked git", after[stalls:])
	}
}
