// T255 end to end with real pytest and pytest-testmon: a second worktree of
// the repository narrows from the record the first one built; T299: a cut
// run keeps what it ran, and the progress lines. Skipped without uv, or
// when uv cannot run pytest and pytest-testmon from its cache offline: these
// tests never reach the network.
package executions

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// realUv is the environment in which uv runs pytest-testmon offline, from
// the cache it already has, and the project's own pytest-testmon records
// under cache; it skips the test when uv cannot.
func realUv(t *testing.T, cache string) []string {
	t.Helper()
	uv, err := exec.LookPath("uv")
	if err != nil {
		t.Skip("uv is not on PATH")
	}
	out, err := exec.Command(uv, "cache", "dir").Output()
	if err != nil {
		t.Skip("uv has no cache")
	}
	env := support.Env("XDG_CACHE_HOME="+cache, "UV_CACHE_DIR="+strings.TrimSpace(string(out)), "UV_OFFLINE=1", "UV_NO_PROGRESS=1", "UV_PYTHON_DOWNLOADS=never")
	// The project's test command as an affected run runs it (testCommand).
	probe := exec.Command(uv, "run", "--with", "pytest-testmon", "--no-project", "--with", "pytest", "pytest", "--version")
	probe.Dir, probe.Env = lddtest.Temp(t), env
	if b, err := probe.CombinedOutput(); err != nil {
		t.Skipf("uv cannot run pytest and pytest-testmon offline: %s", strings.TrimSpace(string(b)))
	}
	return env
}

// testCommand runs pytest with no project environment to resolve, so uv
// needs only pytest and pytest-testmon from its cache.
const testCommand = "uv run --no-project --with pytest pytest"

func TestExecutionsASecondWorktreeSelectsOnlyTheAffectedTestsWithRealTestmon(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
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

	run := func(dir string, args ...string) support.Result {
		t.Helper()
		r := support.Jhon(t, dir, env, append([]string{"executions", "run", "c1", "--affected", "base"}, args...)...)
		lddtest.Equal(t, r.Code, 0, r.Out())
		return r
	}
	first := run(root)
	lddtest.Match(t, first.Stdout, `--testmon-noselect`, "the main checkout's first run builds the record")
	lddtest.Match(t, first.Stdout, `2 passed`)

	wt := filepath.Join(lddtest.Temp(t), "wt")
	support.Git(t, root, "worktree", "add", "-q", "-b", "feat2", wt, "feat")
	support.Write(t, wt, map[string]string{"lib/b.py": "def b():\n    return 1 + 1\n"})
	dry := support.Jhon(t, wt, env, "executions", "run", "c1", "--affected", "base", "--dry-run")
	lddtest.Equal(t, dry.Code, 0, dry.Out())
	lddtest.Match(t, dry.Stdout, `--testmon --rootdir=`, "the second worktree narrows from the shared record")
	lddtest.NoMatch(t, dry.Stdout, `--testmon-noselect|no record`)
	second := run(wt)
	lddtest.Match(t, second.Stdout, `(?m)^collected 1 item$`, "only the test of the changed file runs")
	lddtest.Match(t, second.Stdout, `(?m)^tests/test_b\.py \.`)
	lddtest.NoMatch(t, second.Stdout, `tests/test_a\.py`)
	lddtest.Match(t, second.Stdout, `=+ 1 passed in `)
}

// realConftest is realLib's conftest (each file it makes holds pytest's
// pid, which endAtCleanup ends): lib on sys.path; with T299_BETWEEN
// naming a test, pytest is held between that test and the one before it,
// where the verifier's random cuts lost tests (L131 B5): pytest-testmon has
// begun the test's bookkeeping (start_testmon) and pytest has not started
// the test; held after making the file T299_REACHED names, until
// T299_RELEASE's exists; with T299_TEARDOWN naming a test, the same in that
// test's teardown; with T299_END_REACHED set, the session's end makes
// that file and waits for T299_END_RELEASE's, an interrupt included.
const realConftest = `import os, sys, time
import pytest
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))


try:
    from testmon import testmon_core

    _start = testmon_core.TestmonCollector.start_testmon

    def _held_start(self, test_name, next_test_name=None):
        _start(self, test_name, next_test_name)
        if os.environ.get("T299_BETWEEN") and test_name.endswith("::" + os.environ["T299_BETWEEN"]):
            open(os.environ["T299_REACHED"], "w").write(str(os.getpid()))
            while not os.path.exists(os.environ["T299_RELEASE"]):
                time.sleep(0.05)

    testmon_core.TestmonCollector.start_testmon = _held_start
except ImportError:
    pass


@pytest.fixture(autouse=True)
def _t299_teardown(request):
    yield
    if os.environ.get("T299_TEARDOWN") == request.node.name:
        open(os.environ["T299_REACHED"], "w").write(str(os.getpid()))
        while not os.path.exists(os.environ["T299_RELEASE"]):
            time.sleep(0.05)


def pytest_sessionfinish(session):
    if os.environ.get("T299_END_REACHED"):
        open(os.environ["T299_END_REACHED"], "w").write(str(os.getpid()))
        while not os.path.exists(os.environ["T299_END_RELEASE"]):
            try:
                time.sleep(0.05)
            except KeyboardInterrupt:
                pass
`

