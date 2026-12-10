// T255: the pytest-testmon record shared by every worktree of a repository,
// and a record that cannot converge (odd/tasks/t255.md S1, L1724, L1725).
//
// Each worktree (one per change, removed after) narrows from one record per
// repository and project; a run writes a private copy and replaces the
// record only when pytest ran to its end (1, 2); a worktree's own record
// from before is adopted (3); a project with no record is named, with its
// tests, before it runs whole (4); a run whose failures are the
// environment's keeps no record (5); a record that marks most tests failed
// is named with the command that drops it (6); and a run that has to end
// once for the record to narrow gets a longer deadline, while a cut run
// says how far it got (7).
//
// No pytest runs here but in the last test, which needs uv and
// pytest-testmon offline: the fake uv of executions_unit_run_test.go.
package executions

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// leftBeside is what a run left in the records' folder but the records.
func leftBeside(t *testing.T, p *lddtest.PytestProject) []string {
	t.Helper()
	var out []string
	entries, _ := os.ReadDir(filepath.Dir(p.Data))
	for _, e := range entries {
		if n := filepath.Join(filepath.Dir(p.Data), e.Name()); n != p.Data && n != p.Legacy {
			out = append(out, e.Name())
		}
	}
	return out
}

// T255 (1, 2; L1724): a new worktree of the repository narrows from the
// record another worktree built, instead of running every test of each
// affected project once to build its own; its run works on a private copy
// of the record, which replaces it when pytest ran to its end.
func TestExecutionsASecondWorktreeNarrowsFromTheSharedRecord(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0, "the main checkout builds the record")
	built := p.Shared(t)

	wt := p.Worktree(t)
	command, tests, notes := wt.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, wt.Narrowed(), "the second worktree narrows from the shared record")
	lddtest.Equal(t, tests, "testmon")
	lddtest.NoMatch(t, notes, `no record`)

	other := p.OtherRecord(t, 0)
	r := wt.Jhon(t, []string{"FAKE_UV_RECORD=" + other}, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, wt.Calls(t)[1:], []string{p.Data + ".run|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon --rootdir=" + wt.Root + envArgs},
		"pytest-testmon ran once, narrowed, on a private copy of the shared record")
	if p.Shared(t) == built {
		t.Error("the run that ended did not replace the shared record")
	}
	b, _ := os.ReadFile(other)
	lddtest.Equal(t, p.Shared(t), string(b), "the shared record is the run's")
	lddtest.Equal(t, leftBeside(t, p), []string(nil), "no private copy is left")
	command, _, _ = p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, p.Narrowed(), "the main checkout narrows from the same record")
}

// T255 (2): a run that did not end (pytest interrupted, exit 2, or cut by
// its deadline) leaves the shared record as it was.
func TestExecutionsARunThatDidNotEndLeavesTheSharedRecord(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0)
	built := p.Shared(t)
	other := p.OtherRecord(t, 0)
	for _, c := range []struct {
		name string
		env  []string
		args []string
	}{
		{"interrupted", []string{"FAKE_UV_EXIT=2"}, nil},
		{"cut by its deadline", []string{"FAKE_UV_SLEEP=30"}, []string{"--timeout", "0.01"}},
	} {
		r := p.Jhon(t, append([]string{"FAKE_UV_RECORD=" + other}, c.env...), append([]string{"executions", "run", "c1", "--affected", "base", "--json"}, c.args...)...)
		lddtest.Equal(t, r.Code, 1, c.name, r.Out())
		lddtest.Equal(t, p.Calls(t)[len(p.Calls(t))-1], p.Data+".run|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon --rootdir="+p.Root+envArgs, c.name)
		lddtest.Equal(t, p.Shared(t), built, c.name+": the shared record is as it was")
		lddtest.Equal(t, leftBeside(t, p), []string(nil), c.name+": no private copy is left")
	}
}

