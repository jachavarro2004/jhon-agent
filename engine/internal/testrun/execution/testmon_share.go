package execution

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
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
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

// FirstRunMinutes is the deadline of a run that has to end once for
// pytest-testmon's record to narrow at all, when the run names none
// (--timeout): a first run (Collect), and a run whose every selected test is
// one the record marks failed (T255, L1725). Under the default 20 minutes a
// large project's such run is cut every time, pytest-testmon writes its
// record only at the end, and the next run selects the same tests again.
const FirstRunMinutes = 180

// EnvFailureMin is how many tests, every one of them failing and none
// passing, make a run's failures the environment's (the test services down),
// not the change's: such a run's record is not kept (Watch.Refusal).
const EnvFailureMin = 5

// testmonDir is the folder of Jhon's pytest-testmon records.
func testmonDir() string {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" || !filepath.IsAbs(cache) {
		cache = filepath.Join(project.Home(), ".cache")
	}
	return filepath.Join(cache, "jhon", "testmon")
}

// testmonFile is the record keyed by key.
func testmonFile(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(testmonDir(), hex.EncodeToString(sum[:8])+".db")
}

// legacyTestmonData is where a worktree kept its own record of a project
// before T255: keyed by the worktree's top level and the project's path.
func legacyTestmonData(top, projectPath string) string {
	return testmonFile(top + "\x00" + projectPath)
}

// repos is each top level's repository (repoOf), read once a process.
var repos sync.Map

// repoOf is the repository whose top level is top: its git common dir,
// shared by every worktree of it, symlinks resolved; "" outside git.
func repoOf(top string) string {
	if v, ok := repos.Load(top); ok {
		return v.(string)
	}
	common := gitCommonDir(top)
	if common != "" {
		if real, err := filepath.EvalSymlinks(common); err == nil {
			common = real
		}
	}
	repos.Store(top, common)
	return common
}

// TestmonPath is the file holding pytest-testmon's record of the project at
// projectPath in the repository whose top level is top. It is one per
// repository and project (T255): keyed by the repository's git common dir,
// so every worktree of it, a new one per change, narrows from the record
// the others built, instead of running every test of each affected project
// once to build its own. Outside git it is the folder's own. It writes
// nothing: TestmonData is the record a run uses.
func TestmonPath(top, projectPath string) string {
	readsOf(top)
	common := ""
	if top != "" {
		common = repoOf(top)
	}
	if common == "" {
		return legacyTestmonData(top, projectPath)
	}
	return testmonFile(common + "\x00" + projectPath)
}

// TestmonData is TestmonPath for a run, which may write: when the shared
// record is missing and this worktree has one from before (keyed by its top
// level), that one is adopted, copied, never moved, once. A dry run, which
// writes nothing (T256), reads TestmonReadable instead.
func TestmonData(top, projectPath string) string {
	data := TestmonPath(top, projectPath)
	if old := legacyTestmonData(top, projectPath); old != data && !project.Exists(data) {
		adopt(old, data)
	}
	return data
}

// TestmonReadable is the file a run of the project at projectPath reads its
// record from, found without writing: the shared record (TestmonPath), or,
// while it is missing, the worktree's own from before, which the run would
// adopt (TestmonData).
func TestmonReadable(top, projectPath string) string {
	data := TestmonPath(top, projectPath)
	if old := legacyTestmonData(top, projectPath); old != data && !project.Exists(data) && project.Exists(old) {
		return old
	}
	return data
}

// LegacyTestmonRecords are the records every worktree of top's repository
// (`git worktree list`, top among them) kept of the project at projectPath
// before T255: any of them is adopted again by its worktree while the
// shared record is missing, so forgetting the record drops them all
// (T256). None outside git, where the folder's own record is the record.
func LegacyTestmonRecords(top, projectPath string) []string {
	data := TestmonPath(top, projectPath)
	var out []string
	for _, t := range append(worktreeTops(top), top) {
		if old := legacyTestmonData(t, projectPath); old != data && !slices.Contains(out, old) {
			out = append(out, old)
		}
	}
	return out
}

// worktreeTops are the top levels of every worktree of top's repository, in
// `git worktree list` order; nil when git cannot list them.
func worktreeTops(top string) []string {
	if top == "" {
		return nil
	}
	out, err := project.ReadGitCmd(top, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return nil
	}
	var tops []string
	for _, l := range strings.Split(string(out), "\n") {
		if dir, ok := strings.CutPrefix(l, "worktree "); ok && dir != "" {
			tops = append(tops, dir)
		}
	}
	return tops
}

// adopt makes the record old the record data, which is missing: a copy,
// linked into place so a record that appeared meanwhile is kept.
func adopt(old, data string) {
	if !project.Exists(old) || os.MkdirAll(filepath.Dir(data), 0o777) != nil {
		return
	}
	tmp, lock, err := privateCopy(old, data, "adopt")
	if err != nil {
		return
	}
	defer let(lock, tmp)
	defer drop(tmp)
	merge(tmp)
	shareable(tmp)
	if os.Link(tmp, data) == nil {
		if st, err := os.Stat(tmp + "-wal"); err == nil && st.Size() > 0 {
			_ = os.Rename(tmp+"-wal", data+"-wal")
		}
	}
}

