package execution

import (
	"encoding/json"
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

// Precise is a project's test command narrowed to the tests a change
// reaches, for an affected run: a `uv run ... pytest` command runs under
// pytest-testmon, which records the code each test executes and then runs
// only the tests whose executed code changed (or that failed last time). A
// project with no record yet runs every test once, and that run is its record
// (Collect).
//
// The rootdir is the repository's top level, so testmon also tracks the
// code of the projects this one depends on (a library beside it in a
// monorepo): with the project's own directory as rootdir, a change there
// would select no test. The record lives in Jhon's cache, one file per
// repository and project that every worktree of the repository shares
// (TestmonPath), never in the project; a run writes a private copy of it
// (CheckOut), never the record itself. ok is false for any other command,
// and outside a git repository.
//
// cov says the project runs pytest-cov (PytestCov): testmon refuses to run
// beside it when branch coverage is on, so the run passes `--no-cov`; a
// selected run's coverage would be partial anyway.
//
// Every worktree's environment keeps its own part of the one record (T336):
// the run names pytest-testmon's environment by its packages and Python
// (EnvOption), so a checkout whose packages differ never makes pytest-testmon
// throw away the tests another checkout recorded.
func Precise(command, top, projectPath string, cov bool) (string, bool) {
	words := strings.Fields(command)
	if top == "" || len(words) < 3 || words[0] != "uv" || words[1] != "run" || !slices.Contains(words[2:], "pytest") {
		return "", false
	}
	return underTestmon(command, top, TestmonPath(top, projectPath), "--testmon", cov), true
}

// underTestmon is a `uv run ... pytest` command run under pytest-testmon
// with flag, its record at data. New records use 2.4.1; MatchTestmon
// selects the exact native version for an existing record.
func underTestmon(command, top, data, flag string, cov bool) string {
	rest := uvRun.ReplaceAllString(command, "")
	// testmon does not create its record's directory.
	out := "mkdir -p " + shq(filepath.Dir(data)) + " && TESTMON_DATAFILE=" + shq(data) + " uv run --with 'pytest-testmon==2.4.1' " + rest + " " + flag + " --rootdir=" + shq(top) + EnvOption
	if cov {
		out += " --no-cov"
	}
	return out
}

// Collect is a project's whole test command run once under pytest-testmon
// with selection off (`--testmon-noselect` deselects nothing and still
// records the code each test executes): the first run of a project whose
// record is missing or holds no fingerprints, where narrowing starts. It
// writes to BuildFile, beside the record and this process's own, which
// FinishBuild makes the record only when pytest ran to its end, so a
// half-written file is never read as one, and two first runs at once (two
// worktrees) never write or remove each other's. ok is as Precise's.
func Collect(command, top, projectPath string, cov bool) (string, bool) {
	if _, ok := Precise(command, top, projectPath, cov); !ok {
		return "", false
	}
	return underTestmon(command, top, BuildFile(TestmonPath(top, projectPath)), "--testmon-noselect", cov), true
}

// BuildFile is where this run's first run (Collect) writes the record data
// will be: `<data>.<pid>-<n>.building`, n a number of this process's own,
// so two runs with one pid (each pid 2 in its own sandbox) never write one
// file (T256, L1728).
func BuildFile(data string) string {
	return data + "." + strconv.Itoa(os.Getpid()) + "-" + processNumber() + ".building"
}

// processNumber is this process's runNumber, drawn once.
var processNumber = sync.OnceValue(runNumber)

// builds are the locks this process holds on its first runs' files (hold),
// by file.
var builds sync.Map

// sqliteBeside are the files sqlite keeps beside a database in WAL mode,
// which pytest-testmon's is.
var sqliteBeside = []string{"-wal", "-shm"}

// sqliteOpens are the files sqlite opens by name beside a database it
// reads, whatever mode the record's header names: the header is its
// writer's, so a record put in rollback mode makes sqlite look for a hot
// journal (T312's round: a FIFO at -journal held every reader).
var sqliteOpens = []string{"-wal", "-shm", "-journal"}

// StartBuild removes what an earlier first run of this process left at
// data's BuildFile, and what a killed run left beside the records (sweep),
// and holds the lock of the file the first run writes (hold) until
// FinishBuild.
func StartBuild(data string) {
	endBuild(data)
	// The records' folder may not be there yet on a fresh cache: without it
	// hold() gets ENOENT and the first run would keep no lock (L1730).
	_ = os.MkdirAll(filepath.Dir(data), 0o755)
	sweep(filepath.Dir(data))
	if lock, err := hold(BuildFile(data)); err == nil {
		original, _ := os.Lstat(data)
		builds.Store(BuildFile(data), Private{lock: lock, original: original})
	}
}

// endBuild removes data's BuildFile and lets go of its lock.
func endBuild(data string) {
	file := BuildFile(data)
	drop(file)
	if lock, ok := builds.LoadAndDelete(file); ok {
		let(lock.(Private).lock, file)
	}
}

// FinishBuild ends a first run whose command exited with code, nil when it
// was cut (its deadline, a signal, sh not starting), and whose output w
// watched (nil when none was): the file it wrote becomes the record at data,
// atomically, when pytest ran to its end, its tests passing (exit 0) or
// failing (exit 1), unless its failures are the environment's (refused,
// Watch.Refusal), and is removed otherwise. kept is whether data is now a
// record that narrows (not RecordNone or RecordUnusable); a kept record
// clears FirstRunCut.
func FinishBuild(data string, code *int, w *Watch) (kept bool, refused string) {
	tmp := BuildFile(data)
	defer endBuild(data)
	if !ranToEnd(code) || !project.Exists(tmp) {
		return false, ""
	}
	if refused = w.Refusal(); refused != "" {
		return false, refused
	}
	if TestmonRecord(tmp) != RecordUsable {
		return false, ""
	}
	state, _ := builds.Load(tmp)
	b, _ := state.(Private)
	if b.lock == nil || b.original != nil && TestmonRecord(data) != RecordUnusable || !publish(tmp, data, b.original, "", "", nil) {
		return false, unsafePublish
	}
	os.Remove(cutFile(data))
	return true, ""
}

// CutBuild ends a first run that did not end (its deadline, a stop) and
// whose output w watched: the file it wrote becomes the record at data when
// it is worth more (keepCut: pytest-testmon holds the tests it finished, and
// the rest as not run yet), and is removed otherwise (T299). kept is what
// the record holds then; a kept record clears FirstRunCut.
func CutBuild(data string, w *Watch) (kept Counts, ok bool, refused string) {
	defer endBuild(data)
	state, _ := builds.Load(BuildFile(data))
	b, _ := state.(Private)
	return keepCut(BuildFile(data), data, "", w, "", nil, b.original, nil)
}

// BuildLock is the lock this process holds on data's first-run file
// (StartBuild), which the first run's command holds too (Run.Hold); nil
// when it holds none.
func BuildLock(data string) *os.File {
	if lock, ok := builds.Load(BuildFile(data)); ok {
		return lock.(Private).lock
	}
	return nil
}

// cutFile is the marker of a first run that built no record (MarkFirstRunCut).
func cutFile(data string) string { return data + ".cut" }

// MarkFirstRunCut remembers, beside the record data would be, that a first
// run built none and why ("hit its 20 min deadline"), so the next runs do not
// run the whole suite again to no end.
func MarkFirstRunCut(data, why string) {
	if os.MkdirAll(filepath.Dir(data), 0o777) == nil {
		// In the cache, which a sandboxed command may write: never through
		// a link planted at the marker (T301, L149 A1).
		_ = boundedfile.WriteFile(cutFile(data), []byte(why+"\n"), 0o666)
	}
}

// FirstRunCut is why the last first run of the record at data built none;
// ok is false when none was cut, or a record was built since. The marker
// lies where a sandboxed command may write: its bytes, bounded at the read,
// reach a note in words (typed.Shown, T317), so a control or format
// character in it draws nothing on the owner's terminal.
func FirstRunCut(data string) (why string, ok bool) {
	// In the cache, which a sandboxed command may write: never what a link
	// planted at the marker leads to (openRecord, T312).
	f, ok := openRecord(cutFile(data), boundedfile.CutMarkerLimit)
	if !ok {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, boundedfile.CutMarkerLimit+1))
	if err != nil || len(b) > boundedfile.CutMarkerLimit {
		return "", false
	}
	return typed.Shown(strings.TrimSpace(string(b))), true
}

