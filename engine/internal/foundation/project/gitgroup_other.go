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
// testmon record, T324).
func GroupKill(cmd *exec.Cmd) { groupKill(cmd, func() {}) }

// GroupKillRun is Run for a command groupKill or GroupKill configured:
// there is no parent-death signal here to follow the thread that forked it.
func GroupKillRun(cmd *exec.Cmd) error { return cmd.Run() }

// GroupKillOutput is Output for such a command.
func GroupKillOutput(cmd *exec.Cmd) ([]byte, error) { return cmd.Output() }

// EndGitReads does nothing where there is no /proc to list them.
func EndGitReads() {}