// privateCopy is a new file beside data, `<data>.<pid>-<n>.<kind>` (n a
// random number, so two runs with one pid, each pid 2 in its own sandbox,
// never share it), holding a copy of the record src and of the write-ahead
// log beside it, and the lock this process holds on it until let goes of it
// (hold), which tells a later run's sweep it is a live run's. With no record
// at src the file is not there: the run makes it.
func privateCopy(src, data, kind string) (name string, lock *os.File, err error) {
	var f *os.File
	for range 100 {
		name = filepath.Join(filepath.Dir(data), filepath.Base(data)+"."+strconv.Itoa(os.Getpid())+"-"+runNumber()+"."+kind)
		if lock, err = hold(name); err != nil {
			return "", nil, err
		}
		if f, err = os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600); err == nil {
			break
		}
		let(lock, name)
		if !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
	}
	if f == nil {
		return "", nil, err
	}
	// The record is in the cache, which a sandboxed command can write: a
	// link, a FIFO or a file over the limit planted there is no record, the
	// run starts from none, and nothing it leads to is copied where the
	// sandbox reads (T312).
	in, ok := openRecord(src, boundedfile.TestmonRecordLimit)
	if !ok {
		f.Close()
		os.Remove(name)
		return name, lock, nil
	}
	defer in.Close()
	n, err := io.Copy(f, io.LimitReader(in, boundedfile.TestmonRecordLimit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > boundedfile.TestmonRecordLimit {
		// It grew past the limit once judged: no record either.
		drop(name)
		return name, lock, nil
	}
	if err == nil {
		err = copyWAL(in.Real, name)
	}
	if err != nil {
		drop(name)
		let(lock, name)
		return "", nil, err
	}
	return name, lock, nil
}

// runNumber is a random number, the part of a run's file name that makes it
// the run's own.
func runNumber() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return strconv.FormatUint(uint64(binary.BigEndian.Uint32(b[:])), 10)
}

// lockFile is the lock beside a run's file: `<file>.lock`.
func lockFile(file string) string { return file + ".lock" }

