package execution

import (
	"os/exec"
	"runtime"
	"syscall"
)

// runWithParentDeath gives cmd its own session and SIGTERM when this
// process dies (a SIGKILL, a job's stop): the kernel sends it when the
// thread that started cmd ends, so the calling goroutine stays on that
// thread until it calls runtime.UnlockOSThread, once cmd has ended.
func runWithParentDeath(cmd *exec.Cmd) {
	runtime.LockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGTERM}
}
