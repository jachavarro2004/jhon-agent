// S1/E3 (P40b T3a) with real pytest and pytest-testmon 2.4.2: a file the run
// judged — its version on disk was not the record's, or the record held none —
// is the run's verdict, so a narrowed run after a change in a module two test
// modules share publishes, and the next worktree of the same commit starts
// from the version it stored: it selects nothing. A test the record holds that
// the run no longer finds is not published: the note says why, and the record
// keeps it. Skipped without uv, or when uv cannot run pytest and
// pytest-testmon from its cache offline: these tests never reach the network.
package executions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// recordCounts17 is how many tests a schema-17 record holds as run, and how
// many as not run yet.
func recordCounts17(t *testing.T, data string) string {
	t.Helper()
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(*c.execute("select count(duration), count(*) - count(duration) from test").fetchone())`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	return strings.TrimSpace(string(out))
}

// seed17 records every test of the project lib in the schema-17 record at data
// with real pytest-testmon 2.4.2, as a project whose record is already 17
// keeps building it (a new record is 2.4.1's); it skips the test when uv cannot
// run that version from its cache offline.
func seed17(t *testing.T, env []string, root, data string, want string) {
	t.Helper()
	args := []string{"run", "--with", "pytest-testmon==2.4.2", "--no-project", "--with", "pytest", "pytest"}
	available := exec.Command("uv", append(args, "--version")...)
	available.Dir, available.Env = filepath.Join(root, "lib"), env
	if out, err := available.CombinedOutput(); err != nil {
		t.Skipf("pytest-testmon 2.4.2 is unavailable offline: %s", out)
	}
	if err := os.MkdirAll(filepath.Dir(data), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := exec.Command("uv", append(args, "--testmon-noselect", "--rootdir="+root, "-o", "environment_expression="+lddtest.EnvExpression)...)
	seed.Dir, seed.Env = available.Dir, append(env, "TESTMON_DATAFILE="+data)
	if out, err := seed.CombinedOutput(); err != nil || !strings.Contains(string(out), want) {
		t.Fatalf("seed: %v: %s", err, out)
	}
}

// sharedDeps is a repository whose project lib has two test modules that both
// import lib/deps.py, whose change c1 is on branch feat, and whose base commit
// is tag base: a change in deps.py reaches both test modules.
func sharedDeps(t *testing.T) string {
	t.Helper()
	root := lddtest.Tree(t, map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/deps.py":                  "def f(x):\n    return x + 1\n",
		"lib/a.py":                     "from deps import f\n\n\ndef a():\n    return f(1)\n",
		"lib/b.py":                     "from deps import f\n\n\ndef b():\n    return f(2)\n",
		"lib/tests/conftest.py":        realConftest,
		"lib/tests/test_a.py":          "from a import a\n\n\ndef test_a():\n    assert a() == 2\n",
		"lib/tests/test_b.py":          "from b import b\n\n\ndef test_b():\n    assert b() == 3\n",
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "tag", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"lib/deps.py": "def f(x):\n    return 1 + x\n"})
	support.Git(t, root, "commit", "-qam", "feat changes the shared module")
	return root
}

// A change in a module two test modules import is judged by the run, and its
// stale flags and new versions replace the record's: the run publishes them and
// the next worktree of the same commit starts from what it stored.
func TestExecutionsANarrowedRunPublishesTheJudgedSharedModule(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := sharedDeps(t)
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	// The record holds the base tree's versions: both test modules ran there.
	support.Git(t, root, "checkout", "-q", "--detach", "base")
	seed17(t, env, root, data, "2 passed")
	lddtest.Equal(t, recordCounts17(t, data), "2 0", "the record holds both tests as run")
	support.Git(t, root, "checkout", "-q", "feat")

	narrowed := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, narrowed.Code, 0, narrowed.Out())
	lddtest.Equal(t, pytestSelected(t, narrowed.Stdout), 2, "a change in the shared module runs both test modules")
	lddtest.NoMatch(t, narrowed.Stdout, `original kept`, "the run's verdict on the module it judged is published")

	next := filepath.Join(lddtest.Temp(t), "wt")
	support.Git(t, root, "worktree", "add", "-q", "-b", "feat2", next, "feat")
	r := support.Jhon(t, next, env, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, pytestSelected(t, r.Stdout), 0, "a worktree of the same commit starts from the published version")
	lddtest.NoMatch(t, r.Stdout, `original kept|new DB`, "the record the change published is reused")
}

// A test the record holds that its module no longer has is a loss the run may
// not publish: the note names it, after the note the original was kept, and
// the record still holds the test.
func TestExecutionsARefusedRunNamesTheHistoryItWouldLose(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := sharedDeps(t)
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	support.Git(t, root, "checkout", "-q", "--detach", "base")
	seed17(t, env, root, data, "2 passed")
	lddtest.Equal(t, recordCounts17(t, data), "2 0", "the record holds both tests as run")

	// One of the module's tests is gone: the run collects the module whole and
	// forgets it, which the record holds.
	support.Git(t, root, "checkout", "-q", "feat")
	support.Write(t, root, map[string]string{"lib/tests/test_b.py": "from b import b\n\n\ndef test_c():\n    assert b() == 3\n"})
	support.Git(t, root, "commit", "-qam", "one test gone, another one here")
	r := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^\.\.\. lib: shared pytest-testmon history could not be safely replaced; original kept \(it would lose a test or a fingerprint the record holds\)$`)
	lddtest.Equal(t, recordCounts17(t, data), "2 0", "the refused record kept every test it held")
}