// hold makes and takes the lock beside a run's file, which this process
// holds while the file is its (T256, L1728): the kernel lets it go when the
// process ends, killed or not, and a process in another pid namespace (a
// sandboxed jhon is pid 2 and sees no host process) sees it held exactly as
// a host process does. Taken before the file is made, so a sweep never
// meets the file of a live run without its lock held; a lock a sweep removed
// between its making and its taking is made again.
func hold(file string) (*os.File, error) {
	for range 100 {
		f, err := os.OpenFile(lockFile(file), os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
		if same(f, lockFile(file)) {
			return f, nil
		}
		f.Close()
	}
	return nil, errors.New("could not hold the lock of " + file)
}

// same is whether the open file f is still the one at path.
func same(f *os.File, path string) bool {
	a, err1 := f.Stat()
	b, err2 := os.Stat(path)
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

// let lets go of the lock hold took on file's, and removes it: the file is
// gone or published.
func let(lock *os.File, file string) {
	if lock == nil {
		return
	}
	if same(lock, lockFile(file)) {
		os.Remove(lockFile(file))
	}
	lock.Close()
}

// regular is whether path is a regular file of its own, not a link (Lstat).
func regular(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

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
	python := python()
	if python == "" {
		return nil, &exec.Error{Name: "python3", Err: exec.ErrNotFound}
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, append([]string{"-I", "-c", fileLimit + script}, args...)...)
	project.GroupKill(cmd)
	out := &capped{limit: boundedfile.RecordOutputLimit, over: cancel}
	cmd.Stdout = out
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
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
	f, ok := openRecord(data, boundedfile.TestmonRecordLimit)
	if !ok {
		return "", false
	}
	f.Close()
	for _, suffix := range sqliteOpens {
		st, err := os.Lstat(f.Real + suffix)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() || !mine(st) || st.Size() > boundedfile.TestmonRecordLimit {
			return "", false
		}
	}
	return f.Real, true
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

// copyWAL copies the write-ahead log beside src, when it holds any, beside dst.
func copyWAL(src, dst string) error {
	if !regular(src + "-wal") {
		return nil
	}
	// One open judged by fstat, and a write that follows no link: the
	// cache is writable from the sandbox (T301, L149 A1); within the
	// record's limit (T312).
	f, ok := openRecord(src+"-wal", boundedfile.TestmonRecordLimit)
	if !ok {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, boundedfile.TestmonRecordLimit+1))
	f.Close()
	if err != nil || len(b) == 0 || len(b) > boundedfile.TestmonRecordLimit {
		return nil
	}
	return boundedfile.WriteFile(dst+"-wal", b, 0o666)
}

// mergeWAL merges a database's write-ahead log into it.
const mergeWAL = `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("pragma wal_checkpoint(TRUNCATE)")
c.close()`

// merge folds the write-ahead log beside the record file, when it holds
// any, into the file, so the file is the whole record on its own; with no
// python3 the log stays, and publish moves it with the file.
func merge(file string) {
	if st, err := os.Lstat(file + "-wal"); err != nil || !st.Mode().IsRegular() || st.Size() == 0 || !regular(file) {
		return
	}
	real, ok := sqliteFile(file)
	if !ok {
		return
	}
	_, _ = recordPython(mergeWAL, real)
	if st, err := os.Stat(file + "-wal"); err == nil && st.Size() == 0 {
		os.Remove(file + "-wal")
	}
}

// sharedMode is the record's mode: every worktree's run, and the owner, read it.
const sharedMode = 0o644

// shareable gives a record file, and the write-ahead log beside it, the
// record's mode: a private copy is made 0600 (os.CreateTemp). The mode is
// set on the file opened with no link followed (O_NOFOLLOW, fchmod): never
// on a file a link leads to.
func shareable(file string) {
	for _, f := range []string{file, file + "-wal"} {
		h, err := os.OpenFile(f, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			continue
		}
		if st, err := h.Stat(); err == nil && st.Mode().IsRegular() {
			_ = h.Chmod(sharedMode)
		}
		h.Close()
	}
}

// publish makes the record file tmp the record data, in one rename: a reader
// opens the old record or the new one, never a part of either. The record is
// 0644 whatever tmp was (T256).
func publish(tmp, data string) bool {
	if !regularRun(tmp) {
		return false
	}
	merge(tmp)
	shareable(tmp)
	// A write-ahead log belongs to the file it is beside: the old record's
	// goes, the new one's moves with it.
	for _, suffix := range sqliteBeside {
		os.Remove(data + suffix)
	}
	if os.Rename(tmp, data) != nil {
		return false
	}
	if st, err := os.Lstat(tmp + "-wal"); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		_ = os.Rename(tmp+"-wal", data+"-wal")
	}
	return true
}

// drop removes a record file and what sqlite keeps beside it.
func drop(file string) {
	for _, suffix := range append([]string{""}, sqliteBeside...) {
		os.Remove(file + suffix)
	}
}

// staleAge is how old a run's file with no lock beside it must be to be
// swept: a jhon from before locks (T255, T256's first cut) made it, and
// nothing tells whether it still runs; the pid in its name does not, since a
// run in the sandbox sees no host process and every sandboxed jhon is pid 2.
const staleAge = 24 * time.Hour

// runFile is a run's file beside a record and what sqlite keeps beside it:
// a first run's `<record>.<pid>-<n>.building`, a private copy
// `<record>.<pid>-<n>.run` or `.adopt`, and those of a jhon from before:
// `<record>.<pid>.building`, T255's `<record>.<n>.run`. Its lock is
// `<file>.lock` (lockOf).
var (
	runFile = lazyregexp.New(`^([0-9a-f]{16}\.db\.[0-9]+(?:-[0-9]+)?\.(?:building|run|adopt))(?:-wal|-shm|-journal)?$`)
	lockOf  = lazyregexp.New(`^([0-9a-f]{16}\.db\.[0-9]+-[0-9]+\.(?:building|run|adopt))\.lock$`)
	// cutRun is a run's file a cut run may have left worth keeping (keepCut):
	// a first run's or a private copy's, of a jhon that locks them; group 1
	// is its record's name.
	cutRun = lazyregexp.New(`^([0-9a-f]{16}\.db)\.[0-9]+-[0-9]+\.(?:building|run)$`)
)

// adopted is what sweep made records of, by record: the counts of each run
// file a killed jhon left that it kept (Adopt); planted is, by record, the
// names of run files beside it that are links, or are not regular files,
// which sweep leaves alone (Planted).
var adopted, planted sync.Map

// sweep removes from dir, the records' folder, the files a jhon killed while
// it ran (SIGKILL, a closed terminal) left beside a record (T256, L1728): a
// run's file (runFile) whose lock (hold) nobody holds, with that lock, and a
// lock with no file that nobody holds. A file whose lock is held is a live
// run's, whatever its age and the pid in its name, here or in another pid
// namespace: the command a run starts holds it too, so a jhon killed while
// its pytest runs on leaves it held until that pytest ends. A first run's
// file or a private copy whose lock nobody holds is first kept as its
// record when it is worth more (keepCut, T299): the tests a killed run
// finished are not run again. A file with no lock, a jhon's from before
// locks, is never kept, and goes only once it is older than staleAge. The
// records, their logs and cut markers stay.
func sweep(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	old := time.Now().Add(-staleAge)
	files := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if m := runFile.FindStringSubmatch(e.Name()); m != nil {
			files[filepath.Join(dir, m[1])] = true
		} else if m := lockOf.FindStringSubmatch(e.Name()); m != nil {
			files[filepath.Join(dir, m[1])] = true
		}
	}
	names := slices.Sorted(maps.Keys(files))
	for _, file := range names {
		if !regularRun(file) {
			if m := cutRun.FindStringSubmatch(filepath.Base(file)); m != nil {
				data := filepath.Join(dir, m[1])
				was, _ := planted.Load(data)
				list, _ := was.([]string)
				if !slices.Contains(list, filepath.Base(file)) {
					planted.Store(data, append(list, filepath.Base(file)))
				}
			}
			continue
		}
		switch lock, held := takeOver(file); {
		case held:
		case lock != nil:
			if m := cutRun.FindStringSubmatch(filepath.Base(file)); m != nil {
				data := filepath.Join(dir, m[1])
				if c, ok, _ := keepCut(file, data, "", nil, "", nil); ok {
					adopted.Store(data, c)
				}
			}
			drop(file)
			let(lock, file)
		case before(file, old):
			drop(file)
		}
	}
}

// takeOver takes the lock of a run's file when nobody holds it, the run that
// held it being gone: lock is then this process's, to let go once the file
// is removed. held is whether a live run holds it; with neither, the file
// has no lock.
func takeOver(file string) (lock *os.File, held bool) {
	f, err := os.OpenFile(lockFile(file), os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, true
	}
	if !same(f, lockFile(file)) {
		// Another sweep removed it meanwhile, and a run may have made it
		// again: left to the next sweep.
		f.Close()
		return nil, true
	}
	return f, false
}