// T255 (3): a worktree's own record from before the shared one is adopted
// when the shared one is missing: copied, the old one left where it was.
// T256 (L1726): by a run, never a dry run, which writes nothing at all and
// reads the old record as the run will.
func TestExecutionsAdoptsTheWorktreesOwnRecord(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	b, err := os.ReadFile(p.Made)
	if err != nil {
		t.Fatal(err)
	}
	support.Write(t, filepath.Dir(p.Legacy), map[string]string{filepath.Base(p.Legacy): string(b)})
	before := p.Untouched(t)
	command, tests, _ := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, p.Narrowed(), "the old record narrows")
	lddtest.Equal(t, tests, "testmon")
	human := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--dry-run")
	lddtest.Equal(t, human.Code, 0, human.Out())
	// The command quoted as a line that runs it (T317): its paths' own quotes
	// stay its own.
	lddtest.Match(t, human.Stdout, `(?m)^would run  lib: sh -c `+regexp.QuoteMeta(lddtest.DryRunQuote(p.Narrowed())))
	lddtest.Equal(t, p.Untouched(t), before, "a dry run writes nothing")
	lddtest.Equal(t, lddtest.Exists(p.Data), false, "a dry run adopts nothing")

	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, p.Calls(t), []string{p.Data + ".run|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon --rootdir=" + p.Root + envArgs}, "the run narrows from the adopted record")
	lddtest.Equal(t, p.Shared(t), string(b), "the shared record is a copy of it")
	lddtest.Equal(t, lddtest.Exists(p.Legacy), true, "the old record is left where it was")
}

// T256 (L1726, L1728): what a killed jhon left beside the records (a
// private copy, a first run's file) is swept by the next run, its lock being
// held by no one, and the record the run publishes is 0644, readable by
// every worktree. The killed run leaves nothing in its TMPDIR either (T267
// S3): the file a parallel project's output is held in has no name.
func TestExecutionsSweepsWhatAKilledRunLeftAndPublishesTheRecord0644(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0)
	// A run killed (SIGKILL) while pytest runs leaves its private copy and
	// its lock, which the kernel let go.
	killed := exec.Command(support.Bin(t), "executions", "run", "c1", "--affected", "base", "--json")
	tmp := lddtest.Temp(t)
	killed.Dir, killed.Env = p.Root, support.Env(append(append([]string{}, p.Env...), "FAKE_UV_SLEEP=3", "TMPDIR="+tmp)...)
	if err := killed.Start(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(30 * time.Second); !slices.ContainsFunc(leftBeside(t, p), func(n string) bool { return strings.HasSuffix(n, ".run") }); {
		if time.Now().After(end) {
			t.Fatal("the run made no private copy")
		}
		time.Sleep(50 * time.Millisecond)
	}
	killed.Process.Kill()
	killed.Wait()
	lddtest.Match(t, strings.Join(leftBeside(t, p), " "), `^\S+\.db\.[0-9]+-[0-9]+\.run \S+\.db\.[0-9]+-[0-9]+\.run\.lock$`, "what the killed run left")
	if left, _ := os.ReadDir(tmp); len(left) > 0 {
		t.Errorf("the killed run left %s in its TMPDIR", left)
	}
	// The command the killed run started holds the copy's lock while it
	// lives (T299): the fake uv's sleep outlives the jhon it ran under.
	copies, _ := filepath.Glob(p.Data + ".*.run")
	for _, c := range copies {
		lockFree(t, c)
	}
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, leftBeside(t, p), []string(nil), "the killed run's files are swept")
	st, err := os.Stat(p.Data)
	if err != nil {
		t.Fatal(err)
	}
	lddtest.Equal(t, st.Mode().Perm(), os.FileMode(0o644), "the published record's mode")
}

// T256 (L1726): a run that names its deadline (--timeout) gives a first run
// no deadline of its own: `deadline_minutes` is absent, not 0.
func TestExecutionsFirstRunDeadlineIsAbsentWithATimeout(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--dry-run", "--json", "--timeout", "5")
	lddtest.Equal(t, r.Code, 0, r.Out())
	var out struct {
		Projects []struct {
			Project  string
			FirstRun map[string]any `json:"first_run"`
		}
	}
	if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
		t.Fatal(err, r.Stdout)
	}
	var first map[string]any
	for _, pp := range out.Projects {
		if pp.Project == "lib" {
			first = pp.FirstRun
		}
	}
	lddtest.Equal(t, first, map[string]any{"record": "none", "tests": 1.0, "modules": 1.0}, "first_run with --timeout")
}

