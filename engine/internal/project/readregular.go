package project

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// ErrNotRegular is ReadRegular's error for a path that is no regular file
// (a FIFO, a socket, a device, a folder), and ErrTooLarge for one past the
// limit.
var (
	ErrNotRegular = errors.New("not a regular file")
	ErrTooLarge   = errors.New("larger than its limit")
)

// ReadLimit is the limit of ReadRegular for a file of the project Jhon
// reads whole (a record, a tasks file, a script): far above any real one.
const ReadLimit = 64 << 20

// ReadRegular is os.ReadFile for a file a sandboxed command may have
// planted where Jhon's hooks read (T305, A2 of odd/tasks/phase2-guards.md
// L178): only a regular file, links followed, of at most limit bytes, and
// a read that never waits. A FIFO, a device (a link to /dev/zero) or a
// folder is ErrNotRegular, a longer file ErrTooLarge, at once: on 0.4.1 a
// FIFO held the hook forever and /dev/zero ate memory until the hook was
// killed. A missing file is os.ErrNotExist, as before.
func ReadRegular(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", path, ErrNotRegular)
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s: %w (%d bytes)", path, ErrTooLarge, limit)
	}
	return b, nil
}
