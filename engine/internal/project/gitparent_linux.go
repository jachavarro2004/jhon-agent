package project

import "syscall"

// dieWithJhon has the kernel kill git when the jhon that started it dies
// (PR_SET_PDEATHSIG): a jhon killed before a git read's deadline (a status
// bar's timeout, the watchdog's exit racing a new read) leaves no blocked
// git behind. The signal follows the thread that started git; Go ends a
// thread only when a goroutine locked to it returns, which no git reader
// does, and a git killed so reads as failed.
func dieWithJhon(a *syscall.SysProcAttr) { a.Pdeathsig = syscall.SIGKILL }
