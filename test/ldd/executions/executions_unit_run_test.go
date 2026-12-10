// A unit's test run and the pytest-testmon record it needs (T133, L1003).
//
// A pytest project with no usable record runs whole once, collecting into
// Jhon's record (E1); a first run its deadline cut is not tried again on
// every run (E2); `jhon executions prime` builds the missing records (E3); a
// baseless `--affected` is what changed since the change's last passing run
// (E4); and a slice's close and a delivery need the wide run (E5).
//
// No pytest runs here: `uv` is a script on PATH that records its arguments
// and the record it was told to write, writes one, and exits as told.
package executions

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// envArgs is lddtest.EnvExpression, the environment expression every
// pytest-testmon command Jhon builds names (T336), as uv is given it.
const envArgs = " -o environment_expression=" + lddtest.EnvExpression

const firstRunNote = `lib: pytest-testmon has no record of it yet, so all its tests run once (1 test function in 1 module) and become its record, under the first-run deadline of 180 min; later runs are narrowed`

// E1: with no usable record, the project's whole test command runs once with
// pytest-testmon collecting into a file beside Jhon's record, which becomes
// the record when pytest ran to its end, its tests passing (exit 0) or
// failing (exit 1: a unit's first run is RED), and is dropped when the run
// was cut (2 interrupted, 3 an internal error).
func TestExecutionsFirstRunBuildsTheTestmonRecord(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		exit string
		code int
		kept bool
	}{
		{"tests pass", "0", 0, true},
		{"tests fail", "1", 1, true},
		{"interrupted", "2", 1, false},
		{"internal error", "3", 1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := lddtest.NewPytestProject(t)
			command, tests, notes := p.Plan(t, "--affected", "base")
			lddtest.Equal(t, command, p.Collecting(), "the whole command, collecting")
			lddtest.Equal(t, tests, "whole")
			lddtest.Match(t, notes, regexp.QuoteMeta(firstRunNote))
			lddtest.Equal(t, p.Calls(t), []string{}, "a dry run runs nothing")

			r := p.Jhon(t, []string{"FAKE_UV_EXIT=" + c.exit}, "executions", "run", "c1", "--affected", "base", "--json")
			lddtest.Equal(t, r.Code, c.code, r.Stderr)
			lddtest.Equal(t, p.Calls(t), []string{p.Data + ".building|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon-noselect --rootdir=" + p.Root + envArgs},
				"uv ran once, whole, told to write beside the record")
			lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), regexp.QuoteMeta(firstRunNote))
			lddtest.Equal(t, lddtest.Exists(p.Data), c.kept, "the record")
			left, _ := filepath.Glob(p.Data + ".building*")
			lddtest.Equal(t, len(left), 0, "nothing half-written is left beside it")

			command, _, _ = p.Plan(t, "--affected", "base")
			if c.kept {
				lddtest.Equal(t, command, p.Narrowed(), "later runs are narrowed by the record")
			} else {
				lddtest.Equal(t, command, p.Collecting(), "a run pytest did not finish is no first run")
			}
		})
	}
}

// E2: a first run cut by its deadline before pytest-testmon recorded a test
// it ran keeps no record and is not tried again on every run: later runs
// run the test modules the change touched and say how to build the record
// with a longer deadline.
func TestExecutionsFirstRunCutByItsDeadlineIsNotTriedAgain(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	r := p.Cut(t)
	lddtest.Equal(t, r.Code, 1, r.Stderr)
	var status any
	for _, e := range testRuns(lddtest.ReadRecord(t, p.Root)) {
		if e["project"] == "lib" {
			status = e["status"]
		}
	}
	lddtest.Equal(t, status, "timeout")
	lddtest.Match(t, r.Stderr, "(?m)^\\.\\.\\. lib: the first run under pytest-testmon hit its 0\\.01 min deadline, so no record was kept and later runs run only the test modules the change touched; `jhon executions prime --timeout <minutes>` builds it with a longer deadline$")
	lddtest.Equal(t, lddtest.Exists(p.Data), false, "a cut run is no record")
	left, _ := filepath.Glob(p.Data + ".building*")
	lddtest.Equal(t, len(left), 0, "nor is its half-written file kept")

	command, tests, notes := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, "uv run --extra dev pytest 'tests/test_util.py'", "the modules the change touched")
	lddtest.Equal(t, tests, "own")
	lddtest.Match(t, notes, "lib: pytest-testmon has no record, since the first run that builds it hit its 0\\.01 min deadline \\(`jhon executions prime --timeout <minutes>` builds it with a longer deadline\\); only the 1 test module\\(s\\) the change touched run here, and the rest is left to the PR's CI")
	lddtest.NoMatch(t, notes, `every test runs once`)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--json").Code, 0)
	lddtest.Equal(t, p.Calls(t)[1:], []string{"|run --extra dev pytest tests/test_util.py"}, "the next run does not try the whole suite again")
}

