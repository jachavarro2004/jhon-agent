//go:build unix && !linux

package project

import "syscall"

// dieWithJhon does nothing where the kernel has no parent-death signal.
func dieWithJhon(*syscall.SysProcAttr) {}
