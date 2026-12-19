//go:build !android

package release

import "syscall"

// O_PATH pins the link itself with O_NOFOLLOW.
const currentLinkFlags = 0x200000 | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