// The states of a testmon record (TestmonRecord).
const (
	RecordNone     = "none"
	RecordUsable   = "usable"
	RecordUnusable = "unusable"
	RecordUnknown  = "unknown"
)

// testmonProbe prints how many of a testmon record's files carry a
// fingerprint: a run that crashed (testmon refusing branch coverage, exit 3)
// leaves every file without one, and then every test is selected.
const testmonProbe = testmonReadDB + `q = "select count(*) from fp" if c.execute("pragma user_version").fetchone()[0] == 17 else "select count(fsha) from file_fp"
print(c.execute(q).fetchone()[0])`

// TestmonRecord is whether the record at data can narrow a run: RecordNone
// when there is none (the run is every test, once, and becomes the record),
// RecordUsable when it fingerprints files, RecordUnusable when it
// fingerprints none (the run is every test again, and repairs it), and
// RecordUnknown when python3 cannot read it. Anything a sandboxed command
// planted at it in the cache is none (sqliteFile, T312).
func TestmonRecord(data string) string {
	out, found, err := queryRecord(testmonProbe, data)
	if !found {
		return RecordNone
	}
	if err != nil {
		return RecordUnknown
	}
	if n, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil && n > 0 {
		return RecordUsable
	} else if err == nil {
		return RecordUnusable
	}
	return RecordUnknown
}

