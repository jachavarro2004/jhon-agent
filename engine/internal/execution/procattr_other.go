//go:build !linux

package execution

import (
	"os/exec"
	"runtime"
	"syscall"
)

// runWithParentDeath gives cmd its own session; there is no parent-death
// signal outside Linux.
func runWithParentDeath(cmd *exec.Cmd) {
	runtime.LockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
