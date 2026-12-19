//go:build unix

package settings

import "syscall"

const setupReadFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