// testmonReach prints, for a record and the files named after it: how many
// tests ran any of the files, how many the record holds, the seconds each
// set took when last recorded, how many tests it marks failed, how many of
// those that ran the files it does not, how many tests and seconds
// pytest-testmon selects: those that ran the files, those marked failed and
// those it holds as not run yet (a cut run's, T299), and how many of the
// last there are.
const testmonReach = testmonReadDB + testmonEnvRows + `
te = rows(c, sys.argv[2])
files = sys.argv[3:]
last = "select t.id, t.duration, t.failed from " + te + " t join (select max(id) id from " + te + " group by test_name) l on l.id = t.id"
rows = c.execute(last).fetchall()
tests = {r[0]: r[1] for r in rows}
failed = {r[0] for r in rows if r[2]}
pending = {r[0] for r in rows if r[1] is None}
hit = set()
if files:
    q = "select distinct x.test_execution_id from test_execution_file_fp x join file_fp f on f.id = x.fingerprint_id where f.filename in (" + ",".join("?" * len(files)) + ")"
    hit = {r[0] for r in c.execute(q, files)} & tests.keys()
run = hit | (failed & tests.keys()) | pending
print(len(hit), len(tests), sum(tests[i] or 0 for i in hit), sum(d or 0 for d in tests.values()), len(failed), len(hit - failed), len(run), sum(tests[i] or 0 for i in run), len(pending))`

// WideShare is the share of a project's test time past which a narrowed
// run is wide: it runs about what the PR's CI runs whole anyway.
const WideShare = 0.5

// WideSeconds is the narrowed test time past which a run is wide however
// small its share: the PR's CI runs those tests too, so a long local run
// only delays the delivery.
const WideSeconds = 600

// Reach is what a testmon record says a run would select: the tests that
// executed a changed file, out of all the record holds, and the seconds
// each set took when last recorded. By file, so at most what testmon, which
// selects by method, would run.
type Reach struct {
	Tests, Total     int
	Seconds, AllTime float64
	// Failed is how many tests the record marks failed, which
	// pytest-testmon runs again whatever changed; Passing how many of Tests
	// it does not mark failed.
	Failed, Passing int
	// Selects is how many tests pytest-testmon would run, Tests, the
	// failed ones and the Pending ones, and SelectSeconds their last
	// recorded time (T256); Pending is how many tests the record holds as not
	// run yet, which have none (Counts, T299).
	Selects       int
	SelectSeconds float64
	Pending       int
}

// MostlyFailed is whether the record marks most of its tests failed, at
// least EnvFailureMin: what a run while the test services were down leaves
// (T255, L1725), and why every run then selects them all.
func (r Reach) MostlyFailed() bool {
	return r.Failed >= EnvFailureMin && 2*r.Failed > r.Total
}

// OnlyFailed is whether every test pytest-testmon would select is one the
// record marks failed: the change reaches none it marks passing.
func (r Reach) OnlyFailed() bool { return r.Failed > 0 && r.Passing == 0 }

// Wide is whether the run is wide: at least WideShare of the time, or more
// than WideSeconds.
func (r Reach) Wide() bool {
	return r.Seconds >= WideSeconds || (r.AllTime > 0 && r.Seconds >= WideShare*r.AllTime)
}

// String is what the change reaches as a note reads it: the tests that
// ran a changed file.
func (r Reach) String() string {
	return fmt.Sprintf("about %d of its %d tests, %s of %s by the last recorded durations", r.Tests, r.Total, minutes(r.Seconds), minutes(r.AllTime))
}

