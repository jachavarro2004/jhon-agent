package suitepriority

import (
	"os/exec"
	"runtime"
	"syscall"
)

// Linux niceness is per thread and inherited across fork/exec. The dedicated
// thread exits locked, so the runtime retires it instead of scheduling other
// work at the suite's priority. No executable or argument is substituted.
func startLowered(cmd *exec.Cmd, finished <-chan struct{}) error {
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		raw, err := syscall.Getpriority(syscall.PRIO_PROCESS, 0) // Linux returns 20 - niceness
		if err == nil {
			err = syscall.Setpriority(syscall.PRIO_PROCESS, 0, min(19, 20-raw+10))
		}
		if err == nil {
			err = cmd.Start()
		}
		started <- err
		if err == nil {
			<-finished
		}
	}()
	return <-started
}
