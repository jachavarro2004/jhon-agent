//go:build unix

package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// groupKill starts cmd in a process group of its own and, when its context
// ends first, calls stalled and kills the whole group: what git started
// for the read ends with it.
func groupKill(cmd *exec.Cmd, stalled func()) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	dieWithJhon(cmd.SysProcAttr)
	cmd.Cancel = func() error {
		stalled()
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// GroupKill is groupKill for a process that is no git read: its whole
// group is killed when its context ends first (the python3 that reads a
// testmon record, T324), and the caller runs it on the thread that forked
// it (PinnedCmd.Run).
func GroupKill(cmd *exec.Cmd) *PinnedCmd {
	groupKill(cmd, func() {})
	return pinnedCmd(cmd)
}

// EndGitReads kills, with its process group, every git this process
// started that is still running (L156's sweep: a hook that answered while
// a goroutine's git waited on a FIFO left that git behind, as its deadline
// dies with the process). Called as a jhon invocation ends.
func EndGitReads() {
	self := strconv.Itoa(os.Getpid())
	tasks, _ := filepath.Glob(filepath.Join("/proc", self, "task", "*", "children"))
	for _, t := range tasks {
		b, err := os.ReadFile(t)
		if err != nil {
			continue
		}
		for _, child := range strings.Fields(string(b)) {
			comm, _ := os.ReadFile(filepath.Join("/proc", child, "comm"))
			pid, err := strconv.Atoi(child)
			if err != nil || pid <= 1 || strings.TrimSpace(string(comm)) != "git" {
				continue
			}
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}