// Selection is the estimate of what pytest-testmon would run as a note reads
// it: the tests the change reaches and those the record marks failed, so it
// agrees with the note on the failed ones (T256).
func (r Reach) Selection() string {
	return fmt.Sprintf("about %d of its %d tests, %s of %s by the last recorded durations", r.Selects, r.Total, minutes(r.SelectSeconds), minutes(r.AllTime))
}

func minutes(s float64) string {
	if s < 60 {
		return fmt.Sprintf("%d s", int(s+0.5))
	}
	return fmt.Sprintf("%d min", int(s/60+0.5))
}

// Estimate is what pytest-testmon's run would take, by the durations the
// record holds: "14 min".
func (r Reach) Estimate() string { return minutes(r.SelectSeconds) }

// Long is whether the run is estimated past WideSeconds, the ten minutes
// past which a note names it before it starts (P40b E2).
func (r Reach) Long() bool { return r.SelectSeconds > WideSeconds }

// LongRun is what a run estimated past WideSeconds says before it starts
// (P40b E2): its estimated minutes and the files whose fingerprints select
// its tests, the largest reach first, at most three, as reachers names them
// (TestmonReachers); "" when the estimate is not past it. A run no file
// selects (only tests the record marks failed or holds as not run yet) names
// what the record holds of them.
func (r Reach) LongRun(reachers map[string][]string) string {
	if !r.Long() {
		return ""
	}
	type cause struct {
		file  string
		tests int
	}
	var causes []cause
	for f, tests := range reachers {
		if len(tests) > 0 {
			causes = append(causes, cause{f, len(tests)})
		}
	}
	slices.SortFunc(causes, func(a, b cause) int {
		if a.tests != b.tests {
			return b.tests - a.tests
		}
		return strings.Compare(a.file, b.file)
	})
	line := "pytest-testmon's run is estimated at " + r.Estimate()
	if len(causes) == 0 {
		return fmt.Sprintf("%s: the record marks %d tests failed and %d not run yet", line, r.Failed, r.Pending)
	}
	var said []string
	for _, c := range causes[:min(3, len(causes))] {
		said = append(said, fmt.Sprintf("%s reaches %d tests", c.file, c.tests))
	}
	return line + ": " + strings.Join(said, ", ")
}

// TestmonReach is what the record at data says a run in the environment env
// would select when files (relative to the record's rootdir, the
// repository's top level) changed: env's tests only, every test when env is
// "" (Env); ok is false when python3 cannot read the record.
func TestmonReach(data, env string, files []string) (Reach, bool) {
	out, found, err := queryRecord(testmonReach, data, append([]string{env}, files...)...)
	if !found || err != nil {
		return Reach{}, false
	}
	f := strings.Fields(string(out))
	if len(f) != 9 {
		return Reach{}, false
	}
	var r Reach
	var errs [9]error
	r.Tests, errs[0] = strconv.Atoi(f[0])
	r.Total, errs[1] = strconv.Atoi(f[1])
	r.Seconds, errs[2] = strconv.ParseFloat(f[2], 64)
	r.AllTime, errs[3] = strconv.ParseFloat(f[3], 64)
	r.Failed, errs[4] = strconv.Atoi(f[4])
	r.Passing, errs[5] = strconv.Atoi(f[5])
	r.Selects, errs[6] = strconv.Atoi(f[6])
	r.SelectSeconds, errs[7] = strconv.ParseFloat(f[7], 64)
	r.Pending, errs[8] = strconv.Atoi(f[8])
	for _, e := range errs {
		if e != nil {
			return Reach{}, false
		}
	}
	return r, true
}

// testFile is a pytest test module.
var testFile = lazyregexp.New(`^test_.*\.py$|_test\.py$`)

// OwnTests is the test modules a change since base touched in the project at
// projectPath, relative to that project, that still exist under root: what a
// wide run (WideShare) still runs here, the rest left to the PR's CI.
func OwnTests(root, projectPath string, changed []string) []string {
	var out []string
	for _, f := range changed {
		rel, err := filepath.Rel(projectPath, f)
		if err != nil || strings.HasPrefix(rel, "..") || !testFile.MatchString(filepath.Base(f)) {
			continue
		}
		if st, err := os.Stat(filepath.Join(root, f)); err == nil && !st.IsDir() {
			out = append(out, rel)
		}
	}
	return out
}

