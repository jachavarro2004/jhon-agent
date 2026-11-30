package sandbox

// Reading, outside the sandbox, a file a script names or can replace (T286
// S4, L117 blocker 3): a cdk.json, a .cdk.json, a samconfig, the file sam's
// --config-file names, a script or a package.json the note reads, the
// owner's AWS config and shared credentials file (whose path a relative
// AWS_CONFIG_FILE puts in the run's folder). One helper for all of them:
// the file is opened without blocking (a FIFO opens at once), judged by
// fstat on what was opened (a regular file within the limit; a FIFO, a
// device, a directory or a socket is not read at all), and read through a
// limit, so no such file holds up `jhon sandbox run` or its bridge, or
// makes them read more than the limit.
//
// Links are followed: cdk, sam, the shells and the AWS CLI follow them, so
// what they would read is what the link leads to, and fstat judges that.
// No O_NOFOLLOW is set anywhere here: the only reader that must not reach a
// file through a link is the note's, which must never read a credentials
// file, and it judges the real path of the file it opened (realOf), so a
// link swapped after its checks still lands on that judgement.

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// boundedFile is a file a script names, opened (openBounded): Real is the
// path of the file opened, every link resolved.
type boundedFile struct {
	*os.File
	Real string
	Size int64
}

// openBounded opens the file at p for reading without blocking, when it is
// a regular file of at most limit bytes. present is false when there is no
// file at p; problem says what it is otherwise ("a FIFO", "a directory",
// "more than 1024 KiB", …) when it may not be read. The caller closes f.
func openBounded(p string, limit int64) (f *boundedFile, present bool, problem string) {
	file, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, false, ""
		}
		if errors.Is(err, syscall.ENXIO) {
			// A socket, or a FIFO with no writer on some systems.
			return nil, true, "a socket or a FIFO"
		}
		return nil, true, "a file that cannot be opened (" + err.Error() + ")"
	}
	fi, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, true, "a file whose kind cannot be read (" + err.Error() + ")"
	}
	why := ""
	switch m := fi.Mode(); {
	case m.IsRegular():
		if fi.Size() > limit {
			why = "a file of more than " + strconv.FormatInt(limit>>10, 10) + " KiB"
		}
	case m&os.ModeNamedPipe != 0:
		why = "a FIFO"
	case m.IsDir():
		why = "a directory"
	case m&os.ModeSocket != 0:
		why = "a socket"
	case m&os.ModeDevice != 0:
		why = "a device"
	default:
		why = "no regular file"
	}
	if why != "" {
		file.Close()
		return nil, true, why
	}
	return &boundedFile{File: file, Real: realOf(file, p), Size: fi.Size()}, true, ""
}

// readBounded is the text of the file at p (openBounded), read through
// io.LimitReader(limit+1): a file that grew past the limit after its fstat
// is refused too.
func readBounded(p string, limit int64) (data []byte, real string, present bool, problem string) {
	f, present, problem := openBounded(p, limit)
	if f == nil {
		return nil, "", present, problem
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, f.Real, true, "a file that cannot be read (" + err.Error() + ")"
	}
	if int64(len(data)) > limit {
		return nil, f.Real, true, "a file of more than " + strconv.FormatInt(limit>>10, 10) + " KiB"
	}
	return data, f.Real, true, ""
}

// ReadBounded is readBounded for a reader outside this package (T286 S5):
// the text of the file at p, read without blocking and within limit;
// present is false when there is no file at p, and problem says what it is
// when it is no regular file of at most limit bytes (a FIFO, a device, a
// directory, a socket, a larger file).
func ReadBounded(p string, limit int64) (data []byte, present bool, problem string) {
	data, _, present, problem = readBounded(p, limit)
	return data, present, problem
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

// configLimit is the most a configuration file a call depends on may hold
// for the bridge to read it (cdk.json, .cdk.json, samconfig, the owner's
// AWS config and credentials file).
const configLimit = 1 << 20

// unreadableConfigProblem is why a call is refused when a configuration
// file it depends on, named as file, is there and is not one the bridge
// reads (openBounded's what), with the fix.
func unreadableConfigProblem(tool, file, p, what string) string {
	return "its " + file + " (" + p + ") is " + what + ", which the bridge does not read (only a regular file of at most " + strconv.Itoa(configLimit>>10) + " KiB), so it cannot tell what that file names, and it hands no credentials beside it; fix: make " + file + " a regular file, or run that " + tool + " line alone, on a line of its own, where the owner sees it"
}
