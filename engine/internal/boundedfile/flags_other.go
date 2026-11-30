//go:build !unix

package boundedfile

// Elsewhere (Windows, where Jhon runs inside WSL) no FIFO is opened by
// path and no flag is needed; fstat still judges what was opened.
const (
	nonblock = 0
	cloexec  = 0
	nofollow = 0
)