// before is whether file and what sqlite keeps beside it were all last
// written before t.
func before(file string, t time.Time) bool {
	for _, suffix := range append([]string{""}, sqliteBeside...) {
		if st, err := os.Stat(file + suffix); err == nil && !st.ModTime().Before(t) {
			return false
		}
	}
	return true
}

// ranToEnd is whether a pytest run that exited with code (nil when it was
// cut) ran to its end: its tests passed (0) or some failed (1). 2 is pytest
// interrupted, 3 an internal error, 4 a usage error, 5 no test collected.
func ranToEnd(code *int) bool { return code != nil && (*code == 0 || *code == 1) }

// Counts is what a pytest-testmon record holds (T299): Ran the tests a run
// finished, with a duration, and Pending those it holds as not run yet.
// pytest-testmon (2.4.1, measured) records every test it collects at once,
// with no duration and a fingerprint that matches no code, and writes a
// test's own record in batches of 250 as tests finish (and on a
// KeyboardInterrupt, the batch so far); a test not run yet is therefore
// selected by every later run until one runs it. A record whose run was cut
// holds both: what it finished, never what it did not.
type Counts struct{ Ran, Pending int }

// Total is every test the record holds.
func (c Counts) Total() int { return c.Ran + c.Pending }

// Partial is a record a cut run kept: tests it finished and tests it never ran.
func (c Counts) Partial() bool { return c.Ran > 0 && c.Pending > 0 }

// testmonCounts prints a sound record's tests that ran and that did not, of
// the environment argv 2 names (every test when ""); it exits 3 for a file
// sqlite finds damaged.
const testmonCounts = `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
if c.execute("pragma quick_check").fetchone()[0] != "ok":
    sys.exit(3)
` + testmonEnvRows + `
print(*c.execute("select count(duration), count(*) - count(duration) from " + rows(c, sys.argv[2])).fetchone())`

// TestmonCounts is what the record at data holds (Counts), every
// environment's tests together; ok is false when there is none, python3
// cannot read it, or it is no sound pytest-testmon record.
//
// The record is read outside the sandbox from the cache a sandboxed command
// can write: anything planted at it is none (sqliteFile, T312).
func TestmonCounts(data string) (Counts, bool) { return TestmonCountsIn(data, "") }

// TestmonCountsIn is TestmonCounts of the tests of the environment env only
// (T336): none when the record holds none of it.
func TestmonCountsIn(data, env string) (Counts, bool) {
	out, found, err := queryRecord(testmonCounts, data, env)
	if !found || err != nil {
		return Counts{}, false
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return Counts{}, false
	}
	ran, err1 := strconv.Atoi(f[0])
	pending, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil {
		return Counts{}, false
	}
	return Counts{ran, pending}, true
}

// keepCut makes file, a run file pytest-testmon wrote in a run that did not
// end (its deadline, a stop, a crash), the record at data when it is worth
// more (a regular file, never a link, regularRun) (T299): a sound pytest-testmon record with tests a run finished, more
// of them than the record holds (none when there is none), whose failures
// are not the test environment's (w's Refusal; w is nil for a run nobody
// watched to its end). A test it holds as not run yet is selected by the
// next run, so a kept file never lets a test that did not run count as
// run. kept is what the record holds then; file is left in place when not
// kept, for its caller to drop. With env (the environment the run used,
// T336) the tests counted are that environment's: a cut run of an
// environment new to the record is worth more than none, and the other
// environments' tests are kept as the record holds them (mergeEnvironments).
// What it did not read of the modules the record names goes into u.
func keepCut(file, data, root string, w *Watch, env string, u *unread) (kept Counts, ok bool, refused string) {
	if refused = w.Refusal(); refused != "" {
		return Counts{}, false, refused
	}
	if !regularRun(file) {
		return Counts{}, false, ""
	}
	c, sound := TestmonCountsIn(file, env)
	if !sound || c.Ran == 0 {
		return Counts{}, false, ""
	}
	had, ok := TestmonCountsIn(data, env)
	if ok && had.Ran >= c.Ran {
		return Counts{}, false, ""
	}
	if ok && (mergeEnvironments(data, file, root, env, u) || had.Pending > 0 && keepNotRun(data, file, root, u)) {
		if now, sound := TestmonCountsIn(file, env); sound {
			c = now
		}
	}
	if !publish(file, data) {
		return Counts{}, false, ""
	}
	os.Remove(cutFile(data))
	return c, true, ""
}

// Adopt keeps, as the record at data, what a jhon killed while it ran left
// beside it worth keeping (sweep, keepCut), and is what the record then
// holds; ok is false when nothing was kept. A run calls it before reading
// the record, which writes: a dry run never does. What sweep left alone
// beside it, not being a run's own file, is Planted.
func Adopt(data string) (Counts, bool) {
	if err := os.MkdirAll(filepath.Dir(data), 0o777); err != nil {
		return Counts{}, false
	}
	sweep(filepath.Dir(data))
	if c, ok := adopted.LoadAndDelete(data); ok {
		if now, sound := TestmonCounts(data); sound {
			return now, true
		}
		return c.(Counts), true
	}
	return Counts{}, false
}

// Planted is the names of the run files beside the record at data that are
// links or not regular files, which no run made and the sweep left alone
// (T299 B4), once: a later call says none until a sweep finds them again.
func Planted(data string) []string {
	if v, ok := planted.LoadAndDelete(data); ok {
		return v.([]string)
	}
	return nil
}

