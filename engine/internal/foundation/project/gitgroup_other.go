//go:build !unix

package project

import "os/exec"

// groupKill kills the process when its context ends first, and calls
// stalled; there is no process group to end here.
func groupKill(cmd *exec.Cmd, stalled func()) {
	cmd.Cancel = func() error {
		stalled()
		return cmd.Process.Kill()
	}
}

// GroupKill is groupKill for a process that is no git read: its whole
// group is killed when its context ends first (the python3 that reads a
// testmon record, T324), and the caller runs it on the thread that forked it
// (PinnedCmd.Run).
func GroupKill(cmd *exec.Cmd) *PinnedCmd {
	groupKill(cmd, func() {})
	return pinnedCmd(cmd)
}

// EndGitReads does nothing where there is no /proc to list them.
func EndGitReads() {}
