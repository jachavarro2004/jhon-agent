//go:build unix

package execution

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/suitepriority"
)

// slowWorktreeGit puts a git on PATH whose `worktree list` writes nothing
// and waits 30 s, as a list whose rest is still being written, while every
// other git is the real one.
func slowWorktreeGit(t *testing.T) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not on PATH")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" worktree \"*) exec sleep 30;; esac\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// P41 (S1, S4): every git Jhon starts to read is forked with the
// parent-death signal (dieWithJhon, project.ReadGitCmd), and the kernel sends
// it when the THREAD that forked the read ends, which suitepriority's does
// on purpose (P33, #215). The constructors return a command that keeps its
// caller on its OS thread from Start until Wait returns, so a caller outside
// package project is not killed with that thread: here the worktree-list read
// of testmon_share.go (worktreeTops), as its records' readers were (L5).
// A read killed with its thread records no stall; one that reaches its
// deadline records it (GitStalls).
func TestAWorktreeListIsNotKilledWithTheThreadThatForkedIt(t *testing.T) {
	const reads, suites = 40, 200
	slowWorktreeGit(t)
	t.Setenv(project.GitReadTimeEnv, "500")
	dirs := make([]string, reads)
	for i := range dirs {
		dir := tempDir(t)
		gitT(t, dir, "init", "-q")
		gitT(t, dir, "commit", "-q", "--allow-empty", "-m", "x")
		dirs[i] = dir
	}
	before := len(project.GitStalls())
	finished := make(chan struct{})
	close(finished)
	policy := new(suitepriority.Policy)
	var reading, started sync.WaitGroup
	for _, dir := range dirs {
		reading.Add(1)
		go func() {
			defer reading.Done()
			worktreeTops(dir)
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
	reading.Wait()
	started.Wait()
	if got := len(project.GitStalls()) - before; got != reads {
		t.Errorf("%d of %d worktree lists reached their deadline; the other %d died with the thread that forked them", got, reads, reads-got)
	}
}
