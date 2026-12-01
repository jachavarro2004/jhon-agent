package boundedfile

import (
	"errors"
	"io/fs"
	"os"
)

// Writing where a sandboxed command can write (T301, L149 A1): a planted
// link at the path must not make Jhon, outside the sandbox, replace or
// create a file elsewhere, nor a FIFO hold it. WriteFile and WriteNew open
// with O_NOFOLLOW (a link as the file itself is refused) and O_NONBLOCK, and
// judge what they opened by fstat before they change it. The folders above
// the file are followed: keep a file whose folder a sandboxed command can
// replace out of such folders (Jhon's state folder is read-only to it).

// WriteFile is os.WriteFile for a file a sandboxed command may have
// replaced: the file is truncated and written only when what was opened is
// a regular file of this user's; a link, a FIFO, a device, a folder or
// another user's file is an *Error naming it, and is left as it was.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|nofollow|nonblock|cloexec, perm)
	if err != nil {
		return writeOpenError(path, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return cannot(path, "a file whose kind cannot be read", err, -1)
	}
	if what := kind(fi.Mode()); what != "" {
		return &Error{Path: path, What: what, Limit: -1}
	}
	if !ownedByMe(fi) {
		return &Error{Path: path, What: "a file of another user", Limit: -1}
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Close()
}

// WriteNew creates the file at path and writes data: anything already
// there, a link included (dangling or not), is left as it was and is an
// error (errors.Is fs.ErrExist).
func WriteNew(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|nofollow|nonblock|cloexec, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// writeOpenError is the error of WriteFile's open: a link as the file is an
// *Error, as is a socket or a FIFO with no reader.
func writeOpenError(path string, err error) error {
	if isLoop(err) {
		return &Error{Path: path, What: "a symbolic link", Limit: -1}
	}
	if isNXIO(err) {
		return &Error{Path: path, What: "a socket or a FIFO", Limit: -1}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return cannot(path, "a file that cannot be opened", err, -1)
}

// Append appends data to the file at path, creating it with perm when
// there is none, as one write under O_APPEND: only when what was opened is
// a regular file of this user's. A link as the file, a FIFO (with a reader
// or none), a socket, a device, a folder or another user's file is an
// *Error naming it, is left as it was, and is never waited on (T275: a
// hook's telemetry record).
func Append(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND|nofollow|nonblock|cloexec, perm)
	if err != nil {
		return writeOpenError(path, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return cannot(path, "a file whose kind cannot be read", err, -1)
	}
	if what := kind(fi.Mode()); what != "" {
		return &Error{Path: path, What: what, Limit: -1}
	}
	if !ownedByMe(fi) {
		return &Error{Path: path, What: "a file of another user", Limit: -1}
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Close()
}