// T256 (L1726): the estimate of what pytest-testmon would run counts the
// tests its record marks failed, which it runs again whatever changed, so it
// agrees with the note on them.
func TestExecutionsEstimateCountsTheFailedTests(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.WriteRecord(t, p.Data, 3)
	out := p.PlanJSON(t, "--affected", "base")
	notes := strings.Join(out.Notes, "\n")
	lddtest.Match(t, notes, `(?m)^lib: every test pytest-testmon selects is one its record marks failed \(3\)`)
	lddtest.Match(t, notes, `(?m)^lib: pytest-testmon would run about 3 of its 10 tests, 18 s of 1 min by the last recorded durations$`)
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--dry-run", "--json")
	var est struct {
		Projects []struct {
			Project  string
			Estimate *struct{ Tests, Total int } `json:"estimate"`
		}
	}
	if err := json.Unmarshal([]byte(r.Stdout), &est); err != nil {
		t.Fatal(err, r.Stdout)
	}
	got := ""
	for _, pp := range est.Projects {
		if pp.Project == "lib" && pp.Estimate != nil {
			got = strconv.Itoa(pp.Estimate.Tests) + "/" + strconv.Itoa(pp.Estimate.Total)
		}
	}
	lddtest.Equal(t, got, "3/10", "the estimate as data")
}

// T256 (L1726): a refusal a passing test logged (a client that retries) is
// not the failures' cause: with tests passing and the refusal outside the
// failures, the record is kept.
func TestExecutionsKeepsTheRecordWhenARefusalIsNotTheFailures(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0)
	failed := p.OtherRecord(t, 1)
	say := `WARNING  client:retry.py:12 Connection refused, retrying\n==================== FAILURES ====================\nE   assert 1 == 2\n==== 1 failed, 9 passed in 0.20s ====`
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + failed, "FAKE_UV_EXIT=1", "FAKE_UV_SAY=" + say}, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.NoMatch(t, r.Stderr, `not kept`)
	b, _ := os.ReadFile(failed)
	lddtest.Equal(t, p.Shared(t), string(b), "the run's record is kept")
}

// T255 verify, T256 (L1726): `jhon executions forget` drops the shared
// record and every worktree's own from before, and only its project's: an
// odd name (a path into or out of a project, another project, a
// non-pytest one) is refused and drops nothing.
func TestExecutionsForgetDropsEveryWorktreesRecordAndRefusesOtherNames(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	wt := p.Worktree(t)
	cache := filepath.Dir(filepath.Dir(filepath.Dir(p.Data)))
	wtLegacy := lddtest.TestmonData(cache, wt.Root, "lib")
	others := []string{lddtest.TestmonData(cache, filepath.Join(p.Root, ".git"), "app"), lddtest.TestmonData(cache, filepath.Join(p.Root, ".git"), "lib/tests"),
		lddtest.TestmonData(cache, filepath.Join(lddtest.Temp(t), ".git"), "lib")}
	all := append([]string{p.Data, p.Legacy, wtLegacy}, others...)
	for _, f := range all {
		lddtest.WriteRecord(t, f, 10)
	}
	for _, name := range []string{"../lib", "lib/tests", "./lib", "lib/..", ".", "app", "LIB", wt.Root + "/lib", ""} {
		r := wt.Jhon(t, nil, "executions", "forget", name)
		lddtest.Equal(t, r.Code, 2, name, r.Out())
		lddtest.Equal(t, r.Stderr, "jhon executions forget: "+name+" is not a uv-run pytest project here: lib\n", name)
		for _, f := range all {
			lddtest.Equal(t, lddtest.Exists(f), true, name+": "+f+" is kept")
		}
	}
	r := wt.Jhon(t, nil, "executions", "forget", "lib")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, []bool{lddtest.Exists(p.Data), lddtest.Exists(p.Legacy), lddtest.Exists(wtLegacy)}, []bool{false, false, false}, "the shared record and every worktree's own")
	for _, f := range others {
		lddtest.Equal(t, lddtest.Exists(f), true, f+": another project's or repository's record is kept")
	}
}