// keepNotRun puts back into the run file copy, which goes on from the
// partial record at shared, the tests shared holds as not run yet that copy
// lost (pytest-testmon forgets a test of a module it did not collect when
// that module holds no test that ran), as they were: not run. A row goes
// from not run to run, never away while its test still exists: when root
// (the record's rootdir) is given, a test whose module or function is gone
// from it is let go (T299 B2), and so is one whose module it does not read
// (testmonExists), which goes into u.
func keepNotRun(shared, copy, root string, u *unread) bool {
	// Both are in the cache a sandboxed command can write: neither is read
	// nor written through anything planted there (sqliteFile, T312).
	s, ok1 := sqliteFile(shared)
	c, ok2 := sqliteFile(copy)
	if !ok1 || !ok2 {
		return false
	}
	out, err := recordPython(testmonKeepNotRun, s, c, root)
	if err == nil {
		u.take(out)
	}
	return err == nil
}

// testmonExists is what keepNotRun's and testmonMerge's scripts share
// (T324): exists(name) is whether the test name (`<module>::<test>`) is
// still defined under the rootdir root (always, when root is ""). The
// module's name is the record's, which a sandboxed command can write, so
// the module is reached from a descriptor of root, opened once (root itself
// may be a link), one component at a time, none followed if it is a link
// (L364): a folder without waiting for one that is none, the module without
// waiting, read only as a regular file within
// boundedfile.ReaderModuleLimit. A name with an empty, `.` or `..`
// component (an absolute one too) opens nothing. So nothing outside the
// project is opened, whatever a sandboxed command swaps meanwhile, and a
// link inside the project, to a folder or a module inside it, is not
// followed either. A component that is not there is no test, as before;
// any other module is not read, its test is not kept (pytest-testmon runs a
// test it holds no record of, as new), and report() says how many and the
// first, always as the script's last line: `unread\t<how many>\t<the
// first, as JSON>` (unread.take).
var testmonExists = `import json, stat
LIMIT = ` + strconv.Itoa(boundedfile.ReaderModuleLimit) + `
FOLLOW_NONE = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_CLOEXEC", 0)
unread = []
top = []
def refuse(module):
    if module not in unread:
        unread.append(module)
def module_text(module):
    parts = module.split("/")
    if any(p in ("", ".", "..") for p in parts):
        return refuse(module)
    fds = []
    try:
        if not top:
            top.append(os.open(root, os.O_RDONLY | os.O_DIRECTORY | getattr(os, "O_CLOEXEC", 0)))
        for p in parts[:-1]:
            fds.append(os.open(p, FOLLOW_NONE | os.O_DIRECTORY, dir_fd=(fds or top)[-1]))
        fds.append(os.open(parts[-1], FOLLOW_NONE | getattr(os, "O_NONBLOCK", 0), dir_fd=(fds or top)[-1]))
        if not stat.S_ISREG(os.fstat(fds[-1]).st_mode):
            return refuse(module)
        data = b""
        while len(data) <= LIMIT:
            chunk = os.read(fds[-1], LIMIT + 1 - len(data))
            if not chunk:
                break
            data += chunk
        if len(data) > LIMIT:
            return refuse(module)
    except FileNotFoundError:
        return None
    except (OSError, ValueError):
        return refuse(module)
    finally:
        for fd in fds:
            os.close(fd)
    return data.decode("utf-8", "replace")
def exists(name):
    if not root:
        return True
    module, _, rest = name.partition("::")
    text = module_text(module)
    if text is None:
        return False
    func = re.sub(r"\[.*$", "", rest.split("::")[-1])
    return re.search(r"def\s+" + re.escape(func) + r"\s*\(", text) is not None
def report():
    print("unread\t%d\t%s" % (len(unread), json.dumps(unread[0] if unread else "")))
`

// unread is what the end of a run did not read of the test modules its
// record names (testmonExists): how many, and the first.
type unread struct {
	n     int
	first string
}

// unreadLine is testmonExists's report as it prints it.
var unreadLine = lazyregexp.New(`^unread\t([0-9]{1,9})\t("(?:[^"\\]|\\.)*")$`)

// take adds to u what a script's output says it did not read, and is the
// output without that report. Only the output's last line is the report:
// testmonExists prints it last, always, so a line before it (an
// environment's name the merge prints, which the record chooses) is never
// one. A nil u takes nothing.
func (u *unread) take(out []byte) []byte {
	text := strings.TrimRight(string(out), "\n")
	rest, last, _ := cutLast(text, "\n")
	m := unreadLine.FindStringSubmatch(last)
	if m == nil {
		return out
	}
	var first string
	if n, err := strconv.Atoi(m[1]); u != nil && err == nil && n > 0 && json.Unmarshal([]byte(m[2]), &first) == nil {
		if u.n == 0 {
			u.first = first
		}
		u.n += n
	}
	return []byte(rest)
}

// cutLast is s cut around its last sep: what comes before and after it; with
// no sep, before is "" and after is s.
func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return "", s, false
}

