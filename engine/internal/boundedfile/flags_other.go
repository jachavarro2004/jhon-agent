//go:build !unix

package boundedfile

import "io/fs"

// Elsewhere (Windows, where Jhon runs inside WSL) no FIFO is opened by
// path and no flag is needed; fstat still judges what was opened.
const (
	nonblock = 0
	cloexec  = 0
	nofollow = 0
)

// ownedByMe is true where there is no owner to read.
func ownedByMe(fs.FileInfo) bool { return true }

func isLoop(error) bool { return false }
func isNXIO(error) bool { return false }
