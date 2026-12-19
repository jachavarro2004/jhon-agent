package release

import "syscall"

const currentLinkFlags = syscall.O_SYMLINK | syscall.O_NONBLOCK