// testmonKeepNotRun copies the not-run rows of a record (argv 1) that a run
// file (argv 2) lost into it, in the run file's environment; argv 3 is the
// rootdir whose files say a test still exists, or "".
var testmonKeepNotRun = `import os, re, sqlite3, sys
shared, copy, root = sys.argv[1], sys.argv[2], sys.argv[3]
s = sqlite3.connect("file:" + shared + "?mode=ro", uri=True)
c = sqlite3.connect(copy)
names = {r[0] for r in c.execute("select test_name from test_execution")}
env = c.execute("select environment_id from test_execution order by id desc limit 1").fetchone()
if env is None:
    env = s.execute("select environment_id from test_execution order by id desc limit 1").fetchone()
` + testmonExists + `
with c:
    for tid, name in s.execute("select id, test_name from test_execution where duration is null").fetchall():
        if name in names or env is None or not exists(name):
            continue
        new = c.execute("insert into test_execution (environment_id, test_name, duration, failed, forced) values (?, ?, null, 0, null)", (env[0], name)).lastrowid
        for filename, checksums, fsha, mtime in s.execute("select f.filename, f.method_checksums, f.fsha, f.mtime from test_execution_file_fp x join file_fp f on f.id = x.fingerprint_id where x.test_execution_id = ?", (tid,)).fetchall():
            row = c.execute("select id from file_fp where filename = ? and fsha is ? and method_checksums = ?", (filename, fsha, checksums)).fetchone()
            fp = row[0] if row else c.execute("insert into file_fp (filename, method_checksums, mtime, fsha) values (?, ?, ?, ?)", (filename, checksums, mtime, fsha)).lastrowid
            c.execute("insert or ignore into test_execution_file_fp values (?, ?)", (new, fp))
c.close()
report()`

// Private is a run's own copy of the shared record (T255): the run never
// writes the shared record in place, so two runs at once (two worktrees)
// never write one file, and a run cut short leaves it as it was.
type Private struct {
	data, file string
	// root is the record's rootdir, the repository's top level, whose files
	// say whether a test the record holds still exists (keepNotRun); "" when
	// not known.
	root string
	// lock is the lock this process holds on file (hold).
	lock *os.File
	// unread is what the run's end did not read of the modules the record
	// names (testmonExists, T324).
	unread unread
	// had is whether the copy started from a record, of size and mtime.
	had  bool
	size int64
	mod  time.Time
	// envs are the environments the copy held when the run started, a
	// record from before T336's `default` renamed to its packages' name
	// (adoptDefault), which adopted says; env is the one the run used
	// (Used), "" when not known.
	envs    []string
	adopted bool
	env     string
}

// CheckOut copies the shared record at data to a private file beside it,
// for one run; with no record, the run starts from none. What a killed run
// left beside the records goes first (sweep).
func CheckOut(data string) (*Private, error) { return CheckOutIn(data, "") }

// CheckOutIn is CheckOut of the record of a project of the repository whose
// top level is root: a run that ends, or is cut, on a partial record keeps
// the tests of root's files the record holds as not run (keepNotRun).
func CheckOutIn(data, root string) (*Private, error) {
	if err := os.MkdirAll(filepath.Dir(data), 0o777); err != nil {
		return nil, err
	}
	sweep(filepath.Dir(data))
	file, lock, err := privateCopy(data, data, "run")
	if err != nil {
		return nil, err
	}
	p := &Private{data: data, file: file, lock: lock, root: root}
	if project.Exists(file) {
		p.envs, p.adopted = adoptDefault(file)
	}
	if st, err := os.Stat(file); err == nil {
		p.had, p.size, p.mod = true, st.Size(), st.ModTime()
	}
	return p, nil
}

// Used says which environment the run used (Progress.Environment), "" when
// not known: what is kept of the run is then judged by that environment's
// tests (T336).
func (p *Private) Used(env string) { p.env = env }

// NewEnvironment is whether the run used an environment the record held no
// tests of when it started: pytest-testmon ran every test it collected.
func (p *Private) NewEnvironment() bool {
	return p.env != "" && !slices.Contains(p.envs, p.env)
}

// Unread is how many test modules the record named that the run's end did
// not read (outside the project, reached through a link, not a regular
// file, or over the limit, T324), whose tests it did not keep, and the
// first, clipped and as a terminal shows it (typed.Shown): the record is
// the sandbox's to write.
func (p *Private) Unread() (int, string) {
	return p.unread.n, typed.Shown(shorten(p.unread.first, unreadShown))
}

// unreadShown is how much of the first module's name Unread shows: the
// record chooses it, and one name could otherwise print megabytes.
const unreadShown = 120

// Adopted is whether the record from before T336 (its environment named
// `default`) was taken as the environment of its packages for this run.
func (p *Private) Adopted() bool { return p.adopted }

// File is the private copy.
func (p *Private) File() string { return p.file }

// Lock is the lock this process holds on the private copy, which the run's
// command holds too (Run.Hold).
func (p *Private) Lock() *os.File { return p.lock }

// Cut ends a run on the copy that did not end (its deadline, a stop) and
// whose output w watched: when the shared record holds the run's environment
// partially (a cut run's, Counts.Partial) or not at all (an environment new
// to it, T336), the copy, which went on from it, replaces it when it is worth
// more (keepCut), so a run that goes on from a cut, or a first run of an
// environment, is never lost to a cut of its own (T299); otherwise, and when
// it is not worth more, it is dropped and the shared record left as it was,
// as for any run that did not end (Finish).
func (p *Private) Cut(w *Watch) (kept Counts, ok bool, refused string) {
	defer let(p.lock, p.file)
	defer drop(p.file)
	had, sound := TestmonCountsIn(p.data, p.env)
	if !sound || !p.changed() || !had.Partial() && !(p.env != "" && had.Total() == 0) {
		return Counts{}, false, ""
	}
	return keepCut(p.file, p.data, p.root, w, p.env, &p.unread)
}

