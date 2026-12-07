//go:build unix

package boundedfile

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

const (
	nonblock = syscall.O_NONBLOCK
	cloexec  = syscall.O_CLOEXEC
	nofollow = syscall.O_NOFOLLOW
)

// ownedByMe is whether fi is a file of this process's user.
func ownedByMe(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

func isLoop(err error) bool { return errors.Is(err, syscall.ELOOP) }
func isNXIO(err error) bool { return errors.Is(err, syscall.ENXIO) }