// E3: `jhon executions prime` builds the record of each pytest project that
// lacks one, a cut first run's included, and writes no execution record.
func TestExecutionsPrimeBuildsTheMissingRecords(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	r := p.Jhon(t, nil, "executions", "prime", "--timeout", "5")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, p.Calls(t), []string{p.Data + ".building|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon-noselect --rootdir=" + p.Root + envArgs})
	lddtest.Equal(t, lddtest.Private(r.Stdout), "jhon executions prime: each first run's deadline is 5 min (--timeout sets another)\n==> lib: "+p.Collecting()+"\n<== lib: exit 0; its pytest-testmon record is kept\njhon executions prime: 1 of 1 record(s) built\n")
	lddtest.Equal(t, lddtest.Exists(p.Data), true, "the record")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(p.Root, lddtest.Record)), false, "prime writes no execution record")
	command, _, _ := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, p.Narrowed())

	r = p.Jhon(t, nil, "executions", "prime")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, r.Stdout, "jhon executions prime: every pytest project has its pytest-testmon record; nothing to build\n")
	lddtest.Equal(t, len(p.Calls(t)), 1, "a project with a record is not run again")

	// A first run its deadline cut is built by prime, with its own deadline.
	q := lddtest.NewPytestProject(t)
	q.Cut(t)
	before := support.Read(t, filepath.Join(q.Root, lddtest.Record))
	r = q.Jhon(t, []string{"FAKE_UV_SLEEP=30", "FAKE_UV_RECORD=" + q.PartialRecord(t, 0)}, "executions", "prime", "--timeout", "0.01")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, lddtest.Private(r.Stdout), "jhon executions prime: each first run's deadline is 0.01 min (--timeout sets another)\n==> lib: "+q.Collecting()+"\n<== lib: timeout after 0.01 min; its process group was killed and no record was kept\njhon executions prime: 0 of 1 record(s) built; run it again with a longer `--timeout <minutes>`\n")
	lddtest.Equal(t, lddtest.Exists(q.Data), false)
	lddtest.Equal(t, q.Jhon(t, nil, "executions", "prime", "--timeout", "5").Code, 0)
	command, _, notes := q.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, q.Narrowed(), "the built record narrows the next run")
	lddtest.NoMatch(t, notes, `prime`)
	lddtest.Equal(t, support.Read(t, filepath.Join(q.Root, lddtest.Record)), before, "prime leaves the execution record as it was")

	for _, bad := range [][]string{{"prime", "--timeout", "0"}, {"prime", "--timeout"}, {"prime", "c1"}} {
		r := q.Jhon(t, nil, append([]string{"executions"}, bad...)...)
		lddtest.Equal(t, r.Code, 2, bad)
		lddtest.Match(t, r.Stderr, `usage: jhon executions prime \[--timeout <minutes>\] \[--root <project>\]`, bad)
	}
	lddtest.Match(t, lddtest.JhonGit(t, q.Root, "help").Stdout, `(?m)^  jhon executions prime \[--timeout <minutes>\]$`)
}