// AlwaysTests are the test modules of the project at projectPath that
// `executions_always` lists (paths or globs relative to the repository
// root), relative to that project, that exist under root and are not in
// own: a narrowed run runs them too, since a test that checks the whole
// project (every route, every permission) is reached by no change's own
// modules.
func AlwaysTests(root, projectPath string, always, own []string) []string {
	var out []string
	for _, pattern := range always {
		matches, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, abs := range matches {
			rel, err := filepath.Rel(filepath.Join(root, projectPath), abs)
			if err != nil || strings.HasPrefix(rel, "..") || slices.Contains(own, rel) || slices.Contains(out, rel) {
				continue
			}
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				out = append(out, rel)
			}
		}
	}
	return out
}

// OwnTestsCommand is a pytest test command narrowed to files, relative to
// its project: without testmon, and with `--no-cov` when the project runs
// pytest-cov, since coverage of a few modules would fail a coverage floor.
func OwnTestsCommand(command string, files []string, cov bool) string {
	out := command
	if cov {
		out += " --no-cov"
	}
	for _, f := range files {
		out += " " + shq(f)
	}
	return out
}

// TestmonModulesCommand is a pytest-testmon command (Precise) narrowed to
// files, test modules relative to its project: pytest collects only those,
// and pytest-testmon keeps only their tests its record marks affected.
func TestmonModulesCommand(precise string, files []string) string {
	out := precise
	for _, f := range files {
		out += " " + shq(f)
	}
	return out
}

// BothCommand is first and then second, second run even when first fails,
// exiting with the higher (worse) of their statuses: a wide step's modules
// run whole and its pytest-testmon part (T145c, L1191 H1), so the failures
// of both are reported in one pass. CommandParts reads it back.
func BothCommand(first, second string) string {
	return first + bothThen + second + bothEnd
}

const (
	bothThen = "; s1=$?; "
	bothEnd  = "; s2=$?; [ $s1 -gt $s2 ] && exit $s1; exit $s2"
)

// CommandParts is the test runs a command the engine wrote is made of, in
// order, and whether each runs whatever those before it did (BothCommand,
// or a single run) or only when they passed (an `&&` chain, as a document's
// readers before pytest-testmon). A pytest-testmon run (Precise) keeps the
// `mkdir -p` that makes its record's directory.
func CommandParts(command string) (parts []string, each bool) {
	if body, ok := strings.CutSuffix(command, bothEnd); ok {
		if first, second, ok := strings.Cut(body, bothThen); ok {
			return []string{first, second}, true
		}
	}
	for _, s := range strings.Split(command, " && ") {
		if n := len(parts); n > 0 && strings.HasPrefix(parts[n-1], "mkdir -p ") && !strings.Contains(parts[n-1], " && ") {
			parts[n-1] += " && " + s
			continue
		}
		parts = append(parts, s)
	}
	return parts, len(parts) == 1
}

// PytestCov is whether the Python project at dir declares pytest-cov in its
// pyproject.toml.
func PytestCov(dir string) bool {
	b, err := boundedfile.ReadFile(filepath.Join(dir, "pyproject.toml"))
	return err == nil && strings.Contains(string(b), "pytest-cov")
}

// NxAffected is an Nx workspace's run-many test command narrowed, for an
// affected run, to `nx affected` from the same base: the projects Nx's own
// graph reaches from the change, with uncommitted and untracked files, as Nx
// counts them when given a base alone. ok is false for any other command.
func NxAffected(command, base string) (string, bool) {
	m := nxRunMany.FindStringSubmatch(command)
	if m == nil {
		return "", false
	}
	return m[1] + "affected" + m[2] + " --base=" + shq(base), true
}

// VitestRelated is an `nx affected` test command narrowed, inside each
// project Nx selects, to the tests whose module graph reaches files
// (absolute paths, from RelatedFiles): Vitest's own `--related`, passed
// through Nx to every project's test executor, with `--passWithNoTests`
// since a project none of whose tests reach them has none to run. Only for
// a workspace whose tests are Vitest's (VitestOnly).
func VitestRelated(affected string, files []string) string {
	var b strings.Builder
	b.WriteString(affected + " -- --passWithNoTests")
	for _, f := range files {
		b.WriteString(" --related=" + shq(f))
	}
	return b.String()
}

// sourceFile is a JS or TS module, which Vitest's module graph tracks.
var sourceFile = lazyregexp.New(`\.(ts|tsx|mts|cts|js|jsx|mjs|cjs)$`)

// configFile is a tool's configuration (vite.config.ts, eslint.config.mjs):
// source by its extension, read by no test's module graph.
var configFile = lazyregexp.New(`(^|[./])config\.[a-z]+$`)

