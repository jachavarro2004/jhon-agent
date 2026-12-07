// A checkout whose pytest-testmon environment is new to the shared record
// narrows from the environment a checkout of the same uv.lock,
// .python-version and test command used last, when Jhon's plugin finds the
// two differ only by which packages are installed: the dry run says it will,
// the run says it did, and a run that could not says it ran every test.
//
// No pytest runs here: the fake uv (fakeUvScript) says on the plugin's pipe
// the environment it was told and, when Jhon named it among those to narrow
// from, the one it narrowed from. executions_testmon_sibling_real_test.go
// runs the real pytest-testmon.
package ldd

import (
	"path/filepath"
	"strings"
	"testing"
)

const siblingNote = `this checkout has no tests of its own in pytest-testmon's record: its run narrows from environment %s, the one a checkout with the same uv\.lock, \.python-version and test command used last, when its packages differ from that one's only by which are installed; a package of another version runs all its tests once`

func TestExecutionsANewWorktreeNarrowsFromItsSiblingsEnvironmentAndSaysSo(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	q := p.worktree(t)
	a := fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	envRecord(t, p.data, a)
	r := p.jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	equal(t, r.Code, 0, r.Out())

	_, _, notes := q.plan(t, "--affected", "base")
	match(t, notes, `(?m)^lib: `+strings.Replace(siblingNote, "%s", envA, 1)+`$`)
	noMatch(t, notes, `first run for this checkout's environment`)

	// What the plugin's copy of A and pytest-testmon's narrowed run leave.
	made := envRecord(t, filepath.Join(temp(t), "made.db"), a,
		fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"})
	r = q.jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envB, "FAKE_UV_FROM=" + envA, "FAKE_UV_SKIPPED=2"}, "executions", "run", "c1", "--affected", "base")
	equal(t, r.Code, 0, r.Out())
	match(t, r.Stdout, `(?m)^\.\.\. lib: narrowed from pytest-testmon environment `+envA+` \(same uv\.lock, \.python-version and test command\): 1 package present only here, 0 only there, no version differs; 2 tests the sibling skipped run here once \(skipped there for a missing package, a skip marker or any other reason\)$`)
	noMatch(t, r.Stdout, `first run for this checkout's environment`)
	got := envTests(t, p.data)
	equal(t, got[envB], got[envA], "the record keeps the copy beside the environment it came from", got)

	_, _, notes = q.plan(t, "--affected", "base")
	noMatch(t, notes, `this checkout has no tests of its own`, "the worktree's next run reads its own environment")
}

// A run whose plugin narrowed from no environment (a package of another
// version) says, after it, that pytest-testmon ran every test it collected.
func TestExecutionsANewWorktreeThatCouldNotNarrowSaysItRanEveryTest(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	q := p.worktree(t)
	a := fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	envRecord(t, p.data, a)
	r := p.jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	equal(t, r.Code, 0, r.Out())
	made := envRecord(t, filepath.Join(temp(t), "made.db"), a,
		fakeEnv{Name: envB, Packages: "pa 2.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"})
	r = q.jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envB}, "executions", "run", "c1", "--affected", "base")
	equal(t, r.Code, 0, r.Out())
	match(t, r.Stdout, `(?m)^\.\.\. lib: first run for this checkout's environment: its packages differ from the ones the record knew, so pytest-testmon ran all the tests it collected; they are recorded beside the other environments' and later runs are narrowed$`)
	noMatch(t, r.Stdout, `narrowed from pytest-testmon environment`)
}

// A checkout whose own environment a run pruned narrows from the one a
// checkout of its stamp used since, instead of reading as new.
func TestExecutionsAPrunedEnvironmentNarrowsFromASiblingOfItsStamp(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	q := p.worktree(t)
	x := fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	y := fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	envRecord(t, p.data, x)
	r := p.jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	equal(t, r.Code, 0, r.Out())
	ageMemories(t, p.data, 20)
	made := envRecord(t, filepath.Join(temp(t), "made.db"), x, y)
	r = q.jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envB}, "executions", "run", "c1", "--affected", "base")
	equal(t, r.Code, 0, r.Out())
	equal(t, len(envTests(t, p.data)), 1, "A, unused for 20 days, is pruned")
	_, _, notes := p.plan(t, "--affected", "base")
	match(t, notes, `(?m)^lib: `+strings.Replace(siblingNote, "%s", envB, 1)+`$`)
	noMatch(t, notes, `first run for this checkout's environment`)
}
