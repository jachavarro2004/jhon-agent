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

// EndGitReads does nothing where there is no /proc to list them.
func EndGitReads() {}
