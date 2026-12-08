package execution

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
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
