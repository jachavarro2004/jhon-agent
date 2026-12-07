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
// No NoFollow is passed anywhere here: the only reader that must not reach
// a file through a link is the note's, which must never read a credentials
// file, and it judges the real path of the file it opened (Real), so a
// link swapped after its checks still lands on that judgement.
//
// The reading is boundedfile's, Jhon's one bounded reader (T309); this file
// only words its answers as the bridge always has: present and a problem
// ("a FIFO", "a file of more than 1024 KiB", "a file that cannot be opened
// (open <path>: …)") in place of boundedfile's *Error.

import (
	"errors"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// boundedFile is a file a script names, opened (openBounded): Real is the
// path of the file opened, every link resolved.
type boundedFile = boundedfile.File

// openBounded opens the file at p for reading without blocking, when it is
// a regular file of at most limit bytes. present is false when there is no
// file at p; problem says what it is otherwise ("a FIFO", "a directory",
// "more than 1024 KiB", …) when it may not be read. The caller closes f.
func openBounded(p string, limit int64) (f *boundedFile, present bool, problem string) {
	f, err := boundedfile.OpenWithin(p, limit)
	if err != nil {
		present, problem = problemOf(err, limit)
		return nil, present, problem
	}
	return f, true, ""
}

// readBounded is the text of the file at p (openBounded), read through
// io.LimitReader(limit+1): a file that grew past the limit after its fstat
// is refused too.
func readBounded(p string, limit int64) (data []byte, real string, present bool, problem string) {
	data, real, err := boundedfile.ReadReal(p, limit)
	if err != nil {
		present, problem = problemOf(err, limit)
		return nil, real, present, problem
	}
	return data, real, true, ""
}

// problemOf is boundedfile's err as the bridge words it: present is false
// when there is no file at p; problem names the limit in whole KiB and the
// system's error with its path.
func problemOf(err error, limit int64) (present bool, problem string) {
	var e *boundedfile.Error
	if !errors.As(err, &e) {
		return false, ""
	}
	switch {
	case e.Over:
		return true, "a file of more than " + strconv.FormatInt(limit>>10, 10) + " KiB"
	case e.Cause != nil:
		doing, _, _ := strings.Cut(e.What, " (")
		return true, doing + " (" + e.Cause.Error() + ")"
	}
	return true, e.What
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

// configLimit is the most a configuration file a call depends on may hold
// for the bridge to read it (cdk.json, .cdk.json, samconfig, the owner's
// AWS config and credentials file).
const configLimit = boundedfile.ConfigLimit

// unreadableConfigProblem is why a call is refused when a configuration
// file it depends on, named as file, is there and is not one the bridge
// reads (openBounded's what), with the fix.
func unreadableConfigProblem(tool, file, p, what string) string {
	return "its " + file + " (" + p + ") is " + what + ", which the bridge does not read (only a regular file of at most " + strconv.Itoa(configLimit>>10) + " KiB), so it cannot tell what that file names, and it hands no credentials beside it; fix: make " + file + " a regular file, or run that " + tool + " line alone, on a line of its own, where the owner sees it"
}
