package execution

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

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

const unsafePublish = "shared pytest-testmon history could not be safely replaced; original kept"

func unchanged(data string, expected os.FileInfo) bool {
	live, err := os.Lstat(data)
	return os.IsNotExist(err) && expected == nil || err == nil && expected != nil && os.SameFile(live, expected) && live.Size() == expected.Size() && live.ModTime().Equal(expected.ModTime())
}

// Unlike the directory flock this conflicts with SQLite's byte locks. The
// child holds it through rename; other Go readers cannot release it by closing.
const guardRename = `import fcntl, os, stat, sys
src, dst, *expected = sys.argv[1:]
def check(path, identity):
    if identity == '-':
        if os.path.lexists(path): sys.exit(1)
    else:
        fd = os.open(path, os.O_RDWR | os.O_NOFOLLOW | os.O_NONBLOCK)
        fcntl.lockf(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        st = os.fstat(fd)
        if not stat.S_ISREG(st.st_mode) or not os.path.samestat(st, os.lstat(path)): sys.exit(1)
        if [st.st_dev, st.st_ino, st.st_size, st.st_mtime_ns] != list(map(int, identity.split(':'))): sys.exit(1)
    for ext in ('-wal', '-journal'):
        try: side = os.lstat(path + ext)
        except FileNotFoundError: continue
        if not stat.S_ISREG(side.st_mode) or side.st_size: sys.exit(1)
check(dst, expected[0])
if src:
    check(src, expected[1])
    if expected[0] == '-': os.link(src, dst)
    else: os.replace(src, dst)`

func identityOf(info os.FileInfo) string {
	if info == nil {
		return "-"
	}
	st := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d:%d:%d", st.Dev, st.Ino, info.Size(), info.ModTime().UnixNano())
}

//go:embed testmon_preserve17.py
var contains17 string

// publish makes the record file tmp the record data, in one rename: a reader
// opens the old record or the new one, never a part of either. The record is
// 0644 whatever tmp was (T256). A first run's refusal is a record that
// appeared or was planted, not a run's verdict: its note is the note alone.
func publish(tmp, data string, expected os.FileInfo, root, env string, u *unread) bool {
	ok, _ := publishObserved(tmp, data, expected, root, env, u, nil)
	return ok
}

// publishNote is the note of a publication refused: the record's original
// kept, and why the guard kept it when it said so.
func publishNote(why string) string {
	if why == "" {
		return unsafePublish
	}
	return unsafePublish + " (" + why + ")"
}

// reasonShown is how much of a refusal's reason the note shows.
const reasonShown = 120

// guardWhy is the reason a refusal script printed: its first line, as the
// terminal gets it, clipped.
func guardWhy(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return typed.Shown(shorten(line, reasonShown))
}

// publishObserved is publish of a run's file that also names the reason the
// guard refused it, "" when another step did.
func publishObserved(tmp, data string, expected os.FileInfo, root, env string, u *unread, completed []string) (ok bool, why string) {
	// Lock the directory only during publication: no unlinkable lock file and no lock during pytest.
	dir, err := os.Open(filepath.Dir(data))
	if err != nil {
		return false, ""
	}
	defer dir.Close()
	if !regularRun(tmp) || syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil || !unchanged(data, expected) {
		return false, ""
	}
	version, err := recordVersion(tmp)
	if err != nil || version == "" {
		return false, ""
	}
	guard := func(src string, candidate os.FileInfo) bool {
		_, err := recordPython(guardRename, src, data, identityOf(expected), identityOf(candidate))
		return err == nil
	}
	var afterPublish func()
	if expected != nil {
		if old, err := recordVersion(data); err != nil || old != version || !guard("", nil) {
			return false, ""
		}
		if version == "2.4.1" {
			var ok bool
			afterPublish, ok = mergeEnvironments(data, tmp, root, env, u)
			if !ok {
				return false, ""
			}
		}
	}
	merge(tmp)
	candidate, err := os.Lstat(tmp)
	if err != nil || !candidate.Mode().IsRegular() {
		return false, ""
	}
	if expected != nil && version == "2.4.2" {
		source, sourceOK := sqliteFile(data)
		copy, copyOK := sqliteFile(tmp)
		if !sourceOK || !copyOK {
			return false, ""
		}
		observed, err := json.Marshal(completed)
		if err != nil {
			return false, ""
		}
		out, err := recordPythonInput(bytes.NewReader(observed), contains17, copy, source, env)
		if err != nil {
			return false, guardWhy(out)
		}
	}
	shareable(tmp)
	if !guard(tmp, candidate) {
		return false, ""
	}
	if afterPublish != nil {
		afterPublish()
	}
	return true, ""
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
				expected, _ := os.Lstat(data)
				if c, ok, _ := keepCut(file, data, "", nil, "", nil, expected, nil); ok {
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