// T255 (4; L1723): a project with no usable record runs all its tests once:
// the dry run names it with how many tests it has, and the run says so
// before it starts.
func TestExecutionsNamesAProjectWithNoRecordAndItsTests(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	support.Write(t, p.Root, map[string]string{"lib/tests/test_more.py": "def test_a():\n    pass\n\n\nclass TestB:\n    async def test_b(self):\n        pass\n"})
	out := p.PlanJSON(t, "--affected", "base")
	lddtest.Match(t, strings.Join(out.Notes, "\n"), `(?m)^lib: pytest-testmon has no record of it yet, so all its tests run once \(3 test functions in 2 modules\) and become its record, under the first-run deadline of 180 min; later runs are narrowed$`)
	lddtest.NoMatch(t, strings.Join(out.Notes, "\n"), `every test runs once`)
	var first string
	for _, pp := range out.Projects {
		if pp.Project == "lib" && pp.FirstRun != nil {
			first = pp.FirstRun.Record + " " + strconv.Itoa(pp.FirstRun.Tests) + " " + strconv.Itoa(pp.FirstRun.Modules) + " " + strconv.FormatFloat(pp.FirstRun.DeadlineMinutes, 'f', -1, 64)
		}
	}
	lddtest.Equal(t, first, "none 3 2 180", "the panel reads it as data")

	human := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--dry-run")
	lddtest.Equal(t, human.Code, 0, human.Out())
	lddtest.Match(t, human.Stdout, `(?m)^note  lib: pytest-testmon has no record of it yet, so all its tests run once \(3 test functions in 2 modules\)`)

	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^\.\.\. lib: pytest-testmon has no record of it yet, so all its tests run once \(3 test functions in 2 modules\) and become its record, under the first-run deadline of 180 min; later runs are narrowed\n==> lib: `)
}

// envFailed is what pytest says when every test failed: the test services
// were down.
const envFailed = `==== 577 failed, 2 warnings in 5100.12s (1:25:00) ====`

// refusedNote is what a run says of a record it does not keep.
const refusedNote = `lib: the record pytest-testmon wrote in this run is not kept: every one of its 577 tests failed, which points at the test environment, not the change: are the test services (a database, a cache) up? The record stays as it was`

// T255 (5; L1725): a run whose failures are the test environment's (every
// test failing, a service refusing the connection) does not replace the
// record: a record that marks every test failed makes every later run run
// them all. A first run's builds none, and is not taken for a cut one.
func TestExecutionsKeepsNoRecordOfARunWhoseServicesWereDown(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0)
	built := p.Shared(t)
	failed := p.OtherRecord(t, 10)
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + failed, "FAKE_UV_EXIT=1", "FAKE_UV_SAY=" + envFailed}, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stderr, `(?m)^\.\.\. `+regexp.QuoteMeta(refusedNote)+`$`)
	lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), `(?m)^`+regexp.QuoteMeta(refusedNote)+`$`)
	lddtest.Equal(t, p.Shared(t), built, "the shared record is as it was")
	lddtest.Equal(t, leftBeside(t, p), []string(nil))

	refused := "FAILED tests/test_util.py::test_x - psycopg.OperationalError: connection failed: Connection refused"
	r = p.Jhon(t, []string{"FAKE_UV_RECORD=" + failed, "FAKE_UV_EXIT=1", "FAKE_UV_SAY=" + refused + "\n==== 1 failed in 0.20s ===="}, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stderr, `(?m)^\.\.\. lib: the record pytest-testmon wrote in this run is not kept: its output says a test service refused the connection \(`+regexp.QuoteMeta(refused)+`\), which points at the test environment`)
	lddtest.Equal(t, p.Shared(t), built, "the shared record is as it was")

	// A unit's RED, a few tests failing, is the change's: its record is kept.
	r = p.Jhon(t, []string{"FAKE_UV_RECORD=" + failed, "FAKE_UV_EXIT=1", "FAKE_UV_SAY===== 1 failed in 0.20s ===="}, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.NoMatch(t, r.Stderr, `not kept`)
	b, _ := os.ReadFile(failed)
	lddtest.Equal(t, p.Shared(t), string(b), "a RED run's record is kept")

	// A first run whose services were down builds no record, and the next
	// run tries again: it is not a first run cut by its deadline.
	q := lddtest.NewPytestProject(t)
	r = q.Jhon(t, []string{"FAKE_UV_EXIT=1", "FAKE_UV_SAY=" + envFailed}, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stderr, `(?m)^\.\.\. `+regexp.QuoteMeta(refusedNote)+`$`)
	lddtest.Equal(t, lddtest.Exists(q.Data), false, "no record is built")
	command, _, _ := q.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, q.Collecting(), "the next run builds it")
	lddtest.Equal(t, leftBeside(t, q), []string(nil))

	// prime, too.
	r = q.Jhon(t, []string{"FAKE_UV_EXIT=1", "FAKE_UV_SAY=" + envFailed}, "executions", "prime")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^<== lib: exit 1; no record was kept: every one of its 577 tests failed, which points at the test environment, not the change: are the test services \(a database, a cache\) up\?$`)
	lddtest.Equal(t, lddtest.Exists(q.Data), false)
}

