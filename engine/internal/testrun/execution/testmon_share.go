package execution

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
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
	publish(tmp, data, nil, "", "", nil)
}

// privateCopy is a new file beside data, `<data>.<pid>-<n>.<kind>` (n a
// random number, so two runs with one pid, each pid 2 in its own sandbox,
// never share it), holding one committed SQLite snapshot of src, and the
// lock this process holds on it until let goes of it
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
	in, ok := openSQLiteRecord(src)
	if ok {
		err = snapshotRecord(in, f)
		in.Close()
	}
	// Never hand off a replacement or apply a separately planted sidecar
	// to the snapshot. On failure only our own output needs removing.
	created, statErr := f.Stat()
	live, liveErr := os.Lstat(name)
	ours := statErr == nil && liveErr == nil && os.SameFile(created, live)
	if !ours {
		err = errors.New("private pytest-testmon snapshot replaced during checkout")
	}
	for _, suffix := range sqliteOpens {
		if _, e := os.Lstat(name + suffix); !os.IsNotExist(e) {
			err = errors.New("unexpected private pytest-testmon snapshot sidecar")
			break
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if ours && (!ok || err != nil) {
		if e := os.Remove(name); err == nil {
			err = e
		}
	}
	if err != nil {
		let(lock, name)
		return "", nil, err
	}
	return name, lock, nil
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