// componentFile is an Angular component's template or style, which Vitest's
// module graph does not track: a changed template selects no test.
var componentFile = lazyregexp.New(`\.(html|css|scss|sass|less)$`)

// maxRelated bounds the files RelatedFiles names, which become arguments.
const maxRelated = 200

// RelatedFiles is the files, absolute, through which Vitest's module graph
// reaches the tests a change since base touches: each changed file under
// root (relative to it, as ChangedSince gives them) but the change's record
// (openspec/) that is JS or TS source and not configuration, and for a
// template or a style, the component beside it (x.component.html is
// x.component.ts's). False when any changed file is neither, is gone, or
// has no such component, when nothing changed, and past maxRelated files:
// Nx then runs every affected project whole.
func RelatedFiles(root string, changed []string) ([]string, bool) {
	var out []string
	for _, f := range changed {
		if layout.For(root).Ignored(f) {
			continue
		}
		base := filepath.Base(f)
		switch {
		case sourceFile.MatchString(base) && !configFile.MatchString(base):
		case componentFile.MatchString(base):
			f = componentFile.ReplaceAllString(f, ".ts")
		default:
			return nil, false
		}
		abs := filepath.Join(root, f)
		if st, err := os.Stat(abs); err != nil || st.IsDir() {
			return nil, false
		}
		if !slices.Contains(out, abs) {
			out = append(out, abs)
		}
	}
	return out, len(out) > 0 && len(out) <= maxRelated
}

// VitestOnly is whether the workspace at dir tests with Vitest and not Jest:
// its package.json lists vitest and no jest, since Nx hands `--related` to
// every project's executor and Jest does not take it.
func VitestOnly(dir string) bool {
	b, err := boundedfile.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Dependencies, DevDependencies map[string]string
	}
	if json.Unmarshal(b, &pkg) != nil {
		return false
	}
	has := func(name string) bool {
		_, a := pkg.Dependencies[name]
		_, b := pkg.DevDependencies[name]
		return a || b
	}
	return has("vitest") && !has("jest")
}

// nxRunMany is `[npx [--no-install]] nx run-many -t test` and whatever follows.
var nxRunMany = lazyregexp.New(`^(\s*(?:npx\s+(?:--no-install\s+)?)?nx\s+)run-many(\s+(?:-t|--target[=\s]|--targets[=\s])\s*test\b.*)$`)

// uvRun is the leading `uv run`, which Precise rewrites; the rest of the
// command stays as written, quoting included.
var uvRun = lazyregexp.New(`^\s*uv\s+run\s+`)

// shq is s quoted for sh.
func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// prose are the extensions of documentation: text no code imports, which
// pytest-testmon cannot track and no build compiles.
var prose = []string{".md", ".mdx", ".rst", ".adoc"}

// Prose is whether the changed file f is documentation.
func Prose(f string) bool {
	return slices.Contains(prose, strings.ToLower(filepath.Ext(f)))
}

// readerFile is a test module a reader of documentation can be: pytest's,
// or a JavaScript or TypeScript test.
var readerFile = lazyregexp.New(`^test_.*\.py$|_test\.py$|\.(?:test|spec)\.[cm]?[jt]sx?$`)

// skippedDirs are the directories a search for readers never enters.
var skippedDirs = []string{".git", ".hg", ".svn", ".venv", "venv", "node_modules", "__pycache__", ".mypy_cache", ".pytest_cache", ".ruff_cache", "dist", "build"}

// ProseReaders is the test modules of the project at projectPath, relative
// to it, whose source names one of the changed documentation files docs
// (paths relative to root) by its file name: a test that reads a document
// (one that checks the docs list every route), which no coverage tool sees.
// A document inside one of projects is read only by that project's tests,
// so another project's own README.md is not taken for it; one outside every
// project, by any project's. A test module inside a candidate nested in
// projectPath (a project with a test command of its own) is that project's,
// not projectPath's (testModules).
func ProseReaders(root, projectPath string, docs, projects, candidates []string) []string {
	var names []string
	for _, d := range docs {
		if o := owner(d, projects); Prose(d) && (o == "" || o == projectPath) {
			names = append(names, filepath.Base(d))
		}
	}
	if len(names) == 0 {
		return nil
	}
	var out []string
	testModules(root, projectPath, candidates, func(rel, src string) {
		if slices.ContainsFunc(names, func(n string) bool { return strings.Contains(src, n) }) {
			out = append(out, rel)
		}
	})
	return out
}