// mostlyFailedNote is what a run says of a record that marks most of lib's
// tests failed.
const mostlyFailedNote = "lib: pytest-testmon's record marks 10 of its 10 tests failed, and pytest-testmon runs every failed test again whatever changed: a run while the test services were down (connection refused) leaves such a record; with them up, a run that ends repairs it, or `jhon executions forget lib` drops it and the next run builds it again"

// T255 (6; L1725): a record that marks most tests failed, so every run runs
// them all whatever changed, is named in the dry run and the run, with its
// cause and `jhon executions forget`, which drops it.
func TestExecutionsNamesARecordThatMarksMostTestsFailed(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.WriteRecord(t, p.Data, 10)
	out := p.PlanJSON(t, "--affected", "base")
	lddtest.Match(t, strings.Join(out.Notes, "\n"), `(?m)^`+regexp.QuoteMeta(mostlyFailedNote)+`$`)
	var marks string
	for _, pp := range out.Projects {
		if pp.Project == "lib" && pp.FailedMarks != nil {
			marks = strconv.Itoa(pp.FailedMarks.Failed) + "/" + strconv.Itoa(pp.FailedMarks.Total)
		}
	}
	lddtest.Equal(t, marks, "10/10")
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^\.\.\. `+regexp.QuoteMeta(mostlyFailedNote)+`\n(?:\.\.\. [^\n]*\n)*==> lib: `)

	// A record with a few failed tests is a change's RED, not named.
	lddtest.WriteRecord(t, p.Data, 2)
	lddtest.NoMatch(t, strings.Join(p.PlanJSON(t, "--affected", "base").Notes, "\n"), `forget`)

	// forget drops the record, and the worktree's own from before, which
	// would otherwise be adopted again.
	lddtest.WriteRecord(t, p.Data, 10)
	lddtest.WriteRecord(t, p.Legacy, 10)
	r = p.Jhon(t, nil, "executions", "forget", "lib")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, r.Stdout, "jhon executions forget: lib's pytest-testmon record is dropped ("+p.Data+"); the next affected run builds it again, every test once\n")
	lddtest.Equal(t, []bool{lddtest.Exists(p.Data), lddtest.Exists(p.Legacy)}, []bool{false, false})
	command, _, _ := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, p.Collecting(), "the next run builds the record")

	r = p.Jhon(t, nil, "executions", "forget", "lib")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, r.Stdout, "jhon executions forget: lib has no pytest-testmon record; nothing to drop\n")
	for _, bad := range [][]string{{"forget"}, {"forget", "lib", "extra"}, {"forget", "--root"}} {
		r := p.Jhon(t, nil, append([]string{"executions"}, bad...)...)
		lddtest.Equal(t, r.Code, 2, bad)
		lddtest.Match(t, r.Stderr, `usage: jhon executions forget <project> \[--root <project>\]`, bad)
	}
	r = p.Jhon(t, nil, "executions", "forget", "ghost")
	lddtest.Equal(t, r.Code, 2, r.Out())
	lddtest.Equal(t, r.Stderr, "jhon executions forget: ghost is not a uv-run pytest project here: lib\n")
	lddtest.Match(t, lddtest.JhonGit(t, p.Root, "help").Stdout, `(?m)^  jhon executions forget <project> \[--root <project>\]$`)
}

// T255 (7; L1725): a run that has to end once for the record to narrow (a
// first run, or one whose every selected test is one the record marks
// failed) gets the first-run deadline when the run names none; an explicit
// --timeout wins. A run cut by its deadline says how far it got.
func TestExecutionsARunThatHasToEndOnceGetsTheFirstRunDeadline(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	deadline := func(args ...string) float64 {
		for _, s := range p.PlanJSON(t, append([]string{"--affected", "base"}, args...)...).Plan {
			if s.Project == "lib" && s.Kind == "" {
				return s.TimeoutMinutes
			}
		}
		return -1
	}
	lddtest.Equal(t, deadline(), 180.0, "a first run")
	lddtest.Equal(t, deadline("--timeout", "5"), 0.0, "an explicit --timeout wins: the run's own")
	human := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--dry-run")
	lddtest.Match(t, human.Stdout, `(?m)^would run  lib: sh -c '[^\n]*--testmon-noselect[^\n]*'  \(cwd [^;]+; [^;]+; deadline 180 min\)$`)

	lddtest.WriteRecord(t, p.Data, 3)
	out := p.PlanJSON(t, "--affected", "base")
	lddtest.Equal(t, deadline(), 180.0, "every selected test is one the record marks failed")
	lddtest.Match(t, strings.Join(out.Notes, "\n"), `(?m)^lib: every test pytest-testmon selects is one its record marks failed \(3\), so it runs under the first-run deadline of 180 min: once it ends, the record narrows again$`)
	lddtest.Equal(t, deadline("--timeout", "5"), 0.0)
	lddtest.WriteRecord(t, p.Data, 0)
	lddtest.Equal(t, deadline(), 0.0, "a record with no failed test: the run's deadline")

	// A cut run says how far pytest got, and that the next run selects the
	// same tests again.
	lddtest.WriteRecord(t, p.Data, 3)
	say := `collected 605 items / 28 deselected / 577 selected\ntests/test_a.py ....F...    [ 12%]\ntests/test_b.py ....        [ 24%]`
	r := p.Jhon(t, []string{"FAKE_UV_SAY=" + say, "FAKE_UV_SLEEP=30"}, "executions", "run", "c1", "--affected", "base", "--json", "--timeout", "0.01")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stderr, `(?m)^<== lib: timeout after 0\.01 min; its process group was killed; pytest got through about 138 of its 577 selected tests \(24%\)$`)
	lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), `(?m)^lib: cut at its 0\.01 min deadline after pytest got through about 138 of its 577 selected tests \(24%\): pytest-testmon writes its record only at a run's end, so the next run selects the same tests again; give it a longer --timeout <minutes>$`)

	// prime builds first records under the first-run deadline too, and an
	// explicit --timeout wins there as well.
	q := lddtest.NewPytestProject(t)
	r = q.Jhon(t, nil, "executions", "prime")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `^jhon executions prime: each first run's deadline is 180 min \(--timeout sets another\)\n==> lib: `)
	os.Remove(q.Data)
	r = q.Jhon(t, nil, "executions", "prime", "--timeout", "5")
	lddtest.Match(t, r.Stdout, `^jhon executions prime: each first run's deadline is 5 min \(--timeout sets another\)\n==> lib: `)
}
