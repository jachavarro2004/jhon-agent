// Package boundedfile reads a file a sandboxed command may have written or
// replaced, outside the sandbox, without blocking and within a limit (T301,
// odd/tasks/phase2-guards.md L133), and writes one there without following
// a link (write.go, L149 A1): the file is opened without blocking (a
// FIFO opens at once and is never read), judged by fstat on what was opened
// (only a regular file within the limit is read; a FIFO, a device, a
// directory or a socket is not), and read through the limit, so a file
// that grew after its fstat is refused too. NoFollow refuses a link as the
// file itself, where following one is not needed.
//
// It is a leaf and Jhon's one bounded reader (T309): guard, project,
// settings, workspace, ldd and the sandbox read through it (the sandbox's
// boundedread.go is a thin call that words its answers as the bridge
// always has), and limits.go is the table of every caller's limit.
package boundedfile

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// Error is why a file was not read: what it is ("a FIFO", "a directory",
// "a device", "a socket", "a symbolic link", "a file of more than 64 KiB",
// "a file that cannot be read (…)"), naming the file.
type Error struct {
	Path, What string
	Limit      int64
	// Cause is the system's error when the file could not be opened,
	// judged or read (What then ends in its text, without the path); nil
	// when what was opened was judged and refused.
	Cause error
	// Over is whether the file was refused for holding more than Limit.
	Over bool
}

func (e *Error) Error() string {
	text := e.Path + " is " + e.What + ", which Jhon does not read: only a regular file"
	if e.Limit >= 0 {
		text += " of at most " + size(e.Limit)
	}
	if e.What == "a symbolic link" {
		// L149 A4: what to do about it.
		to := ""
		if target, err := os.Readlink(e.Path); err == nil {
			to = " (it points to " + target + ")"
		}
		text += "; fix: put the file itself at " + e.Path + " in place of the link" + to
	}
	return text
}

// Is makes errors.Is(err, ErrNotRead) true for every Error.
func (e *Error) Is(target error) bool { return target == ErrNotRead }

// ErrNotRead is what every Error is.
var ErrNotRead = errors.New("a file Jhon does not read")

// ReadFile is Read with FileLimit: os.ReadFile for a file of the project,
// which a sandboxed command may have made a FIFO or a link to a device.
func ReadFile(path string) ([]byte, error) { return Read(path, FileLimit) }

// Options of Read.
type Options int

// NoFollow refuses a symbolic link as the file itself; the folders above
// it may still be links.
const NoFollow Options = 1

// Read is the content of the regular file at path, of at most limit bytes.
// A file that is not there gives the open's error (errors.Is
// fs.ErrNotExist); any other that is not read an *Error naming path.
func Read(path string, limit int64, opts ...Options) ([]byte, error) {
	data, _, err := read(path, limit, opts, false)
	return data, err
}

// ReadReal is Read that also gives the path of the file it opened, every
// link resolved (File.Real), once it was opened: for a reader that judges
// where a link led (the sandbox's note, which never reads a credentials
// file).
func ReadReal(path string, limit int64, opts ...Options) (data []byte, real string, err error) {
	return read(path, limit, opts, true)
}

// read is Read, with the real path of what it opened when real is set.
func read(path string, limit int64, opts []Options, real bool) ([]byte, string, error) {
	f, _, err := open(path, limit, opts)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	at := ""
	if real {
		// With the real path a negative limit admits no file, as OpenWithin.
		if limit < 0 {
			return nil, "", over(path, limit)
		}
		at = realOf(f, path)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, at, cannot(path, "a file that cannot be read", err, limit)
	}
	if int64(len(data)) > limit {
		return nil, at, over(path, limit)
	}
	return data, at, nil
}

// File is a regular file OpenWithin opened: Real is the path of the file
// opened, every link resolved, and Size its size when it was judged.
type File struct {
	*os.File
	Real string
	Size int64
}