// realLib is a repository whose project lib has n tests, ten to a module,
// each taking sleep seconds; the one at index block (none when negative)
// blocks while T299_BLOCK is set, after making the file T299_REACHED names:
// until the file T299_RELEASE names exists, or for 120 s. With
// T299_END_REACHED set, pytest's session end makes that file and waits for
// T299_END_RELEASE. Its change c1 is on branch feat, which changes
// lib/lib.py since tag base. Its conftest is realConftest.
func realLib(t *testing.T, n, block int, sleep float64) string {
	t.Helper()
	files := map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/lib.py":                   "def f(x):\n    return x + 1\n",
		"lib/tests/conftest.py":        realConftest,
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n.tmontmp/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	}
	for m := 0; m*10 < n; m++ {
		src := "import os, time\nfrom lib import f\n"
		for i := m * 10; i < min(n, m*10+10); i++ {
			src += fmt.Sprintf("\n\ndef test_%02d():\n", i)
			if i == block {
				src += "    if os.environ.get(\"T299_BLOCK\"):\n        open(os.environ[\"T299_REACHED\"], \"w\").write(str(os.getpid()))\n" +
					"        end = time.time() + 120\n        while time.time() < end and not os.path.exists(os.environ.get(\"T299_RELEASE\", \"/nonexistent\")):\n            time.sleep(0.05)\n"
			}
			src += fmt.Sprintf("    time.sleep(%g)\n    assert f(%d) == %d\n", sleep, i, i+1)
		}
		files[fmt.Sprintf("lib/tests/test_m%02d.py", m)] = src
	}
	root := lddtest.Tree(t, files)
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "tag", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"lib/lib.py": "def f(x):\n    return x + 1  # feat\n"})
	support.Git(t, root, "commit", "-qam", "feat changes lib")
	return root
}

// pytestSelected is how many tests pytest says it selected: collected, less those
// deselected (pytest-testmon leaves a file whose every test is up to date
// out of the collection).
func pytestSelected(t *testing.T, out string) int {
	t.Helper()
	m := regexp.MustCompile(`(?m)^collected (\d+) items?(?: / \d+ deselected / (\d+) selected)?$`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("pytest said nothing of what it collected:\n%s", out)
	}
	n := m[1]
	if m[2] != "" {
		n = m[2]
	}
	v, _ := strconv.Atoi(n)
	return v
}

