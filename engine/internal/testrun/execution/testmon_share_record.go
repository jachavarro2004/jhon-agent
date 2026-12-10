package execution

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// recordTimeout bounds a python3 that reads or merges a record (T312):
// what Jhon judged before it is a regular file, but a sandboxed command can
// put a FIFO in its place between that judgement and sqlite's open of the
// name, which would make it wait for ever. A test shortens it.
var recordTimeout = 2 * time.Minute

// PythonFor is the python3 that may read or merge, outside the sandbox, the
// records of the projects whose top levels are tops: "" when none may
// (T324). The composition root sets it to the first on PATH outside every
// folder the sandbox of any of them, or of the folder Jhon started in, may
// write (L364: a run with --root from elsewhere, a member's run with
// --repo). A test of this package runs the one on PATH.
var PythonFor = func(tops []string) string { return "python3" }

// The top levels of the projects whose records this process named
// (TestmonPath), and the python3 found for each set of them (python).
var (
	pythonMu    sync.Mutex
	pythonTops  []string
	pythonFound = map[string]string{}
)

// readsOf notes that this process reads the records of the project whose
// top level is top: every record path is named from its top level first
// (TestmonPath), so no record is read before its project's folders are
// refused to python3.
func readsOf(top string) {
	pythonMu.Lock()
	defer pythonMu.Unlock()
	if !slices.Contains(pythonTops, top) {
		pythonTops = append(pythonTops, top)
	}
}

// python is PythonFor of the projects this process reads records of, found
// once for each set of them.
func python() string {
	pythonMu.Lock()
	defer pythonMu.Unlock()
	key := strings.Join(pythonTops, "\x00")
	p, ok := pythonFound[key]
	if !ok {
		p = PythonFor(slices.Clone(pythonTops))
		pythonFound[key] = p
	}
	return p
}

// errOutputOver is a python3 child's output past
// boundedfile.RecordOutputLimit: none is read.
var errOutputOver = errors.New("python3's output is over its limit")

// fileLimit starts every record script (T324): no file the child writes
// (a run's copy, sqlite's temporary files) grows past
// boundedfile.TestmonRecordLimit. A write past it fails (CPython ignores
// SIGXFSZ), and so does the script.
var fileLimit = `try:
    import resource
    _limit, _hard = ` + strconv.Itoa(boundedfile.TestmonRecordLimit) + `, resource.getrlimit(resource.RLIMIT_FSIZE)[1]
    if _hard != resource.RLIM_INFINITY and _hard < _limit:
        _limit = _hard
    resource.setrlimit(resource.RLIMIT_FSIZE, (_limit, _limit))
except (ImportError, ValueError, OSError):
    pass
`

// recordPython runs python3 -I -c script with args, within recordTimeout,
// and is its standard output. The child is bounded for every script, since
// what it reads is the sandbox's to write (T324): its whole process group
// is killed at the timeout, an output past boundedfile.RecordOutputLimit
// ends it and is an error (never a part of it read), and each file it
// writes is within fileLimit's. Its temporary files are sqlite's, in Jhon's
// TMPDIR, which sqlite removes from the folder as it opens them: none
// outlives the child, killed or not, and a jhon killed meanwhile leaves
// nothing there (no folder of the call's own, L362). With no python3 Jhon
// may run (python) it fails as a missing python3 does.
func recordPython(script string, args ...string) ([]byte, error) {
	return recordPythonInput(nil, script, args...)
}

// recordPythonInput gives the same bounded child a reader (not command-line
// arguments) for its caller's bounded payload.
func recordPythonInput(input io.Reader, script string, args ...string) ([]byte, error) {
	return recordPythonFiles(input, nil, script, args...)
}

func recordPythonFiles(input io.Reader, files []*os.File, script string, args ...string) ([]byte, error) {
	python := python()
	if python == "" {
		return nil, &exec.Error{Name: "python3", Err: exec.ErrNotFound}
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, append([]string{"-I", "-c", fileLimit + script}, args...)...)
	cmd.Stdin, cmd.ExtraFiles = input, files
	// GroupKill's command holds this goroutine on its thread from Start until
	// Wait returns: the child dies with the thread that forked it otherwise
	// (T0).
	run := project.GroupKill(cmd)
	out := &capped{limit: boundedfile.RecordOutputLimit, over: cancel}
	cmd.Stdout = out
	cmd.WaitDelay = 5 * time.Second
	err := run.Run()
	if out.exceeded {
		return nil, errOutputOver
	}
	return out.b.Bytes(), err
}