// E4: a baseless `--affected` selects what changed since the change's last
// complete, undisturbed passing run, else since the change's base, and says
// which; the record says the run was a unit's and what it measured from.
func TestExecutionsBaselessAffectedIsSinceTheLastPassingRun(t *testing.T) {
	t.Parallel()
	// tool's tests fail while openspec/red exists, which selects no project.
	root := lddtest.NodeWorkspace(t, map[string]string{"openspec/config.yaml": "test_command_override:\n  lib: true\n  app: true\n  tool: test ! -f ../openspec/red\n  other: true\n"})
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"lib/index.js": "module.exports = 3;\n"})
	support.Git(t, root, "commit", "-qam", "change lib")
	unit := func(code int) (map[string]any, string) {
		t.Helper()
		r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "--json")
		lddtest.Equal(t, r.Code, code, r.Stderr)
		return lddtest.ReadRecord(t, root), strings.Join(lddtest.NotesOf(t, r.Stdout), "\n")
	}

	rec, notes := unit(0)
	lddtest.Equal(t, ran(t, root), []string{"app", "lib", "tool"}, "no passing run yet: the whole change")
	lddtest.Equal(t, rec["unit"], true)
	lddtest.Equal(t, rec["since"], "main")
	lddtest.Equal(t, rec["base"], nil)
	lddtest.Match(t, notes, `a unit's run \(--affected with no base\): no passing run of this change is on record, so what changed since the change's base \(main\) is selected`)
	first := rec["working_tree"]

	support.Write(t, root, map[string]string{"other/index.js": "module.exports = 4;\n"})
	rec, notes = unit(0)
	lddtest.Equal(t, ran(t, root), []string{"other"}, "only what changed since the passing run")
	lddtest.Equal(t, rec["since"], first, "the tree the last passing run tested")
	lddtest.Match(t, notes, `a unit's run \(--affected with no base\): what changed since the change's last passing run \(\d{4}-[^)]+\) is selected`)
	second := rec["working_tree"]

	// Nothing changed since: nothing runs, and the record stays the last run's.
	before := support.Read(t, filepath.Join(root, lddtest.Record))
	_, notes = unit(0)
	lddtest.Equal(t, support.Read(t, filepath.Join(root, lddtest.Record)), before, "a unit's run of nothing replaces no record")
	lddtest.Match(t, notes, `no project selected; the record is left as the last run wrote it`)

	// A failing run is no passing run: the next one still measures from the
	// last that passed, so what the failing run tested runs again.
	support.Write(t, root, map[string]string{"openspec/red": "", "tool/index.js": "require('lib'); // edited\n"})
	rec, _ = unit(1)
	lddtest.Equal(t, ran(t, root), []string{"tool"})
	lddtest.Equal(t, rec["since"], second)
	os.Remove(filepath.Join(root, "openspec", "red"))
	support.Write(t, root, map[string]string{"other/index.js": "module.exports = 5;\n"})
	rec, _ = unit(0)
	lddtest.Equal(t, ran(t, root), []string{"other", "tool"}, "measured from the last run that passed, not from the failing one")
	lddtest.Equal(t, rec["since"], second)

	// A tree git no longer holds: the change's base, said so.
	gone := strings.ReplaceAll(support.Read(t, filepath.Join(root, lddtest.Record)), rec["working_tree"].(string), strings.Repeat("0", 40))
	support.Write(t, root, map[string]string{lddtest.Record: gone})
	rec, notes = unit(0)
	lddtest.Equal(t, ran(t, root), []string{"app", "lib", "other", "tool"})
	lddtest.Equal(t, rec["since"], "main")
	lddtest.Match(t, notes, `a unit's run \(--affected with no base\): the tree of the change's last passing run is no longer in git, so what changed since the change's base \(main\) is selected`)

	// A named base stays the wide run, and its record says nothing new.
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "main", "--json", "--force").Code, 0)
	rec = lddtest.ReadRecord(t, root)
	lddtest.Equal(t, rec["base"], "main")
	_, isUnit := rec["unit"]
	_, hasSince := rec["since"]
	lddtest.Equal(t, []bool{isUnit, hasSince}, []bool{false, false}, "a wide run's record")
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "--dry-run")
	lddtest.Match(t, r.Stdout, `(?m)^scope  affected \(affected since the change's last passing run\), `)
}

// E4: with a usable record a unit's run is the pytest-testmon command.
func TestExecutionsBaselessAffectedRunsUnderTestmon(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0)
	command, tests, _ := p.Plan(t, "--affected")
	lddtest.Equal(t, command, p.Narrowed())
	lddtest.Equal(t, tests, "testmon")
}

