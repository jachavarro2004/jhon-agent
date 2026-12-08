// With real pytest and pytest-testmon: a checkout whose packages differ from
// those another checkout of the same uv.lock, .python-version and test
// command recorded only by which packages are installed narrows from that
// checkout's tests at its first run, instead of running every test once;
// one where a package's version differs still runs every test once; and a
// virtual environment that grows between runs (as `uv run` installs a
// workspace's members) never runs every test again after the first recorded
// run. Skipped, with the reason logged, without uv or when uv cannot run
// pytest and pytest-testmon from its cache offline: it never reaches the
// network.
package executions

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// siblingRepo is a repository whose project lib has two tests and runs
// testCommand, whose base Python environment is the `.venv` at the top of
// each checkout (gitignored), and whose change c1 changes lib/a.py since
// tag base, on branch feat.
func siblingRepo(t *testing.T) string {
	t.Helper()
	root := lddtest.Tree(t, map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/a.py":                     "def a():\n    return 1\n",
		"lib/b.py":                     "def b():\n    return 2\n",
		"lib/tests/conftest.py":        realConftest,
		"lib/tests/test_a.py":          "from a import a\n\n\ndef test_a():\n    assert a() == 1\n",
		"lib/tests/test_b.py":          "from b import b\n\n\ndef test_b():\n    assert b() == 2\n",
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "tag", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"lib/a.py": "def a():\n    return 1  # feat\n"})
	support.Git(t, root, "commit", "-qam", "feat changes a")
	return root
}

// venvAt makes the `.venv` at the top of the checkout dir, offline, the base
// environment `uv run --no-project` layers pytest and pytest-testmon over;
// skipped when uv cannot make one.
func venvAt(t *testing.T, env []string, dir string) {
	t.Helper()
	c := exec.Command("uv", "venv", "-q", ".venv")
	c.Dir, c.Env = dir, env
	if b, err := c.CombinedOutput(); err != nil {
		t.Skipf("uv cannot make a virtual environment offline: %s", strings.TrimSpace(string(b)))
	}
}

// installInto installs the wheels into the `.venv` of the checkout dir,
// offline, as `uv run` installs a workspace member's dependencies there.
func installInto(t *testing.T, env []string, dir string, wheels ...string) {
	t.Helper()
	c := exec.Command("uv", append([]string{"pip", "install", "-q", "--python", filepath.Join(dir, ".venv", "bin", "python")}, wheels...)...)
	c.Dir, c.Env = dir, env
	if b, err := c.CombinedOutput(); err != nil {
		t.Skipf("uv cannot install a local wheel offline: %s", strings.TrimSpace(string(b)))
	}
}

// runAffected runs `jhon executions run c1 --affected base --force` in dir
// and is its output, how many tests pytest selected and the environment
// pytest-testmon named.
func runAffected(t *testing.T, env []string, name, dir string) (string, int, string) {
	t.Helper()
	r := support.Jhon(t, dir, env, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, r.Code, 0, name, r.Out())
	n := pytestSelected(t, r.Stdout)
	m := testmonEnvLine.FindStringSubmatch(r.Stdout)
	if m == nil {
		t.Fatalf("%s: pytest-testmon named no environment:\n%s", name, r.Stdout)
	}
	t.Logf("%s: %d selected, environment %s", name, n, m[1])
	return r.Stdout, n, m[1]
}

