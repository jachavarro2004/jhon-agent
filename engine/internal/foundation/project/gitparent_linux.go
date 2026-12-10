package project

import "syscall"

// dieWithJhon has the kernel kill git when the jhon that started it dies
// (PR_SET_PDEATHSIG): a jhon killed before a git read's deadline (a status
// bar's timeout, the watchdog's exit racing a new read) leaves no blocked
// git behind. The signal follows the THREAD that started git, and Go ends a
// thread as soon as the goroutine locked to it returns, which
// suitepriority's does on purpose (P33, #215): a command so started runs on
// its thread from Start until Wait returns (GroupKillRun, GroupKillOutput),
// or its child dies with that thread (T0). A git killed so reads as failed.
func dieWithJhon(a *syscall.SysProcAttr) { a.Pdeathsig = syscall.SIGKILL }