// E5: a slice's close needs the wide run: the commit that closes a slice is
// refused when the change's last run was a unit's, and passes after
// `--affected <base>` or a full run.
func TestASliceCommitNeedsTheWideRun(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "true", "b", "true", "c", "true", "d", "true")
	config := filepath.Join(root, "openspec", "config.yaml")
	support.Write(t, root, map[string]string{
		"openspec/config.yaml":         support.Read(t, config) + "delivery: change\n",
		"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [ ] 1.1 a\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	commit := func() support.Result {
		payload, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "git add -A && git commit -m 'slice 1'"},
			"cwd": root, "permission_mode": "default"})
		return support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "route-guard"}, Env: support.Env(), Stdin: string(payload)})
	}
	support.Write(t, root, map[string]string{"a/feature.go": "package a\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected").Code, 0, "the unit's tests pass")
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n"})
	r := commit()
	r = lddtest.Noted(t, r, "a slice closed on a unit's run")
	lddtest.Match(t, r.Stderr, "this commit closes Slice 1: a of c1, and its last test run was a unit's \\(`--affected` with no base\\), which runs only what changed since the change's last passing run\\. Run `jhon executions run c1 --affected <base>` on the slice as it will be committed, then commit", r.Stderr)

	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "main").Code, 0)
	lddtest.Equal(t, commit().Code, 0, "the wide run")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected").Code, 0)
	lddtest.Equal(t, commit().Code, 0, "a unit's run of nothing after it leaves the wide record")
	support.Write(t, root, map[string]string{"a/feature.go": "package a\n\nvar X = 1\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected").Code, 0)
	lddtest.Noted(t, commit(), "a unit's run of a later edit")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, 0)
	lddtest.Equal(t, commit().Code, 0, "a full run")
}

// E5: `jhon deliver check` refuses a unit's run the same way.
func TestDeliverNeedsTheWideRun(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"a/a.go": "package a\n\nvar X = 1\n"})
	lddtest.Commit(t, root, "the change")
	run := func(args ...string) {
		t.Helper()
		lddtest.Equal(t, lddtest.JhonGit(t, root, append([]string{"executions", "run", lddtest.DeliverChange, "--json"}, args...)...).Code, 0)
		lddtest.Commit(t, root, "record")
	}
	// The fixture's change is high risk with no verify on record, a reason of
	// its own on every check here: only the unit's reason is read.
	const unit = "the last test run was a unit's (`--affected` with no base), which runs only what changed since the change's last passing run: run `jhon executions run v --affected <base>` for the whole change, then `jhon deliver check`"
	refused := func() bool {
		t.Helper()
		r := lddtest.Check(t, root)
		lddtest.Equal(t, r.Code, 1, r.Out())
		return slices.Contains(r.JSON["reasons"].([]any), any(unit))
	}
	run("--affected")
	lddtest.Equal(t, refused(), true, "a unit's run delivers nothing")
	run("--affected", "main")
	lddtest.Equal(t, refused(), false, "the wide run")
	run()
	lddtest.Equal(t, refused(), false, "a full run")
}

// staleNote is what a wide run says of a project whose record is usable and
// whose change touches no test module.
const staleNote = `no test module of it changed, so pytest-testmon runs what its record holds stale, and the rest is left to the PR's CI, whose green checks test the delivery`