// maxReaderBytes bounds the test modules a search for readers reads: a larger
// file is generated data, not a test that names a path.
const maxReaderBytes = boundedfile.ReaderModuleLimit

// testModules calls fn with each test module of the project at projectPath
// that can be a reader (readerFile): its path relative to the project, and
// its source. A test module belongs to the deepest of candidates (the
// projects with a test command of their own) that holds it: the folder of a
// candidate nested in projectPath (any other, for the root `.`) is never
// entered (T291), while a nested project with no test command of its own
// stays projectPath's, whose tests may run its test modules (a workspace
// root whose testpaths name a member's tests, L75 B1).
func testModules(root, projectPath string, candidates []string, fn func(rel, src string)) {
	dir := filepath.Join(root, projectPath)
	nested := map[string]bool{}
	for _, p := range candidates {
		if p != projectPath && p != "." && (projectPath == "." || strings.HasPrefix(p, projectPath+"/")) {
			nested[filepath.Join(root, p)] = true
		}
	}
	_ = filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			if path != dir && (slices.Contains(skippedDirs, e.Name()) || nested[path]) {
				return filepath.SkipDir
			}
			return nil
		}
		if !readerFile.MatchString(e.Name()) {
			return nil
		}
		if info, err := e.Info(); err != nil || info.Size() > maxReaderBytes {
			return nil
		}
		b, err := boundedfile.ReadFile(path)
		if err != nil {
			return nil
		}
		if rel, err := filepath.Rel(dir, path); err == nil {
			fn(rel, string(b))
		}
		return nil
	})
}

// sourceRef is a whole reference to a changed source file in a test
// module's source (T145, L1174 E3): its path relative to the root, that
// path without its extension (bare), or, for a Python module, its import
// path.
type sourceRef struct {
	s      string
	dotted bool
	bare   bool
}

// sourcePaths is the whole references by which a test module of another
// project names the changed source file f (relative to the root) of the
// project owner: f itself; for a Python module its import path relative to
// owner, a `src/` layout's `src.` dropped (app/routers/items.py is
// app.routers.items), when that has at least two segments; for any other
// source, f without its extension, as a JS/TS import names it
// (`../svc_a/src/x` for svc_a/src/x.ts, T145c H3), when that has at least
// two segments. A fragment of any (a directory such as `tests/unit/` or
// `app/routers/`, a bare file name, a package) names nothing: a comment in
// many projects carries one.
func sourcePaths(f, owner string) []sourceRef {
	f = filepath.ToSlash(f)
	out := []sourceRef{{s: f}}
	mod, ok := strings.CutSuffix(f, ".py")
	if !ok {
		stem := strings.TrimSuffix(f, path.Ext(f))
		if stem != f && strings.Contains(stem, "/") && !strings.HasSuffix(stem, "/") {
			out = append(out, sourceRef{s: stem, bare: true})
		}
		return out
	}
	if path.Base(mod) == "__init__" {
		return out
	}
	if owner != "" {
		mod, ok = strings.CutPrefix(mod, owner+"/")
		if !ok {
			return out
		}
	}
	mod = strings.TrimPrefix(mod, "src/")
	if strings.Contains(mod, "/") && pyModule.MatchString(mod) {
		out = append(out, sourceRef{s: strings.ReplaceAll(mod, "/", "."), dotted: true})
	}
	return out
}

// pyModule is a module path whose segments are Python identifiers.
var pyModule = lazyregexp.New(`^[A-Za-z_][A-Za-z0-9_]*(/[A-Za-z_][A-Za-z0-9_]*)+$`)

// in is whether src names r whole: not inside a longer name. A path may
// follow a `/` (`../lib/app/x.py`) or a quote and is not followed by more of
// a name (`x.pyc`), nor, without its extension, by an extension
// (`lib/src/x.test`); an import path is not inside a longer dotted name, but
// for a name under it (`app.routers.items.ITEMS`).
//
// home is whether the name, read from the reading test's own project,
// resolves there (T291): a path that starts where it is named (no `/`
// before it) and an import path then name the test's own file, never the
// changed one. A path after a `/` (`../lib/x.py`, an absolute one) points
// out of the project, so home is not asked.
func (r sourceRef) in(src string, home func() bool) bool {
	before := func(c byte) bool { return isNameByte(c) || c == '.' || c == '-' }
	after := func(c byte) bool { return isNameByte(c) || c == '/' || c == '-' || r.bare && c == '.' }
	if r.dotted {
		before = func(c byte) bool { return isNameByte(c) || c == '.' || c == '/' }
		after = isNameByte
	}
	for i := 0; ; {
		j := strings.Index(src[i:], r.s)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(r.s)
		if (start == 0 || !before(src[start-1])) && (end == len(src) || !after(src[end])) {
			if !r.dotted && start > 0 && src[start-1] == '/' || !home() {
				return true
			}
			if r.dotted {
				return false
			}
		}
		i = start + 1
	}
}