// capped keeps a child's output up to limit bytes; a write past it keeps
// nothing more, fails, and calls over, which ends the child.
type capped struct {
	b        bytes.Buffer
	limit    int
	exceeded bool
	over     func()
}

func (c *capped) Write(p []byte) (int, error) {
	if c.exceeded || c.b.Len()+len(p) > c.limit {
		if !c.exceeded {
			c.exceeded = true
			c.over()
		}
		return 0, errOutputOver
	}
	return c.b.Write(p)
}

// openRecord opens path, a file in the records' folder, for reading outside
// the sandbox: that folder is in the cache, which a sandboxed command can
// write (pytest-testmon writes its record there from inside, T312). Only a
// regular file of this user of at most limit bytes is opened, without
// following a link at it and without blocking (boundedfile.OpenWithin,
// NoFollow), and only where no folder between the cache and it is a link
// (reachedPlainly). ok is false when there is none, and for anything else
// planted there: the caller treats it as none.
func openRecord(path string, limit int64) (*boundedfile.File, bool) {
	f, err := boundedfile.OpenWithin(path, limit, boundedfile.NoFollow)
	if err != nil {
		return nil, false
	}
	if st, err := f.Stat(); err != nil || !mine(st) || !reachedPlainly(path, f.Real) {
		f.Close()
		return nil, false
	}
	return f, true
}

// mine is whether fi is a file of this process's user.
func mine(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// reachedPlainly is whether real, the path of the file opened at path, is
// the one path names below the cache, every link above the cache resolved:
// a folder below it that is a link (the records' folder, which a sandboxed
// command can rename and put a link in place of) led elsewhere. A path
// outside the cache is not judged.
func reachedPlainly(path, real string) bool {
	cache := filepath.Dir(filepath.Dir(testmonDir()))
	rel, err := filepath.Rel(cache, path)
	if err != nil || !filepath.IsLocal(rel) {
		return true
	}
	root, err := filepath.EvalSymlinks(cache)
	return err == nil && real == filepath.Join(root, rel)
}

// sqliteFile is the path python3's sqlite3 opens the record at data by: the
// real path of the file openRecord opened there, with sqlite's files beside
// it (sqliteOpens), which sqlite opens by name, regular files of this user
// within the limit or absent. ok is false when there is no record, and when
// anything else was planted there or beside it: no record (T312). sqlite
// opens the name again: what a sandboxed command puts there between this
// judgement and that open is bounded by recordTimeout only.
func sqliteFile(data string) (string, bool) {
	f, ok := openSQLiteRecord(data)
	if !ok {
		return "", false
	}
	f.Close()
	return f.Real, true
}

// The backup keeps the checked source open to identify SQLite's descriptor.
func openSQLiteRecord(data string) (*boundedfile.File, bool) {
	f, ok := openRecord(data, boundedfile.TestmonRecordLimit)
	if !ok {
		return nil, false
	}
	for _, suffix := range sqliteOpens {
		st, err := os.Lstat(f.Real + suffix)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() || !mine(st) || st.Size() > boundedfile.TestmonRecordLimit {
			f.Close()
			return nil, false
		}
	}
	return f, true
}

// queryRecord runs script, a python3 reader of a record, on the record at
// data (sqliteFile) and args; found is false when there is none, or what is
// there is none (planted), and the script did not run.
func queryRecord(script, data string, args ...string) (out []byte, found bool, err error) {
	file, ok := sqliteFile(data)
	if !ok {
		return nil, false, nil
	}
	out, err = recordPython(script, append([]string{file}, args...)...)
	return out, true, err
}

// regularRun is whether a run's file and what sits beside it under its name
// (sqlite's -wal, -shm and -journal, the lock) are regular files or absent:
// what a run of Jhon's makes. One that is a link, or anything else, a run
// never made: it is left alone, never swept, kept or published (T299 B4;
// the records' folder is under the cache, which a sandboxed command can
// write).
func regularRun(file string) bool {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal", ".lock"} {
		if st, err := os.Lstat(file + suffix); err == nil && !st.Mode().IsRegular() {
			return false
		}
	}
	return true
}