// narrowedDeps is a repository whose project lib has two test modules with a
// shared module of their own: tests/test_b.py holds a test that runs b.py and
// one that does not, so a wide change of that module keeps the module's rows
// while only its affected test is left for the PR's CI.
func narrowedDeps(t *testing.T) string {
	t.Helper()
	root := lddtest.Tree(t, map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/deps_a.py":                "def fa(x):\n    return x + 1\n",
		"lib/deps_b.py":                "def fb(x):\n    return x + 2\n",
		"lib/a.py":                     "from deps_a import fa\n\n\ndef a():\n    return fa(1)\n",
		"lib/b.py":                     "from deps_b import fb\n\n\ndef b():\n    return fb(2)\n",
		"lib/tests/conftest.py":        realConftest,
		"lib/tests/test_a.py":          "from a import a\n\n\ndef test_a():\n    assert a() == 2\n",
		"lib/tests/test_b.py":          "from b import b\n\nANSWER = 4\n\n\ndef test_b():\n    assert b() == ANSWER\n\n\ndef test_b_still():\n    assert ANSWER == 4\n",
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "tag", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{
		"lib/deps_a.py":       "LIMIT = 3\n\n\ndef fa(x):\n    return x + 1\n",
		"lib/deps_b.py":       "LIMIT = 4\n\n\ndef fb(x):\n    return x + 2\n",
		"lib/tests/test_a.py": "from a import a\n\n\ndef test_a():\n    assert a() == 2\n    assert a() > 0\n",
	})
	support.Git(t, root, "commit", "-qam", "feat touches a module and two shared ones")
	return root
}

// The owner's case (P40b L2): a wide change makes Jhon run only the test module
// it touched, so testmon judges shared modules whose fingerprints only tests it
// did not run hold — those go stale 0->1 with no replacement. The run publishes
// them, the record keeps every test, and the next worktree of the same commit
// selects nothing: before, that run was refused as a loss and every later
// checkout judged the same modules again.
func TestExecutionsANarrowedRunPublishesWhatItJudgedAndLeftUnrun(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := narrowedDeps(t)
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	support.Git(t, root, "checkout", "-q", "--detach", "base")
	seed17(t, env, root, data, "3 passed")
	lddtest.Equal(t, recordCounts17(t, data), "3 0", "the record holds all three tests as run")
	support.Git(t, root, "checkout", "-q", "feat")

	narrowed := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, narrowed.Code, 0, narrowed.Out())
	lddtest.Match(t, narrowed.Stdout, `(?m)lib: the change reaches about 2 of its 3 tests.*pytest-testmon narrows 1 of them to the tests its record marks affected: tests/test_a\.py`,
		"the run is narrowed to the module the change touched")
	lddtest.Equal(t, pytestSelected(t, narrowed.Stdout), 1, "only the touched module's test runs here")
	lddtest.NoMatch(t, narrowed.Stdout, `original kept`, "the run's verdict on the modules it judged is published")
	lddtest.Equal(t, recordCounts17(t, data), "3 0", "the record the run published kept every test")

	next := filepath.Join(lddtest.Temp(t), "wt")
	support.Git(t, root, "worktree", "add", "-q", "-b", "feat2", next, "feat")
	r := support.Jhon(t, next, env, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, pytestSelected(t, r.Stdout), 0, "a worktree of the same commit starts from the versions the run stored")
	lddtest.NoMatch(t, r.Stdout, `original kept|new DB`, "the record the run published is reused")
}
