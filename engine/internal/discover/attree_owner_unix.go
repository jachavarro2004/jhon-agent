//go:build unix

package discover

import (
	"os"
	"syscall"
)

// ownedByMe is whether fi, a folder's, is this user's.
func ownedByMe(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
