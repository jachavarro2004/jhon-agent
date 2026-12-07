//go:build !windows

package guardreplay

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// dieSignals end the comparison and then the sync (F2, F3).
var dieSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}

// group runs c in a process group of its own, which its end kills whole:
// a guard's git or shell does not outlive the comparison.
func group(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { killGroup(c.Process.Pid); return nil }
}

func killGroup(pid int) { _ = syscall.Kill(-pid, syscall.SIGKILL) }

// gone is whether no process of the group is left.
func gone(pid int) bool { return errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH) }

// raise dies by s: its default action, sent to this process; it never
// returns (exit 128+s if the signal has not landed in 2 s).
func raise(s os.Signal) {
	n, _ := s.(syscall.Signal)
	signal.Reset(s)
	_ = syscall.Kill(os.Getpid(), n)
	time.Sleep(2 * time.Second)
	os.Exit(128 + int(n))
}