// notRunYet are the tests the record at data holds as not run yet.
func notRunYet(t *testing.T, data string) []string {
	t.Helper()
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print("\n".join(sorted(r[0] for r in c.execute("select test_name from test_execution where duration is null"))))`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		return strings.Split(s, "\n")
	}
	return nil
}

// T299 part 2 with real pytest and pytest-testmon: a first run cut at 30%
// (its deadline), at 90% (a stop: SIGINT to jhon) and by a SIGKILL of jhon,
// each inside a test, keeps exactly the tests that finished; the test it was
// in and every later one are held as not run yet, and the next prime runs
// exactly those, then the record holds every test as run. A test that did
// not run never counts as run.
func TestExecutionsACutRealPytestRunKeepsWhatItRanAndTheNextRunRunsTheRest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		block int
		cut   string
	}{
		{"30% by the deadline", 12, "deadline"},
		{"90% by a stop", 36, "SIGINT"},
		{"killed", 20, "SIGKILL"},
		// dash, Ubuntu's sh, forks the command where bash execs it (L144).
		{"killed, under a shell that forks", 20, "SIGKILL fork"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cache := lddtest.Temp(t)
			env := realUv(t, cache)
			if c.cut == "SIGKILL fork" {
				env = shellShapes(t)["a shell that forks and waits"](env)
				c.cut = "SIGKILL"
			}
			root := realLib(t, 40, c.block, 0)
			data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
			scratch := lddtest.Temp(t)
			reached, release := filepath.Join(scratch, "reached"), filepath.Join(scratch, "release")
			// Whatever happens, the blocking test stops waiting when the test
			// ends, and no pytest of it is left.
			t.Cleanup(func() { os.WriteFile(release, nil, 0o644) })
			endAtCleanup(t, reached)
			blocking := support.Env(append(append([]string{}, env...), "T299_BLOCK=1", "T299_REACHED="+reached, "T299_RELEASE="+release)...)
			args := []string{"executions", "run", "c1", "--affected", "base"}
			// The deadline is the wall's clock: 15 s is the margin a loaded
			// machine has to start uv and reach the blocking test, which then
			// holds still; a stop and a kill wait for that test itself.
			if c.cut == "deadline" {
				args = append(args, "--timeout", "0.25")
			}
			run := exec.Command(support.Bin(t), args...)
			var out strings.Builder
			run.Dir, run.Env, run.Stdout, run.Stderr = root, blocking, &out, &out
			if err := run.Start(); err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(60 * time.Second); !lddtest.Exists(reached); time.Sleep(50 * time.Millisecond) {
				if time.Now().After(end) {
					run.Process.Kill()
					t.Fatalf("the run never reached test %d:\n%s", c.block, out.String())
				}
			}
			switch c.cut {
			case "SIGINT":
				run.Process.Signal(syscall.SIGINT)
			case "SIGKILL":
				run.Process.Kill()
			}
			run.Wait()
			kept := fmt.Sprintf("kept the record of %d of 40 tests; `jhon executions prime --timeout <minutes>` goes on from there", c.block)
			switch c.cut {
			case "deadline":
				lddtest.Equal(t, run.ProcessState.ExitCode(), 1, out.String())
				lddtest.Match(t, out.String(), "(?m)^\\.\\.\\. lib: the first run under pytest-testmon hit its 0\\.25 min deadline; "+regexp.QuoteMeta(kept)+"$")
			case "SIGINT":
				lddtest.Equal(t, run.ProcessState.ExitCode(), 130, out.String())
				lddtest.Match(t, out.String(), "(?m)^\\.\\.\\. lib: interrupted by SIGINT; "+regexp.QuoteMeta(kept)+"$")
			case "SIGKILL":
				files, _ := filepath.Glob(data + ".*.building")
				lddtest.Equal(t, len(files), 1, "the killed run's file")
				lockFree(t, files[0])
				data = files[0]
			}
			var pending []string
			for i := c.block; i < 40; i++ {
				pending = append(pending, fmt.Sprintf("lib/tests/test_m%02d.py::test_%02d", i/10, i))
			}
			lddtest.Equal(t, recordCounts(t, data), fmt.Sprintf("%d %d", c.block, 40-c.block), "the tests that finished, no more")
			lddtest.Equal(t, notRunYet(t, data), pending, "the test it was in and every later one are not run yet")

			r := support.Jhon(t, root, env, "executions", "prime")
			lddtest.Equal(t, r.Code, 0, r.Out())
			if c.cut == "SIGKILL" {
				lddtest.Match(t, r.Stdout, fmt.Sprintf(`(?m)^\.\.\. lib: its pytest-testmon record is now what a run that was killed left beside it \(%d of 40 tests ran\)$`, c.block))
				data = lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
			}
			lddtest.Match(t, r.Stdout, fmt.Sprintf(`(?m)^\.\.\. lib: its pytest-testmon record is partial: a cut run kept the record of %d of 40 tests; this run goes on from there`, c.block))
			lddtest.Equal(t, pytestSelected(t, r.Stdout), 40-c.block, "prime selects exactly the tests not run yet")
			lddtest.Match(t, r.Stdout, fmt.Sprintf(`(?m)^=+ %d passed(, \d+ deselected)? in `, 40-c.block))
			lddtest.Equal(t, recordCounts(t, data), "40 0", "every test is run once")
			lddtest.Equal(t, notRunYet(t, data), []string(nil))
		})
	}
}

// T299 part 1 with real pytest: Jhon's plugin says how far pytest is, the
// module it is in and an estimate; pytest's header does not list it, and
// pytest-testmon keys the record by the project's own packages, so a run
// without the plugin narrows from the record a run with it built. Each line
// checked is written while pytest is held at a known point (a test that
// waits for a file; the session's end, waiting for another), so its content
// is the same on an idle machine and a loaded one. A first run, which no
// earlier run recorded durations for, never estimates by recorded
// durations; a later run does, by those the first one recorded; once every
// test finished the line says pytest is ending its session.
func TestExecutionsProgressOfARealPytestRun(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := realLib(t, 30, 15, 0)
	scratch := lddtest.Temp(t)
	run := func(n int, held, estimate string) string {
		t.Helper()
		f := func(name string) string { return filepath.Join(scratch, name+strconv.Itoa(n)) }
		endAtCleanup(t, f("reached"), f("end"))
		r := startJhon(t, root, support.Env(append(append([]string{}, env...), "JHON_EXECUTIONS_PROGRESS=0.2,0.2",
			"T299_BLOCK=1", "T299_REACHED="+f("reached"), "T299_RELEASE="+f("release"),
			"T299_END_REACHED="+f("end"), "T299_END_RELEASE="+f("end-release"))...), "executions", "run", "c1", "--affected", "base", "--json")
		waitFile(t, f("reached"), r)
		// Held in test 15: what finished before it, the module of the one running.
		r.waitLines(t, "lib", `^\.\.\. lib: running \d+ s; `+held+` of 30 tests finished \(\d+%\), now in lib/tests/test_m01\.py; `+estimate+`$`, 1)
		touch(t, f("release"))
		waitFile(t, f("end"), r)
		r.waitLines(t, "lib", `^\.\.\. lib: running \d+ s; 30 of 30 tests finished \(100%\); pytest is ending its session$`, 1)
		touch(t, f("end-release"))
		lddtest.Equal(t, r.wait(t), 0, r.Stderr())
		for _, l := range progressLines(r.Stderr(), "lib") {
			if regexp.MustCompile(`tests finished`).MatchString(l) {
				lddtest.Match(t, l, `^\.\.\. lib: running \d+ s; \d+ of 30 tests finished \(\d+%\)((, now in lib/tests/test_m0[0-2]\.py)?; (no estimate yet|about \d+ (s|min) left (at this run's pace|by the last recorded durations))|; pytest is ending its session)$`)
			}
		}
		return r.Stderr()
	}
	// The first run takes the tests in order: 15 finished before test 15.
	first := run(1, "15", `about \d+ s left at this run's pace`)
	lddtest.NoMatch(t, first, `recorded`, "a first run has no duration an earlier run recorded")
	lddtest.Match(t, first, `(?m)^plugins: testmon-[0-9.]+$`, "pytest's header does not list Jhon's plugin")
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(c.execute("select system_packages from environment").fetchall())`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	lddtest.NoMatch(t, string(out), `jhon`, "the record's packages are the project's")
	// pytest-testmon alone, with no plugin, narrows from that record: in
	// the environment the run named (T336), the plugin no package of it.
	bare := exec.Command("uv", "run", "--no-project", "--with", "pytest", "--with", "pytest-testmon==2.4.1", "pytest", "--testmon", "--rootdir="+root, "-o", "environment_expression="+lddtest.EnvExpression)
	bare.Dir, bare.Env = filepath.Join(root, "lib"), append(append([]string{}, env...), "TESTMON_DATAFILE="+data)
	b, err := bare.CombinedOutput()
	if err != nil && bare.ProcessState.ExitCode() != 5 {
		t.Fatal(err, string(b))
	}
	lddtest.NoMatch(t, string(b), `packages installed in your Python environment have been changed`)
	lddtest.Equal(t, pytestSelected(t, string(b)), 0, "every test is up to date")
	// A change of code every test runs (pytest-testmon fingerprints code,
	// not comments): the next run estimates by what the first one recorded.
	support.Write(t, root, map[string]string{"lib/lib.py": "def f(x):\n    y = x + 1\n    return y\n"})
	// pytest-testmon takes the quickest recorded first: test 15, held a
	// while in the first run, runs last.
	run(2, "29", `about \d+ (s|min) left by the last recorded durations`)
}

// T299 B5 (L131): a cut that comes between two tests keeps every test that
// finished. pytest-testmon writes the tests it finished in batches of 250,
// and on an interrupt raised inside a test; raised between two tests (once
// it has begun the next one's bookkeeping, before the test starts) it finds
// no test to leave out and writes nothing of the batch since its last write
// (the verifier: 6 of 23 random cuts, 185 -> 0). Jhon's plugin holds an
// interrupt that comes between two tests until the next test's start, so a
// stop, a SIGTERM to jhon and a SIGKILL of jhon (its command gets SIGTERM)
// all keep the 13 tests before the cut. pytest is held between test 12 and
// test 13 (realConftest) when the signal is sent. An interrupt in a test's
// teardown waits the same way: raised there it can break pytest-testmon's
// write of its batch of 250, which happens in a teardown.
func TestExecutionsACutBetweenTwoTestsKeepsEveryFinishedTest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		where   string
		n, kept int
		sig     syscall.Signal
	}{
		{"T299_BETWEEN=test_13", 40, 13, syscall.SIGINT},
		{"T299_BETWEEN=test_13", 40, 13, syscall.SIGTERM},
		{"T299_BETWEEN=test_13", 40, 13, syscall.SIGKILL},
		{"T299_BETWEEN=test_13 fork", 40, 13, syscall.SIGKILL},
		// In test 249's teardown, before pytest-testmon writes its batch of
		// 250 there: the test finished, and is kept.
		{"T299_TEARDOWN=test_249", 260, 250, syscall.SIGINT},
		{"T299_TEARDOWN=test_249", 260, 250, syscall.SIGKILL},
	} {
		t.Run(c.where+"/"+c.sig.String(), func(t *testing.T) {
			t.Parallel()
			cache := lddtest.Temp(t)
			env := realUv(t, cache)
			where, forks := strings.CutSuffix(c.where, " fork")
			if forks {
				// dash, Ubuntu's sh, forks the command where bash execs it (L144).
				env = shellShapes(t)["a shell that forks and waits"](env)
			}
			root := realLib(t, c.n, -1, 0)
			scratch := lddtest.Temp(t)
			reached, release := filepath.Join(scratch, "reached"), filepath.Join(scratch, "release")
			t.Cleanup(func() { os.WriteFile(release, nil, 0o644) })
			endAtCleanup(t, reached)
			r := startJhon(t, root, support.Env(append(append([]string{}, env...), where, "T299_REACHED="+reached, "T299_RELEASE="+release)...), "executions", "run", "c1", "--affected", "base")
			waitFile(t, reached, r)
			r.cmd.Process.Signal(c.sig)
			if c.sig == syscall.SIGKILL {
				r.wait(t)
			}
			// The interrupt waits for the next test's start: pytest goes on.
			touch(t, release)
			code := r.wait(t)
			data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
			if c.sig == syscall.SIGKILL {
				files, _ := filepath.Glob(data + ".*.building")
				lddtest.Equal(t, len(files), 1, "the killed run's file")
				lockFree(t, files[0])
				data = files[0]
			} else {
				lddtest.Equal(t, code, 128+int(c.sig), r.Stdout()+r.Stderr())
				lddtest.Match(t, r.Stdout()+r.Stderr(), regexp.QuoteMeta(fmt.Sprintf("kept the record of %d of %d tests", c.kept, c.n)))
			}
			var pending []string
			for i := c.kept; i < c.n; i++ {
				pending = append(pending, fmt.Sprintf("lib/tests/test_m%02d.py::test_%02d", i/10, i))
			}
			lddtest.Equal(t, recordCounts(t, data), fmt.Sprintf("%d %d", c.kept, c.n-c.kept), "every test that finished, no more")
			lddtest.Equal(t, notRunYet(t, data), pending)
		})
	}
}

// Ctrl-C twice (L131): the first interrupt gives pytest its grace to end its
// session (up to 30 s); a second ends the run at once. The session's end is
// held here (realConftest, which ignores the interrupt), so only the second
// can end the run.
func TestExecutionsASecondInterruptEndsTheRunAtOnce(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := realLib(t, 20, 5, 0)
	scratch := lddtest.Temp(t)
	reached, end, never := filepath.Join(scratch, "reached"), filepath.Join(scratch, "end"), filepath.Join(scratch, "never")
	endAtCleanup(t, reached, end)
	r := startJhon(t, root, support.Env(append(append([]string{}, env...), "T299_BLOCK=1", "T299_REACHED="+reached, "T299_END_REACHED="+end, "T299_END_RELEASE="+never)...), "executions", "run", "c1", "--affected", "base")
	waitFile(t, reached, r)
	r.cmd.Process.Signal(syscall.SIGINT)
	// The first interrupt reached pytest, which is ending its session.
	waitFile(t, end, r)
	select {
	case <-r.done:
		t.Fatalf("the run ended on the first interrupt, its session's end still held:\n%s", r.Stderr())
	default:
	}
	second := time.Now()
	r.cmd.Process.Signal(syscall.SIGINT)
	lddtest.Equal(t, r.wait(t), 130, r.Stderr())
	if took := time.Since(second); took > 15*time.Second {
		t.Errorf("the second interrupt took %v to end the run (the first's grace is 30 s)", took)
	}
	lddtest.Equal(t, recordCounts(t, lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")), "5 15", "what finished before the first interrupt")
}

// T299 B3 and B6 and the plugin's footprint (L131): with Jhon's plugin a
// test that forks (os.fork, multiprocessing's fork context) prints no
// warning a run without it does not (the plugin starts no thread), a test
// that puts a file of its own on fd 3 and leaves it there finds only what it
// wrote once later tests' events were sent, the
// tests see none of JHON_PYTEST_* and none of Jhon's folder on PYTHONPATH
// or sys.path, and a project module named jhon_pytest imports as the
// project's. With pytest's plugin autoload off the same holds.
func TestExecutionsThePluginLeavesTheTestsAsTheyWere(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := lddtest.Tree(t, map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/jhon_pytest.py":           "WHO = \"project\"\n",
		"lib/tests/conftest.py":        "import os, sys\nsys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))\n",
		"lib/tests/test_a_fork.py":     "import os\n\n\ndef test_fork():\n    pid = os.fork()\n    if pid == 0:\n        os._exit(0)\n    _, st = os.waitpid(pid, 0)\n    assert st == 0\n",
		"lib/tests/test_b_mp.py":       "import multiprocessing\n\n\ndef work(q):\n    q.put(2)\n\n\ndef test_mp_fork():\n    ctx = multiprocessing.get_context(\"fork\")\n    q = ctx.Queue()\n    p = ctx.Process(target=work, args=(q,))\n    p.start()\n    p.join(30)\n    assert p.exitcode == 0 and q.get(timeout=30) == 2\n",
		"lib/tests/test_c_fd3.py":      "import os, tempfile\n\nMINE = tempfile.mkstemp(dir=os.path.dirname(os.path.abspath(__file__)))\n\n\ndef test_fd3_taken():\n    os.dup2(MINE[0], 3)\n    os.write(3, b\"mine\\n\")\n\n\ndef test_fd3_kept():\n    with open(MINE[1], \"rb\") as f:\n        assert f.read() == b\"mine\\n\"\n",
		"lib/tests/test_d_env.py":      "import os, sys, threading\n\n\ndef test_env():\n    assert not [k for k in os.environ if k.startswith(\"JHON_PYTEST\")]\n    assert \"jhon/pytest/\" not in os.environ.get(\"PYTHONPATH\", \"\")\n    assert not [p for p in sys.path if \"jhon/pytest/\" in p]\n    assert threading.active_count() == 1, threading.enumerate()\n    import jhon_pytest\n    assert jhon_pytest.WHO == \"project\"\n",
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	warnings := regexp.MustCompile(`(?m)warnings summary|Warning|multi-threaded`)
	// Without the plugin: pytest alone.
	bare := exec.Command("uv", "run", "--no-project", "--with", "pytest", "pytest")
	bare.Dir, bare.Env = filepath.Join(root, "lib"), env
	b, err := bare.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(b))
	}
	lddtest.Match(t, string(b), `(?m)^=+ 5 passed in `)
	lddtest.Equal(t, warnings.FindAllString(string(b), -1), []string(nil), "pytest alone warns of nothing")
	for _, extra := range [][]string{nil, {"PYTEST_DISABLE_PLUGIN_AUTOLOAD=1"}} {
		r := support.Jhon(t, root, support.Env(append(append([]string{}, env...), extra...)...), "executions", "run", "c1", "--force")
		lddtest.Equal(t, r.Code, 0, r.Out())
		lddtest.Match(t, r.Stdout, `(?m)^=+ 5 passed in `, extra)
		lddtest.Equal(t, warnings.FindAllString(r.Stdout, -1), []string(nil), "no warning pytest alone does not print", extra)
	}
}