// Command is a command that names the shared record (Precise) told to write
// the private copy instead; any other command as it is.
func (p *Private) Command(command string) string {
	return strings.ReplaceAll(command, "TESTMON_DATAFILE="+shq(p.data)+" ", "TESTMON_DATAFILE="+shq(p.file)+" ")
}

// changed is whether the run wrote the copy, or it adopted the record's
// environment from before T336 (adoptDefault), which the record keeps.
func (p *Private) changed() bool {
	if p.adopted {
		return true
	}
	st, err := os.Stat(p.file)
	if err != nil {
		return false
	}
	if !p.had || st.Size() != p.size || !st.ModTime().Equal(p.mod) {
		return true
	}
	wal, err := os.Stat(p.file + "-wal")
	return err == nil && wal.Size() > 0
}

// Finish ends the run that exited with code (nil when it was cut) and whose
// output w watched (nil when none was): the copy replaces the shared record,
// atomically, when pytest ran to its end and wrote it (over a partial record,
// with every test it held as not run that still exists, keepNotRun), unless its failures
// are the environment's (refused, Watch.Refusal); it is dropped otherwise,
// and the shared record left as it was. The last run to finish wins: a
// record of other code only makes pytest-testmon select more, never less.
func (p *Private) Finish(code *int, w *Watch) (published bool, refused string) {
	defer let(p.lock, p.file)
	defer drop(p.file)
	if !ranToEnd(code) {
		return false, ""
	}
	if refused = w.Refusal(); refused != "" {
		return false, refused
	}
	if !p.changed() {
		return false, ""
	}
	// The copy keeps every environment's tests the record holds that this
	// run did not run, and over a partial record, what the record holds as
	// not run that pytest-testmon forgot in this run (T299 B2, T336).
	if !mergeEnvironments(p.data, p.file, p.root, p.env, &p.unread) {
		if had, sound := TestmonCounts(p.data); sound && had.Pending > 0 {
			keepNotRun(p.data, p.file, p.root, &p.unread)
		}
	}
	return publish(p.file, p.data), ""
}

// Forget drops the record at data, what sqlite keeps beside it and its cut
// first run's marker; removed is whether there was a record.
func Forget(data string) (removed bool) {
	removed = project.Exists(data)
	drop(data)
	os.Remove(cutFile(data))
	os.Remove(prunedFile(data))
	for _, f := range memoryFiles(data) {
		os.Remove(f)
	}
	return removed
}

// CountTests is how many test functions (`def test…`, `async def test…`)
// the test modules (test_*.py, *_test.py) of the project at projectPath
// under root define, and in how many modules: what a run of all its tests
// runs, parametrized cases counted once.
func CountTests(root, projectPath string) (tests, modules int) {
	dir := filepath.Join(root, projectPath)
	_ = filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			if path != dir && (strings.HasPrefix(e.Name(), ".") || slices.Contains(skippedDirs, e.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		if !testFile.MatchString(e.Name()) {
			return nil
		}
		if info, err := e.Info(); err != nil || info.Size() > maxReaderBytes {
			return nil
		}
		// Never a FIFO or a device a sandboxed command left (T301).
		b, err := boundedfile.Read(path, maxReaderBytes)
		if err != nil {
			return nil
		}
		if n := len(testDef.FindAllStringIndex(string(b), -1)); n > 0 {
			tests, modules = tests+n, modules+1
		}
		return nil
	})
	return tests, modules
}

// testDef is a test function's definition.
var testDef = lazyregexp.New(`(?m)^[ \t]*(?:async[ \t]+)?def[ \t]+test\w*[ \t]*\(`)

// Watch reads a pytest run's output as it streams, for what its tail may no
// longer hold: how many tests it selected and how far it got, its summary,
// and whether its failures are the environment's.
type Watch struct {
	mu   sync.Mutex
	line []byte
	// selected is -1 until pytest says what it collected.
	selected, percent         int
	passed, failed, errors    int
	summary                   bool
	refusedBy, collectionLine string
	// workers is how many pytest-xdist workers it said run the tests, 0
	// for none.
	workers int
	// refusedIn is the first refusal said in the failures (failureLine),
	// and inFailures whether the output is in their sections.
	refusedIn  string
	inFailures bool
}

// NewWatch is a Watch of a run that has not started.
func NewWatch() *Watch { return &Watch{selected: -1, percent: -1} }

// maxLine bounds the part of one line a Watch keeps.
const maxLine = 4 << 10

func (w *Watch) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range p {
		if c == '\n' || c == '\r' {
			w.scan(string(w.line))
			w.line = w.line[:0]
			continue
		}
		if len(w.line) < maxLine {
			w.line = append(w.line, c)
		}
	}
	return len(p), nil
}

