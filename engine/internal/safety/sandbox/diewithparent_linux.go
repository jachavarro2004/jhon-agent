package sandbox

import (
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

// DieWithParent makes cmd's process end with SIGKILL when the thread that
// starts it ends (T250, L43f): a jhon that supervises a line outside the
// sandbox and is killed (SIGKILL, which it cannot forward) leaves no
// program of the line running once its record in the registry is gone, as
// --die-with-parent does for bubblewrap. The caller starts and waits for
// cmd on one locked OS thread (runtime.LockOSThread), so no other goroutine
// ends that thread while the program runs. A program the line's shell
// starts in turn (not exec'd) is not reached: the kernel signals the child
// only.
func DieWithParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}

// EndWithParent makes this process end with SIGKILL when the process that
// started it ends, killed or not (T273): `jhon sandbox run` then ends with
// the pi child or the shell that runs it, and bubblewrap's
// --die-with-parent and PID namespace end every program of the line with
// it, so a sub-agent stopped mid-command leaves nothing running. The
// signal is tied to the calling thread, so the calling goroutine stays on
// it from here on (runtime.LockOSThread, never undone). A parent that
// ended before the signal was set is seen by the parent's pid changing,
// and this process ends at once.
func EndWithParent() {
	parent := os.Getppid()
	runtime.LockOSThread()
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_PDEATHSIG, uintptr(syscall.SIGKILL), 0); errno != 0 {
		return
	}
	if os.Getppid() != parent {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	}
}
