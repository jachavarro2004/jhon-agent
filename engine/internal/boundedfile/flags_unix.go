//go:build unix

package boundedfile

import "syscall"

const (
	nonblock = syscall.O_NONBLOCK
	cloexec  = syscall.O_CLOEXEC
	nofollow = syscall.O_NOFOLLOW
)