// L1011: a slice's close trusts pytest-testmon. A wide run (`--affected
// <base>`) of a project with a usable record that would run only the test
// modules the change touched (it reaches half the suite or more, or a file
// testmon does not track changed) and whose change touched none runs under
// pytest-testmon instead: what its record holds stale, which may be nothing.
// That is an execution on record, so the commit that closes the slice passes.
func TestExecutionsWideRunWithNoTestModuleRunsUnderTestmon(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	p.Sliced(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0)
	// lib/other.py reaches 3 of the record's 4 tests.
	support.Write(t, p.Root, map[string]string{"lib/other.py": "Y = 2\n"})
	command, tests, notes := p.Plan(t, "--affected", "slice")
	lddtest.Equal(t, command, p.Narrowed(), "no module to run: the pytest-testmon command")
	lddtest.Equal(t, tests, "testmon")
	lddtest.Match(t, notes, `(?m)^lib: the change reaches about 3 of its 4 tests, 30 s of 40 s[^;\n]*; `+regexp.QuoteMeta(staleNote)+`$`)
	lddtest.Match(t, notes, `(?m)^tests narrowed by pytest-testmon to those whose executed code changed: lib$`)
	lddtest.NoMatch(t, notes, `none runs here`)
	lddtest.NoMatch(t, notes, `the record holds no execution`)

	// A file pytest-testmon does not track, and still no test module.
	support.Write(t, p.Root, map[string]string{"lib/fixtures.json": "{}\n"})
	command, tests, notes = p.Plan(t, "--affected", "slice")
	lddtest.Equal(t, command, p.Narrowed(), "a non-Python change and no module to run")
	lddtest.Equal(t, tests, "testmon")
	lddtest.Match(t, notes, `(?m)^lib: lib/fixtures\.json changed, and pytest-testmon tracks Python files only; `+regexp.QuoteMeta(staleNote)+`$`)
	os.Remove(filepath.Join(p.Root, "lib", "fixtures.json"))

	before := len(p.Calls(t))
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "slice", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, p.Calls(t)[before:], []string{p.Data + ".run|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon --rootdir=" + p.Root + envArgs}, "uv ran once, under pytest-testmon, on a private copy of the record")
	var status any
	for _, e := range testRuns(lddtest.ReadRecord(t, p.Root)) {
		if e["project"] == "lib" {
			status = e["status"]
		}
	}
	lddtest.Equal(t, status, "pass", "the run is an execution on record")
	lddtest.Match(t, r.Stderr, `(?m)^jhon executions: pass, exit 0 \(`)

	support.Write(t, p.Root, map[string]string{"openspec/changes/c1/tasks.md": lddtest.ClosedSlice})
	c := lddtest.SliceCommit(t, p.Root)
	lddtest.Equal(t, c.Code, 0, "the commit that closes the slice", c.Stderr)
	// The guard reads this project: an edit after the run is refused.
	support.Write(t, p.Root, map[string]string{"lib/other.py": "Y = 3\n"})
	c = lddtest.SliceCommit(t, p.Root)
	c = lddtest.Noted(t, c, "an edit after the run")
	lddtest.Match(t, c.Stderr, `1 file\(s\) changed after its last test run \(lib/other\.py\)`)
	support.Write(t, p.Root, map[string]string{"lib/other.py": "Y = 2\n"})

	// A touched test module still runs alone: the modules-touched path. The
	// record holds no test of it, so it runs whole, and the reason says so
	// (T145 E1).
	support.Write(t, p.Root, map[string]string{"lib/tests/test_util.py": "def test_x(): assert True\n"})
	command, tests, notes = p.Plan(t, "--affected", "slice")
	lddtest.Equal(t, command, "uv run --extra dev pytest 'tests/test_util.py'", "a touched module")
	lddtest.Equal(t, tests, "own")
	lddtest.Match(t, notes, `only the 1 test module\(s\) the change touched run here; 1 its record holds no test of \(new, or unknown to it\) runs whole: tests/test_util\.py, and the rest is left to the PR's CI`)
}

// A unit's run (a bare `--affected`) in the same place still runs none: a
// unit never runs half the suite.
func TestExecutionsUnitRunWithNoTestModuleRunsNone(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	p.Sliced(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "run", "c1", "--json").Code, 0, "a passing run to measure from")
	support.Write(t, p.Root, map[string]string{"lib/other.py": "Y = 2\n"})
	command, tests, notes := p.Plan(t, "--affected")
	lddtest.Equal(t, command, "")
	lddtest.Equal(t, tests, "none")
	lddtest.Match(t, notes, `(?m)^lib: the change reaches about 3 of its 4 tests, 30 s of 40 s[^;\n]*; no test module of it changed, so none runs here, and the rest is left to the PR's CI, whose green checks test the delivery$`)
	before := len(p.Calls(t))
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "run", "c1", "--affected", "--json").Code, 0)
	lddtest.Equal(t, len(p.Calls(t)), before, "uv is not run")
}

// A project with no usable record (its first run was cut) and no touched
// test module still runs none in a wide run.
func TestExecutionsWideRunWithNoRecordAndNoTestModuleRunsNone(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	p.Sliced(t)
	lddtest.Equal(t, p.Cut(t).Code, 1)
	support.Write(t, p.Root, map[string]string{"lib/other.py": "Y = 2\n"})
	command, tests, notes := p.Plan(t, "--affected", "slice")
	lddtest.Equal(t, command, "")
	lddtest.Equal(t, tests, "none")
	lddtest.Match(t, notes, "(?m)^lib: pytest-testmon has no record, since the first run that builds it hit its 0\\.01 min deadline \\(`jhon executions prime --timeout <minutes>` builds it with a longer deadline\\); no test module of it changed, so none runs here, and the rest is left to the PR's CI, whose green checks test the delivery$")
	lddtest.NoMatch(t, notes, `holds stale`)
}

