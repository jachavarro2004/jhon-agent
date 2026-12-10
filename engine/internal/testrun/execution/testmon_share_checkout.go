package execution

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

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
const testmonCounts = testmonReadDB + `if c.execute("pragma quick_check").fetchone()[0] != "ok":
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

// Private is a run's own copy of the shared record (T255): the run never
// writes the shared record in place, so two runs at once (two worktrees)
// never write one file, and a run cut short leaves it as it was.
type Private struct {
	data, file string
	original   os.FileInfo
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
	envs      []string
	adopted   bool
	env       string
	completed []string
}

// CheckOut copies the shared record at data to a private file beside it,
// for one run; with no record, the run starts from none. What a killed run
// left beside the records goes first (sweep).
func CheckOut(data string) (*Private, error) { return CheckOutIn(data, "") }

// CheckOutIn is CheckOut of the record of a project of the repository whose
// top level is root: a run that ends, or is cut, on a partial record keeps
// the tests of root's files the record holds as not run (keepNotRun).
func CheckOutIn(data, root string, planned ...string) (*Private, error) {
	if err := os.MkdirAll(filepath.Dir(data), 0o777); err != nil {
		return nil, err
	}
	sweep(filepath.Dir(data))
	original, _ := os.Lstat(data)
	file, lock, err := privateCopy(data, data, "run")
	if err != nil {
		return nil, err
	}
	p := &Private{data: data, file: file, lock: lock, root: root, original: original}
	if len(planned) > 0 || original != nil && original.Mode().IsRegular() || project.Exists(file) {
		version, err := recordVersion(file)
		if err != nil || version == "" || !unchanged(data, original) || len(planned) > 0 && !strings.Contains(planned[0], "TESTMON_DATAFILE="+shq(data)+" uv run --with 'pytest-testmon=="+version+"'") {
			p.Finish(nil, nil)
			return nil, errors.New("private pytest-testmon snapshot missing, unsupported or inconsistent with the planned selector")
		}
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

// Observed binds this private snapshot to test identities received on this
// run's pytest progress pipe, never to data inherited from another run.
func (p *Private) Observed(progress *Progress) {
	p.env = progress.Environment()
	p.completed = progress.Completed(p.env)
}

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
	return keepCut(p.file, p.data, p.root, w, p.env, &p.unread, p.original, p.completed)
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
// and the shared record left as it was. If another writer published first, its record is kept.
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
	if ok, why := publishObserved(p.file, p.data, p.original, p.root, p.env, &p.unread, p.completed); !ok {
		return false, publishNote(why)
	}
	return true, ""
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