var (
	// collectedLine is pytest's `collected 605 items / 28 deselected / 577 selected`.
	collectedLine = lazyregexp.New(`\bcollected (\d+) items?\b`)
	// workersLine is what pytest-xdist says in its place: `4 workers [577 items]`.
	workersLine    = lazyregexp.New(`^(\d+) workers? \[(\d+) items?\]$`)
	deselectedPart = lazyregexp.New(`/ (\d+) deselected\b`)
	selectedPart   = lazyregexp.New(`/ (\d+) selected\b`)
	// percentLine is a progress line's `[ 24%]`.
	percentLine = lazyregexp.New(`\[\s*(\d{1,3})%\]\s*$`)
	// summaryLine is pytest's last line, `=== 3 failed, 2 passed in 1.20s ===`.
	summaryLine = lazyregexp.New(`^=*\s*(\d+ [a-z]+(?:, \d+ [a-z]+)*) in [0-9.]+s\b`)
	summaryPart = lazyregexp.New(`(\d+) (passed|failed|errors?)\b`)
	// serviceDown is a test service refusing or not answering: a database,
	// a cache or a broker that is not up.
	serviceDown = lazyregexp.New(`(?i)connection refused|could not connect to server|connect call failed|error 111 connecting|temporary failure in name resolution`)
	// collectionError is pytest failing to import a test module.
	collectionError = lazyregexp.New(`errors? during collection|ERROR collecting `)
	// sectionLine is a pytest section's header, `==== FAILURES ====`.
	sectionLine = lazyregexp.New(`^=+ (.+?) =+$`)
	// failureLine is a line of a failure wherever it is: a traceback's
	// error line, or the short summary's.
	failureLine = lazyregexp.New(`^(?:E |FAILED |ERROR )`)
)

// failureSections are the sections of pytest's output that hold only the
// failures and errors.
var failureSections = []string{"FAILURES", "ERRORS", "short test summary info"}

func (w *Watch) scan(s string) {
	if m := sectionLine.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		w.inFailures = slices.Contains(failureSections, m[1])
	}
	if m := collectedLine.FindStringSubmatch(s); m != nil {
		collected, _ := strconv.Atoi(m[1])
		w.selected = collected
		if d := deselectedPart.FindStringSubmatch(s); d != nil {
			n, _ := strconv.Atoi(d[1])
			w.selected = collected - n
		}
		if sel := selectedPart.FindStringSubmatch(s); sel != nil {
			w.selected, _ = strconv.Atoi(sel[1])
		}
	}
	if m := workersLine.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		w.workers, _ = strconv.Atoi(m[1])
		w.selected, _ = strconv.Atoi(m[2])
	}
	if m := percentLine.FindStringSubmatch(s); m != nil {
		w.percent, _ = strconv.Atoi(m[1])
	}
	if m := summaryLine.FindStringSubmatch(s); m != nil {
		w.summary, w.passed, w.failed, w.errors = true, 0, 0, 0
		for _, p := range summaryPart.FindAllStringSubmatch(m[1], -1) {
			n, _ := strconv.Atoi(p[1])
			switch p[2] {
			case "passed":
				w.passed = n
			case "failed":
				w.failed = n
			default:
				w.errors = n
			}
		}
	}
	if serviceDown.MatchString(s) {
		line := shorten(strings.TrimSpace(s), 160)
		if w.refusedBy == "" {
			w.refusedBy = line
		}
		if w.refusedIn == "" && (w.inFailures || failureLine.MatchString(s)) {
			w.refusedIn = line
		}
	}
	if w.collectionLine == "" && collectionError.MatchString(s) {
		w.collectionLine = shorten(strings.TrimSpace(s), 160)
	}
}

func shorten(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Refusal is why the run's record is not kept, its failures being the test
// environment's rather than the change's (T255, L1725): its output says a
// test service refused the connection in its failures, or anywhere when no
// test passed (a passing test may log a refusal it retries, T256), pytest
// could not collect a test module, or every one of at least EnvFailureMin
// tests failed and none passed. "" when none is the case, and for a nil Watch. A record
// such a run wrote marks every test it ran failed, and pytest-testmon runs
// every failed test again whatever changed.
func (w *Watch) Refusal() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.line) > 0 {
		w.scan(string(w.line))
		w.line = w.line[:0]
	}
	bad := w.failed + w.errors
	switch {
	case w.refusedIn != "" && bad > 0:
		return "its output says a test service refused the connection (" + w.refusedIn + ")"
	case w.refusedBy != "" && w.passed == 0 && (bad > 0 || !w.summary):
		return "its output says a test service refused the connection (" + w.refusedBy + ")"
	case w.collectionLine != "":
		return "pytest could not collect every test module (" + w.collectionLine + ")"
	case w.summary && w.passed == 0 && bad >= EnvFailureMin:
		return fmt.Sprintf("every one of its %d tests failed", bad)
	}
	return ""
}

// Progress is how far a cut run got, as its output said: "pytest got
// through about 138 of its 577 selected tests (24%)", or with no percent
// said, as its summary counts them (pytest-xdist's dots carry none until a
// line of them fills): "pytest got through 25 of its 45 selected tests
// (55%)"; "" when pytest did not say what it selected.
func (w *Watch) Progress() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.selected < 0 {
		return ""
	}
	if w.percent < 0 {
		if n := w.passed + w.failed + w.errors; w.summary && n > 0 && w.selected > 0 {
			return fmt.Sprintf("pytest got through %d of its %d selected tests (%d%%)", n, w.selected, n*100/w.selected)
		}
		return fmt.Sprintf("pytest selected %d tests and finished none", w.selected)
	}
	return fmt.Sprintf("pytest got through about %d of its %d selected tests (%d%%)", w.selected*w.percent/100, w.selected, w.percent)
}

// Workers is how many pytest-xdist workers the run's output said run its
// tests (0 for none), and how many tests its summary counts finished (-1
// with no summary).
func (w *Watch) Workers() (workers, finished int) {
	if w == nil {
		return 0, -1
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.summary {
		return w.workers, -1
	}
	return w.workers, w.passed + w.failed + w.errors
}
