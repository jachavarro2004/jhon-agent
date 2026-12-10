// With real pytest and pytest-testmon 2.4.2 (format 17): the estimate of a
// narrowed run counts the files pytest-testmon will judge, not the ones a
// `git diff` since the base names, so a second worktree whose shared module
// differs from the record's estimates every test it selects; and a run
// estimated past ten minutes says so before it starts, with the files that
// select its tests (P40b E1, E2, E4(b)). Skipped without uv, or when uv
// cannot run pytest, pytest-testmon 2.4.2 and a local wheel from its cache
// offline: it never reaches the network.
package executions

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// judgedTestModule is a test module of judgedRepo: one test that runs the
// shared module lib/deps.py after sleeping seconds, so that the tests of the
// module the change names are a small part of the run's recorded time.
const judgedTestModule = `import time

from deps import value


def test_%s():
    time.sleep(%v)
    assert value() >= 1
`

// judgedRepo is a repository whose project lib has five tests in four
// modules, each of them running the shared module lib/deps.py, and whose
// change c1 changes only lib/tests/test_a.py since tag base.
func judgedRepo(t *testing.T) string {
	t.Helper()
	files := map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/deps.py":                  "def value():\n    return 1\n",
		"lib/tests/conftest.py":        realConftest,
		"lib/tests/test_a.py":          fmt.Sprintf(judgedTestModule, "a", 0),
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	}
	for _, m := range []string{"b", "c", "d"} {
		files["lib/tests/test_"+m+".py"] = fmt.Sprintf(judgedTestModule, m, 0.05)
	}
	root := lddtest.Tree(t, files)
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "tag", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"lib/tests/test_a.py": fmt.Sprintf(judgedTestModule, "a", 0) + "\n\ndef test_a2():\n    assert value() >= 1\n"})
	support.Git(t, root, "commit", "-qam", "feat changes a test module")
	return root
}

// The estimate counts the files the record's versions differ from the tree
// for, which a change of another checkout left: a shared module no `git
// diff` names selects every test, and the run selects what the estimate
// says. One estimated past ten minutes says so before it starts, with the
// file that selects it; one under it says nothing.
func TestExecutionsEstimateCountsTheFilesTestmonJudges(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := judgedRepo(t)
	original := support.Read(t, filepath.Join(root, "lib/deps.py"))
	// The record is of a tree whose shared module differs from the committed
	// one: a change no `git diff` since the base names, as another
	// checkout's run leaves (P40b S4).
	support.Write(t, root, map[string]string{"lib/deps.py": "def value():\n    return 2\n"})
	data, seeded := seedNative17(t, cache, env, root, "-o", "environment_expression="+lddtest.EnvExpression)
	lddtest.Match(t, seeded, `5 passed in `, "the record holds every test of every module")
	support.Write(t, root, map[string]string{"lib/deps.py": original})
	lddtest.Equal(t, support.Git(t, root, "status", "--porcelain", "--untracked-files=no"), "", "the tree is the committed one")

	wt := filepath.Join(lddtest.Temp(t), "wt")
	support.Git(t, root, "worktree", "add", "-q", "-b", "feat2", wt, "feat")
	dry := func() string {
		t.Helper()
		r := support.Jhon(t, wt, env, "executions", "run", "c1", "--affected", "base", "--dry-run")
		lddtest.Equal(t, r.Code, 0, r.Out())
		return r.Stdout
	}
	short := dry()
	lddtest.Match(t, short, `(?m)^note  lib: pytest-testmon would run about 5 of its 5 tests, `, "the fast run's estimate")
	lddtest.NoMatch(t, short, `estimated at `, "a run estimated under ten minutes says nothing")
	lddtest.Match(t, short, `--testmon --rootdir=`, "the run narrows by pytest-testmon")

	// The same run with the recorded durations of a long one: the estimate
	// passes ten minutes, and the run says so before it starts.
	if out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("update test set duration = 240 where duration is not null")
c.commit()`, data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	const warning = "lib: pytest-testmon's run is estimated at 20 min: lib/deps.py reaches 5 tests"
	lddtest.Match(t, dry(), "(?m)^note  "+warning+"$")
	lddtest.Match(t, dry(), `(?m)^note  lib: pytest-testmon would run about 5 of its 5 tests, 20 min of 20 min by the last recorded durations$`)

	r := support.Jhon(t, wt, env, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, pytestSelected(t, r.Stdout), 5, "the estimate is what pytest-testmon selected")
	lddtest.Match(t, r.Stdout, `(?m)^note       lib: pytest-testmon would run about 5 of its 5 tests, `)
	warn := strings.Index(r.Stdout, warning)
	started := strings.Index(r.Stdout, "==> lib: ")
	collected := strings.Index(r.Stdout, "collected 5 items")
	if warn < 0 || started < 0 || collected < 0 || !(warn < started && started < collected) {
		t.Errorf("the long run's warning is said before it starts (%d, %d, %d):\n%s", warn, started, collected, r.Stdout)
	}
}