// ownFile is whether rel, relative to the project at projectPath, is a
// file of that project: it exists, and no project nested in it holds it.
func ownFile(root, projectPath, rel string, projects []string) bool {
	f := path.Join(projectPath, rel)
	if st, err := os.Stat(filepath.Join(root, f)); err != nil || st.IsDir() {
		return false
	}
	o := owner(f, projects)
	return o == projectPath || projectPath == "." && o == ""
}

// homeOf is whether r, named by the test module reader (relative to the
// project at projectPath), resolves inside that project (T291): a path, as a
// file there (a stem with the changed file's extension ext); an import path,
// as that exact module there or under its `src/`, or under a top-level
// regular package of its own (one with an `__init__.py`) that the reader is
// itself inside: a test in its own `tests` package imports
// `tests.integration.helper` from that package, never another project's.
// A same-named package the reader is not inside is no proof (a test may put
// another project first on sys.path, L75 B2): an import whose exact module
// is not at home points across.
func (r sourceRef) homeOf(root, projectPath, reader, ext string, projects []string) bool {
	own := func(rel string) bool { return ownFile(root, projectPath, rel, projects) }
	if !r.dotted {
		if r.bare {
			return own(r.s + ext)
		}
		return own(r.s)
	}
	mod := strings.ReplaceAll(r.s, ".", "/")
	top, _, _ := strings.Cut(mod, "/")
	reader = filepath.ToSlash(reader)
	for _, base := range []string{"", "src/"} {
		if own(base+mod+".py") || own(base+mod+"/__init__.py") || strings.HasPrefix(reader, base+top+"/") && own(base+top+"/__init__.py") {
			return true
		}
	}
	return false
}

// leading is the first n segments of the relative path rel, slash-separated.
func leading(rel string, n int) string {
	parts := strings.SplitN(filepath.ToSlash(rel), "/", n+1)
	return strings.Join(parts[:min(n, len(parts))], "/")
}

// isNameByte is a letter, digit, or underscore.
func isNameByte(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// SourceReaders is, for each candidate, the changed source files (keys of
// owners, relative to the root, each mapped to its owning project) that one
// of the candidate's test modules names whole (sourcePaths): a test that
// reads another project's files (an infrastructure check over a backend's
// routers), which no manifest dependency declares. A project's own files are
// never counted for it, and neither is a name that resolves inside the
// candidate (homeOf): its own `tests/integration/helper.py` beside another
// project's of the same name (T291). projects is every project path, each
// one's files its own (ownFile); the candidates' test modules are their own
// (testModules). Each candidate's test modules are read once.
func SourceReaders(root string, candidates, projects []string, owners map[string]string) map[string][]string {
	if len(owners) == 0 {
		return nil
	}
	files := make([]string, 0, len(owners))
	for f := range owners {
		files = append(files, f)
	}
	slices.Sort(files)
	frags := map[string][]sourceRef{}
	for _, f := range files {
		frags[f] = sourcePaths(f, owners[f])
	}
	out := map[string][]string{}
	for _, c := range candidates {
		var foreign []string
		for _, f := range files {
			if owners[f] != c {
				foreign = append(foreign, f)
			}
		}
		if len(foreign) == 0 {
			continue
		}
		read := map[string]bool{}
		// Whether a name resolves at home is asked at most once per name.
		homes := map[string]bool{}
		testModules(root, c, candidates, func(rel, src string) {
			for _, f := range foreign {
				if read[f] {
					continue
				}
				read[f] = slices.ContainsFunc(frags[f], func(r sourceRef) bool {
					return r.in(src, func() bool {
						// The package clause depends on the reader's first
						// two segments (its own package, or src/'s).
						key := r.s + "\x00" + path.Ext(f) + "\x00" + leading(rel, 2)
						h, ok := homes[key]
						if !ok {
							h = r.homeOf(root, c, rel, path.Ext(f), projects)
							homes[key] = h
						}
						return h
					})
				})
			}
		})
		for _, f := range foreign {
			if read[f] {
				out[c] = append(out[c], f)
			}
		}
	}
	return out
}