// OpenWithin opens the regular file at path for reading, when it holds at
// most limit bytes, as Read judges it: for a file read in part or as lines.
// The caller closes it, and reads it within limit (a file may grow after it
// was judged); the errors are Read's.
func OpenWithin(path string, limit int64, opts ...Options) (*File, error) {
	// A negative limit admits no file: only Open reads without one.
	f, fi, err := open(path, max(limit, -1), opts)
	if err != nil {
		return nil, err
	}
	if limit < 0 {
		f.Close()
		return nil, over(path, limit)
	}
	return &File{File: f, Real: realOf(f, path), Size: fi.Size()}, nil
}

// Open opens the regular file at path for reading, of any size, as Read
// does: for a file read as a stream (a session's transcript). The caller
// closes it; the errors are Read's.
func Open(path string, opts ...Options) (*os.File, error) {
	f, _, err := open(path, -1, opts)
	return f, err
}

// open opens path without blocking and judges what it opened: a regular
// file of at most limit bytes, else an *Error; limit -1 is none.
func open(path string, limit int64, opts []Options) (*os.File, fs.FileInfo, error) {
	flags := os.O_RDONLY | nonblock | cloexec
	follow := true
	for _, o := range opts {
		if o == NoFollow {
			flags |= nofollow
			follow = false
		}
	}
	f, err := os.OpenFile(path, flags, 0)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
			return nil, nil, err
		case !follow && errors.Is(err, syscall.ELOOP):
			return nil, nil, &Error{Path: path, What: "a symbolic link", Limit: limit}
		case errors.Is(err, syscall.ENXIO):
			// A socket, or a FIFO with no writer where opening one fails.
			return nil, nil, &Error{Path: path, What: "a socket or a FIFO", Limit: limit}
		}
		return nil, nil, cannot(path, "a file that cannot be opened", err, limit)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, cannot(path, "a file whose kind cannot be read", err, limit)
	}
	if what := kind(fi.Mode()); what != "" {
		f.Close()
		return nil, nil, &Error{Path: path, What: what, Limit: limit}
	}
	if limit >= 0 && fi.Size() > limit {
		f.Close()
		return nil, nil, over(path, limit)
	}
	return f, fi, nil
}

// cannot is the *Error of a file that could not be opened, judged or read
// (doing, "a file that cannot be read"), for cause.
func cannot(path, doing string, cause error, limit int64) *Error {
	return &Error{Path: path, What: doing + " (" + errText(cause) + ")", Limit: limit, Cause: cause}
}

// over is the *Error of a file of more than limit bytes.
func over(path string, limit int64) *Error {
	return &Error{Path: path, What: "a file of more than " + size(limit), Limit: limit, Over: true}
}

// realOf is the path of the file f opened, through /proc/self/fd where
// there is one, else p with its links resolved, else p.
func realOf(f *os.File, p string) string {
	if real, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd()))); err == nil && filepath.IsAbs(real) {
		return real
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

// kind is what a file of mode m is when it is not a regular file; "" for
// one.
func kind(m fs.FileMode) string {
	switch {
	case m.IsRegular():
		return ""
	case m&fs.ModeNamedPipe != 0:
		return "a FIFO"
	case m.IsDir():
		return "a directory"
	case m&fs.ModeSocket != 0:
		return "a socket"
	case m&fs.ModeDevice != 0:
		return "a device"
	case m&fs.ModeSymlink != 0:
		return "a symbolic link"
	}
	return "no regular file"
}

// size is limit in the unit it is a whole number of.
func size(limit int64) string {
	switch {
	case limit >= 1<<20 && limit%(1<<20) == 0:
		return strconv.FormatInt(limit>>20, 10) + " MiB"
	case limit >= 1<<10 && limit%(1<<10) == 0:
		return strconv.FormatInt(limit>>10, 10) + " KiB"
	}
	return strconv.FormatInt(limit, 10) + " bytes"
}

// errText is err's text without the path the *PathError repeats.
func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