// L1011, as T278 option B (the owner: "B: aceptar esa corrida
// (recomendado)") changed it: a run with a base that selects no project (a
// change of documents only), measured from the change's own base, is the
// tested tree. The commit that closes the slice runs with a note, with the
// prefix every delivery note has, that no test ran here and the PR's CI
// tests it, not a due note naming the full run. Changed deliberately from
// "names the full run". The branch has a commit of its own: with none, the
// change's base is HEAD itself, which no run of nothing is taken from (B1).
func TestASliceCommitOnARunThatSelectedNothingIsTheTestedTree(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "true", "b", "true", "c", "true", "d", "true")
	config := filepath.Join(root, "openspec", "config.yaml")
	support.Write(t, root, map[string]string{
		"openspec/config.yaml":         support.Read(t, config) + "delivery: change\n",
		"openspec/changes/c1/tasks.md": lddtest.OpenSlice,
	})
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"docs/notes.md": "# Notes\n"})
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-qm", "the notes")
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "main", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), `(?m)^no project selected; the record holds no execution$`)
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": lddtest.ClosedSlice})
	c := lddtest.SliceCommit(t, root)
	lddtest.Equal(t, c.Code, 0, c.Stderr)
	lddtest.Equal(t, c.Stderr, "")
	lddtest.Match(t, c.Stdout, regexp.QuoteMeta(lddtest.DeliveryNote+"this commit closes Slice 1: a of c1, and the last test run (`--affected` from the change's base) ran no test here: the change selects no project's tests, or leaves every selected project's tests to the PR's CI, so the PR's CI tests it."))
	lddtest.NoMatch(t, c.Stdout, `the full run|stops without it`)

	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, 0)
	c = lddtest.SliceCommit(t, root)
	lddtest.Equal(t, c.Code, 0, "the full run clears it too")
	lddtest.NoMatch(t, c.Stdout, `ran no test here`)
}

// L1011 kept (T278): any other run of nothing still names the full run: a
// base that is not the change's (`--affected HEAD` after the branch's own
// commit measures from that commit and selects nothing), and a base that
// does not resolve, which writes no record at all.
func TestASliceCommitOnAnotherRunOfNothingNamesTheFullRun(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "true", "b", "true", "c", "true", "d", "true")
	config := filepath.Join(root, "openspec", "config.yaml")
	support.Write(t, root, map[string]string{
		"openspec/config.yaml":         support.Read(t, config) + "delivery: change\n",
		"openspec/changes/c1/tasks.md": lddtest.OpenSlice,
	})
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"a/a.go": "package a\n\nvar X = 1\n"})
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-qm", "the change")
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "HEAD", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), `(?m)^no project selected; the record holds no execution$`)
	before := support.Read(t, filepath.Join(root, lddtest.Record))
	r = lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "nosuch")
	lddtest.Equal(t, r.Code, 2, r.Out())
	lddtest.Match(t, r.Stderr, `the base 'nosuch' does not resolve to a commit; nothing was run or written`)
	lddtest.Equal(t, support.Read(t, filepath.Join(root, lddtest.Record)), before, "an unreadable base writes no record")
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": lddtest.ClosedSlice})
	c := lddtest.Noted(t, lddtest.SliceCommit(t, root), "a run of nothing from another base")
	lddtest.Match(t, c.Stderr, "this commit closes Slice 1: a of c1, and its last test run holds no execution\\. Run `jhon executions run c1` \\(the full run\\) on the slice as it will be committed, then commit")
	lddtest.NoMatch(t, c.Stderr, `ran no test here`)
}

// L1011, as T278 option B changed it: `jhon deliver check` takes a run with
// the change's base that selected nothing as the tested tree, with a note;
// a unit's run of nothing, and one from another base, still name the full
// run. Changed deliberately from "names the full run" for the wide run.
func TestDeliverOnARunOfNothing(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"docs/notes.md": "# Notes\n"})
	lddtest.Commit(t, root, "the change")
	const nothing = "the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`"
	const selected = "the last test run (`--affected` from the change's base) ran no test here: the change selects no project's tests, or leaves every selected project's tests to the PR's CI, so the PR's CI tests it"
	checkOf := func(code int, args ...string) lddtest.Checked {
		t.Helper()
		lddtest.Equal(t, lddtest.JhonGit(t, root, append([]string{"executions", "run", lddtest.DeliverChange, "--json"}, args...)...).Code, 0)
		lddtest.Commit(t, root, "record")
		r := lddtest.Check(t, root)
		lddtest.Equal(t, r.Code, code, r.Out())
		return r
	}
	written := func() map[string]any {
		t.Helper()
		return lddtest.Object(t, support.Read(t, filepath.Join(root, lddtest.DeliverDir, "execution-record.json")))
	}
	unit := checkOf(1, "--affected")
	lddtest.Equal(t, written()["unit"], true, "a unit's run with no record before it writes one")
	lddtest.Equal(t, slices.Contains(unit.JSON["reasons"].([]any), any(nothing)), true, unit.JSON["reasons"])
	lddtest.Equal(t, lddtest.AnyMatch(unit.JSON["notes"], "ran no test here"), false, unit.JSON["notes"])

	wide := checkOf(0, "--affected", "main")
	_, isUnit := written()["unit"]
	lddtest.Equal(t, isUnit, false, "the wide run's record")
	lddtest.Equal(t, written()["affected_from"], strings.TrimSpace(support.Git(t, root, "rev-parse", "main")), "it measured from the change's base")
	lddtest.Equal(t, wide.JSON["reasons"], []any{}, "the tested tree")
	lddtest.Equal(t, slices.Contains(wide.JSON["notes"].([]any), any(selected)), true, wide.JSON["notes"])

	// From the branch's own last commit, not the change's base: it saw nothing.
	other := checkOf(1, "--affected", "HEAD")
	lddtest.Equal(t, slices.Contains(other.JSON["reasons"].([]any), any(nothing)), true, other.JSON["reasons"])
	lddtest.Equal(t, lddtest.AnyMatch(other.JSON["notes"], "ran no test here"), false, other.JSON["notes"])

	lddtest.Equal(t, checkOf(0).JSON["reasons"], []any{}, "the full run clears it")
}