// A new worktree whose venv holds one package more than the one another
// worktree recorded with (same versions otherwise) narrows from that
// worktree's tests at its first run, says so before and after it, and the
// record keeps both environments.
func TestExecutionsAWorktreeWithMorePackagesNarrowsFromItsSiblingAtOnce(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	wheel := harmlessWheel(t, lddtest.Temp(t))
	root := siblingRepo(t)
	venvAt(t, env, root)
	_, n, a := runAffected(t, env, "A first", root)
	lddtest.Equal(t, n, 2, "A's first run runs every test")
	b := filepath.Join(lddtest.Temp(t), "b")
	support.Git(t, root, "worktree", "add", "-q", "-b", "featb", b, "feat")
	venvAt(t, env, b)
	installInto(t, env, b, wheel)

	dry := support.Jhon(t, b, env, "executions", "run", "c1", "--affected", "base", "--dry-run")
	lddtest.Equal(t, dry.Code, 0, dry.Out())
	lddtest.Match(t, dry.Stdout, `lib: this checkout has no tests of its own in pytest-testmon's record: its run narrows from environment `+a+`, the one a checkout with the same uv\.lock, \.python-version and test command used last, when its packages differ from that one's only by which are installed`)

	out, n, bEnv := runAffected(t, env, "B first", b)
	if bEnv == a {
		t.Fatalf("A and B have one environment name, %s, though B has one package more", a)
	}
	lddtest.Equal(t, n, 0, "B narrows from A's tests at its first run")
	lddtest.Match(t, out, `(?m)^\.\.\. lib: narrowed from pytest-testmon environment `+a+` \(same uv\.lock, \.python-version and test command\): 1 package present only here, 0 only there, no version differs$`)
	lddtest.NoMatch(t, out, `first run for this checkout's environment`)
	got := envTests(t, lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib"))
	lddtest.Equal(t, got[a], got[bEnv], "B's environment holds A's tests", got)
	lddtest.Equal(t, len(got), 2, "the record holds both environments", got)
}

// A worktree whose venv holds a package at another version than the one
// another worktree recorded with runs every test once, and says so.
func TestExecutionsAWorktreeWithAnotherPackageVersionRunsEveryTestOnce(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := siblingRepo(t)
	venvAt(t, env, root)
	installInto(t, env, root, wheelOf(t, lddtest.Temp(t), "harmless", "1.0.0"))
	_, n, a := runAffected(t, env, "A first", root)
	lddtest.Equal(t, n, 2, "A's first run runs every test")
	b := filepath.Join(lddtest.Temp(t), "b")
	support.Git(t, root, "worktree", "add", "-q", "-b", "featb", b, "feat")
	venvAt(t, env, b)
	installInto(t, env, b, wheelOf(t, lddtest.Temp(t), "harmless", "2.0.0"))
	out, n, bEnv := runAffected(t, env, "B first", b)
	if bEnv == a {
		t.Fatalf("A and B have one environment name, %s", a)
	}
	lddtest.Equal(t, n, 2, "a package of another version runs every test once")
	lddtest.Match(t, out, `(?m)^\.\.\. lib: first run for this checkout's environment: its packages differ from the ones the record knew, so pytest-testmon ran all the tests it collected`)
	lddtest.NoMatch(t, out, `narrowed from pytest-testmon environment`)
}

// A worktree's venv that grows between its runs, a package more each time,
// never runs every test again after its first recorded run.
func TestExecutionsAGrowingVenvNeverRunsEveryTestAgain(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	wheels := lddtest.Temp(t)
	root := siblingRepo(t)
	venvAt(t, env, root)
	_, n, first := runAffected(t, env, "first", root)
	lddtest.Equal(t, n, 2, "the first run runs every test")
	seen := []string{first}
	for _, pkg := range []string{"harmless", "grown"} {
		installInto(t, env, root, wheelOf(t, wheels, pkg, "1.0.0"))
		out, n, name := runAffected(t, env, "with "+pkg, root)
		for _, s := range seen {
			if s == name {
				t.Fatalf("with %s: the environment %s is not new, though the venv grew", pkg, name)
			}
		}
		lddtest.Equal(t, n, 0, "with "+pkg+": it narrows from the environment of the run before")
		lddtest.Match(t, out, `(?m)^\.\.\. lib: narrowed from pytest-testmon environment `+regexp.QuoteMeta(seen[len(seen)-1])+` `)
		seen = append(seen, name)
	}
}

// A worktree whose venv holds a package at another version, its name spelled
// in another case and with other separators (`Spell_Pkg` there, `spell_pkg`
// here: one distribution), runs every test once: the spelling does not make
// it a package present only on either side.
func TestExecutionsAVersionDifferenceSpelledDifferentlyRunsEveryTest(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := siblingRepo(t)
	venvAt(t, env, root)
	installInto(t, env, root, wheelOf(t, lddtest.Temp(t), "Spell_Pkg", "1.0.0"))
	_, n, a := runAffected(t, env, "A first", root)
	lddtest.Equal(t, n, 2, "A's first run runs every test")
	b := filepath.Join(lddtest.Temp(t), "b")
	support.Git(t, root, "worktree", "add", "-q", "-b", "featb", b, "feat")
	venvAt(t, env, b)
	installInto(t, env, b, wheelOf(t, lddtest.Temp(t), "spell_pkg", "2.0.0"))
	out, n, bEnv := runAffected(t, env, "B first", b)
	if bEnv == a {
		t.Fatalf("A and B have one environment name, %s", a)
	}
	lddtest.Equal(t, n, 2, "a package of another version, spelled otherwise, runs every test once")
	lddtest.NoMatch(t, out, `narrowed from pytest-testmon environment`)
}

// A worktree that narrows from its sibling's tests still runs the test whose
// source changed since the sibling's run.
func TestExecutionsAChangedSourceIsStillSelectedAfterACopy(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	wheel := harmlessWheel(t, lddtest.Temp(t))
	root := siblingRepo(t)
	venvAt(t, env, root)
	_, n, a := runAffected(t, env, "A first", root)
	lddtest.Equal(t, n, 2, "A's first run runs every test")
	b := filepath.Join(lddtest.Temp(t), "b")
	support.Git(t, root, "worktree", "add", "-q", "-b", "featb", b, "feat")
	venvAt(t, env, b)
	installInto(t, env, b, wheel)
	support.Write(t, b, map[string]string{"lib/b.py": "def b():\n    return 1 + 1\n"})
	support.Git(t, b, "commit", "-qam", "b changes b")
	out, n, _ := runAffected(t, env, "B first", b)
	lddtest.Equal(t, n, 1, "the test whose source changed since A's run is selected")
	lddtest.Match(t, out, `(?m)^tests/test_b\.py \.`)
	lddtest.Match(t, out, `narrowed from pytest-testmon environment `+a)
}

// A test the sibling skipped for a package it lacks (importorskip) runs
// once in the worktree that narrows from it and has that package, and
// passes; the sibling's other tests stay narrowed, and the next run runs
// none.
func TestExecutionsATestTheSiblingSkippedRunsOnceWhereItsPackageIsPresent(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	wheel := harmlessWheel(t, lddtest.Temp(t))
	root := siblingRepo(t)
	support.Write(t, root, map[string]string{"lib/tests/test_b.py": "import pytest\n\nfrom b import b\n\n\ndef test_b():\n    pytest.importorskip(\"harmless\")\n    assert b() == 2\n"})
	support.Git(t, root, "commit", "-qam", "test_b needs harmless")
	venvAt(t, env, root)
	out, n, a := runAffected(t, env, "A first", root)
	lddtest.Equal(t, n, 2, "A's first run runs every test")
	lddtest.Match(t, out, `1 passed, 1 skipped`)
	b := filepath.Join(lddtest.Temp(t), "b")
	support.Git(t, root, "worktree", "add", "-q", "-b", "featb", b, "feat")
	venvAt(t, env, b)
	installInto(t, env, b, wheel)
	out, n, _ = runAffected(t, env, "B first", b)
	lddtest.Equal(t, n, 1, "the test A skipped runs here once, A's other test stays narrowed")
	lddtest.Match(t, out, `(?m)^tests/test_b\.py \.`)
	lddtest.Match(t, out, `(?m)^\.\.\. lib: narrowed from pytest-testmon environment `+a+` \(same uv\.lock, \.python-version and test command\): 1 package present only here, 0 only there, no version differs; 1 test the sibling skipped runs here once \(skipped there for a missing package, a skip marker or any other reason\)$`)
	_, n, _ = runAffected(t, env, "B again", b)
	lddtest.Equal(t, n, 0, "the next run runs none")
}

// A sibling a jhon from before recorded says nothing of the tests its runs
// skipped: the worktree never narrows from it, runs as a new environment
// does, the test the sibling skipped included, and says so.
func TestExecutionsASiblingThatDoesNotSayWhatItSkippedIsNotCopied(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	wheel := harmlessWheel(t, lddtest.Temp(t))
	root := siblingRepo(t)
	support.Write(t, root, map[string]string{"lib/tests/test_b.py": "import pytest\n\nfrom b import b\n\n\ndef test_b():\n    pytest.importorskip(\"harmless\")\n    assert b() == 2\n"})
	support.Git(t, root, "commit", "-qam", "test_b needs harmless")
	venvAt(t, env, root)
	out, n, _ := runAffected(t, env, "A first", root)
	lddtest.Equal(t, n, 2, "A's first run runs every test")
	lddtest.Match(t, out, `1 passed, 1 skipped`)
	// What a jhon from before leaves: no note of the skipped tests.
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	if b, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("delete from metadata where dataid like 'jhon:skipped:%'")
c.commit()`, data).CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	b := filepath.Join(lddtest.Temp(t), "b")
	support.Git(t, root, "worktree", "add", "-q", "-b", "featb", b, "feat")
	venvAt(t, env, b)
	installInto(t, env, b, wheel)
	out, n, _ = runAffected(t, env, "B first", b)
	// The change touched test_b's module: the wide run (every test of the
	// record reached, no duration) runs that module, under pytest-testmon.
	lddtest.Equal(t, n >= 1, true, "B selects the test A skipped", n)
	lddtest.Match(t, out, `(?m)^tests/test_b\.py \.`)
	lddtest.NoMatch(t, out, `(?m)^=+ .*\bskipped\b`)
	lddtest.Match(t, out, `(?m)^\.\.\. lib: first run for this checkout's environment: its packages differ from the ones the record knew, so pytest-testmon ran all the tests it collected`)
	lddtest.NoMatch(t, out, `narrowed from pytest-testmon environment`)
}
