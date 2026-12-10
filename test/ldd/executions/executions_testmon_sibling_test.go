// A checkout whose pytest-testmon environment is new to the shared record
// narrows from the environment a checkout of the same uv.lock,
// .python-version and test command used last, when Jhon's plugin finds the
// two differ only by which packages are installed: the dry run says it will,
// the run says it did, and a run that could not says it ran every test.
//
// No pytest runs here: the fake uv (lddtest.FakeUvScript) says on the plugin's pipe
// the environment it was told and, when Jhon named it among those to narrow
// from, the one it narrowed from. executions_testmon_sibling_real_test.go
// runs the real pytest-testmon.
package executions

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
)

const siblingNote = `this checkout has no tests of its own in pytest-testmon's record: candidate environment %s was last used with the same uv\.lock, \.python-version and test command\. To narrow from it, Python must match, both package lists must confirm matching versions for every shared package, and the record must identify which tests were skipped \(even if none\)\.`

func TestExecutionsANewWorktreeNarrowsFromItsSiblingsEnvironmentAndSaysSo(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	q := p.Worktree(t)
	a := fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	envRecord(t, p.Data, a)
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())

	_, _, notes := q.Plan(t, "--affected", "base")
	lddtest.Match(t, notes, `(?m)^lib: `+strings.Replace(siblingNote, "%s", envA, 1)+`$`)
	lddtest.NoMatch(t, notes, `first run for this checkout's environment`)

	// What the plugin's copy of A and pytest-testmon's narrowed run leave.
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), a,
		fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"})
	r = q.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envB, "FAKE_UV_FROM=" + envA, "FAKE_UV_SKIPPED=2"}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^\.\.\. lib: narrowed from pytest-testmon environment `+envA+` \(same uv\.lock, \.python-version and test command\): 1 package present only here, 0 only there, no version differs; 2 tests the sibling skipped run here once \(skipped there for a missing package, a skip marker or any other reason\)$`)
	lddtest.NoMatch(t, r.Stdout, `first run for this checkout's environment`)
	got := envTests(t, p.Data)
	lddtest.Equal(t, got[envB], got[envA], "the record keeps the copy beside the environment it came from", got)

	_, _, notes = q.Plan(t, "--affected", "base")
	lddtest.NoMatch(t, notes, `this checkout has no tests of its own`, "the worktree's next run reads its own environment")
}

// A run whose plugin narrowed from no environment (a package of another
// version) says, after it, that pytest-testmon ran every test it collected.
func TestExecutionsANewWorktreeThatCouldNotNarrowSaysItRanEveryTest(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	q := p.Worktree(t)
	a := fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	envRecord(t, p.Data, a)
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), a,
		fakeEnv{Name: envB, Packages: "pa 2.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"})
	r = q.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envB}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^\.\.\. lib: first run for this checkout's environment: no compatible recorded environment was confirmed, so pytest-testmon ran all the tests it collected; they are recorded beside the other environments' and later runs are narrowed$`)
	lddtest.NoMatch(t, r.Stdout, `narrowed from pytest-testmon environment`)
}

// A checkout whose own environment a run pruned narrows from the one a
// checkout of its stamp used since, instead of reading as new.
func TestExecutionsAPrunedEnvironmentNarrowsFromASiblingOfItsStamp(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	q := p.Worktree(t)
	x := fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	y := fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	envRecord(t, p.Data, x)
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	ageMemories(t, p.Data, 20)
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), x, y)
	r = q.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envB}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, len(envTests(t, p.Data)), 1, "A, unused for 20 days, is pruned")
	_, _, notes := p.Plan(t, "--affected", "base")
	lddtest.Match(t, notes, `(?m)^lib: `+strings.Replace(siblingNote, "%s", envB, 1)+`$`)
	lddtest.NoMatch(t, notes, `first run for this checkout's environment`)
}