// T145 E1 (L1174): a wide run of a project whose pytest-testmon record is
// usable runs the test modules the change touched narrowed by pytest-testmon
// (only their tests its record marks affected), not whole: a touched module
// is named only to the pytest-testmon command, so a test of it the change
// does not reach is deselected. A module the record holds no test of (new,
// or unknown to it) still runs whole, and the scope reason says which. A
// change pytest-testmon does not track (a non-Python file) runs the touched
// modules whole, as before.
func TestExecutionsWideRunNarrowsTheTouchedModulesByTestmon(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	// lib/util.py reaches test_x for twelve minutes, past WideSeconds;
	// test_untouched, in the same touched module, reaches only lib/other.py.
	wide := filepath.Join(filepath.Dir(p.Log), "wide.db")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into file_fp values (1, 'lib/util.py', x'00', 0, 'a'), (2, 'lib/other.py', x'00', 0, 'b')")
c.execute("insert into test_execution values (1, 1, 'lib/tests/test_util.py::test_x', 720, 0, 0), (2, 1, 'lib/tests/test_util.py::test_untouched', 1, 0, 0), (3, 1, 'lib/tests/test_other.py::test_z', 1, 0, 0)")
c.execute("insert into test_execution_file_fp values (1, 1), (2, 2), (3, 2)")
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text); create table if not exists environment(id integer primary key, environment_name text, system_packages text, python_version text);")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, wide).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if err := os.MkdirAll(filepath.Dir(p.Data), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(wide)
	if err != nil {
		t.Fatal(err)
	}
	support.Write(t, filepath.Dir(p.Data), map[string]string{filepath.Base(p.Data): string(b)})
	support.Write(t, p.Root, map[string]string{"lib/tests/test_new.py": "def test_new(): pass\n"})

	command, tests, notes := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, both("uv run --extra dev pytest 'tests/test_new.py'", p.Narrowed()+" 'tests/test_util.py'"), "the new module whole, the held one under pytest-testmon")
	lddtest.Equal(t, tests, "own")
	lddtest.Match(t, notes, `(?m)^lib: the change reaches about 1 of its 3 tests, 12 min of 12 min by the last recorded durations; only the 2 test module\(s\) the change touched run here; pytest-testmon narrows 1 of them to the tests its record marks affected: tests/test_util\.py; 1 its record holds no test of \(new, or unknown to it\) runs whole: tests/test_new\.py, and the rest is left to the PR's CI, whose green checks test the delivery$`)

	// The run: the touched module reaches uv only beside --testmon, so its
	// test the change does not reach (test_untouched) is never run whole.
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + wide}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, p.Calls(t), []string{
		"|run --extra dev pytest tests/test_new.py",
		p.Data + ".run|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon --rootdir=" + p.Root + envArgs + " tests/test_util.py",
	}, "uv ran the new module whole, then the touched one under pytest-testmon")

	// A file pytest-testmon does not track: the touched modules run whole.
	support.Write(t, p.Root, map[string]string{"lib/fixtures.json": "{}\n"})
	command, tests, notes = p.Plan(t, "--affected", "base")
	lddtest.Match(t, command, `^uv run --extra dev pytest '[^']+\.py' '[^']+\.py'$`)
	lddtest.Equal(t, tests, "own")
	lddtest.Match(t, notes, `(?m)^lib: lib/fixtures\.json changed, and pytest-testmon tracks Python files only; only the 2 test module\(s\) the change touched run here, and the rest is left to the PR's CI, whose green checks test the delivery$`)
}

// both is a wide step's two parts as the engine joins them: the second runs
// even when the first fails, and the step exits with the higher status
// (T145c H1).
func both(first, second string) string {
	return first + "; s1=$?; " + second + "; s2=$?; [ $s1 -gt $s2 ] && exit $s1; exit $s2"
}

// T145c H1 (L1191): a wide step's whole part and its pytest-testmon part
// both run even when the whole part fails, and the step fails with the worse
// status, so the failures of both are in the record from one pass.
func TestExecutionsWideRunRunsBothPartsWhenTheWholePartFails(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, whole, narrowed string
		failed                []any
	}{
		{"the whole part fails", "1", "0", []any{"tests/test_new.py::test_fails"}},
		{"both fail", "1", "1", []any{"tests/test_new.py::test_fails", "tests/test_util.py::test_fails"}},
		{"the narrowed part fails", "0", "1", []any{"tests/test_util.py::test_fails"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := lddtest.NewPytestProject(t)
			wide := p.WideRecord(t)
			r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + wide, "FAKE_UV_EXIT_WHOLE=" + c.whole, "FAKE_UV_EXIT=" + c.narrowed, "FAKE_UV_SAY_FAILED=1"}, "executions", "run", "c1", "--affected", "base")
			lddtest.Equal(t, r.Code, 1, r.Out())
			lddtest.Equal(t, p.Calls(t), []string{
				"|run --extra dev pytest tests/test_new.py",
				p.Data + ".run|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon --rootdir=" + p.Root + envArgs + " tests/test_util.py",
			}, "both parts ran")
			var lib map[string]any
			for _, e := range lddtest.Executions(lddtest.ReadRecord(t, p.Root)) {
				if e["project"] == "lib" && e["kind"] == nil {
					lib = e
				}
			}
			lddtest.Equal(t, lib["status"], "fail", lib)
			lddtest.Equal(t, lib["exit_code"], 1.0, lib)
			lddtest.Equal(t, lib["failed_tests"], c.failed, lib)
		})
	}
}

// T145c H2 (L1191): a touched test module that executions_always declares
// runs whole, never narrowed by pytest-testmon.
func TestExecutionsWideRunNeverNarrowsAnAlwaysModule(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	p.WideRecord(t)
	support.Write(t, p.Root, map[string]string{"openspec/config.yaml": "test_command_override:\n  lib: uv run --extra dev pytest\n  app: true\n  tool: true\n  other: true\nexecutions_always: [lib/tests/test_util.py]\n"})
	command, tests, notes := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, "uv run --extra dev pytest 'tests/test_new.py' 'tests/test_util.py'", "both modules whole")
	lddtest.Equal(t, tests, "own")
	if strings.Contains(notes, "pytest-testmon narrows") {
		t.Errorf("an always module is narrowed: %s", notes)
	}
}

// T145c H4 (L1191): when the pytest-testmon record cannot be read for the
// tests it holds, the touched modules run whole and the scope reason says
// the record could not be read, not that it holds no test of them.
func TestExecutionsWideRunSaysWhenTheTestmonRecordCannotBeRead(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	p.WideRecord(t)
	// python3 reads the record's reach, but fails the query of the tests it
	// holds (execution.TestmonHeld), as an unreadable record would: a test's
	// module name that is no UTF-8 cannot be read back. (A python3 put first
	// on PATH to fail that query is one Jhon no longer runs, T324.)
	if out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("update test_execution set test_name = cast(? as text) where id = 3", (b"lib/tests/test_other\xff.py::test_z",))
c.commit()`, p.Data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	command, tests, notes := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, "uv run --extra dev pytest 'tests/test_new.py' 'tests/test_util.py'", "both modules whole")
	lddtest.Equal(t, tests, "own")
	lddtest.Match(t, notes, `(?m)^lib: the change reaches about 1 of its 3 tests, 12 min of 12 min by the last recorded durations; only the 2 test module\(s\) the change touched run here; the testmon record could not be read, so 2 of them run whole: tests/test_new\.py, tests/test_util\.py, and the rest is left to the PR's CI, whose green checks test the delivery$`)
	if strings.Contains(notes, "holds no test") {
		t.Errorf("an unreadable record read as one holding no test: %s", notes)
	}
}
