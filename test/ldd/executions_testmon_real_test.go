// T255 end to end with real pytest and pytest-testmon: a second worktree of
// the repository narrows from the record the first one built; T299: a cut
// run keeps what it ran, and the progress lines. Skipped without uv, or
// when uv cannot run pytest and pytest-testmon from its cache offline: these
// tests never reach the network.
package ldd

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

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
	probe.Dir, probe.Env = temp(t), env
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
	cache := temp(t)
	env := realUv(t, cache)
	root := tree(t, map[string]string{
		"lib/pyproject.toml": "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/a.py":           "def a():\n    return 1\n",
		"lib/b.py":           "def b():\n    return 2\n",
		"lib/tests/conftest.py": "import os, sys, time\nsys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))\n\n\n" +
			"def pytest_sessionfinish(session):\n    if os.environ.get(\"T299_END_REACHED\"):\n        open(os.environ[\"T299_END_REACHED\"], \"w\").close()\n" +
			"        while not os.path.exists(os.environ[\"T299_END_RELEASE\"]):\n            time.sleep(0.05)\n",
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
		equal(t, r.Code, 0, r.Out())
		return r
	}
	first := run(root)
	match(t, first.Stdout, `--testmon-noselect`, "the main checkout's first run builds the record")
	match(t, first.Stdout, `2 passed`)

	wt := filepath.Join(temp(t), "wt")
	support.Git(t, root, "worktree", "add", "-q", "-b", "feat2", wt, "feat")
	support.Write(t, wt, map[string]string{"lib/b.py": "def b():\n    return 1 + 1\n"})
	dry := support.Jhon(t, wt, env, "executions", "run", "c1", "--affected", "base", "--dry-run")
	equal(t, dry.Code, 0, dry.Out())
	match(t, dry.Stdout, `--testmon --rootdir=`, "the second worktree narrows from the shared record")
	noMatch(t, dry.Stdout, `--testmon-noselect|no record`)
	second := run(wt)
	match(t, second.Stdout, `(?m)^collected 1 item$`, "only the test of the changed file runs")
	match(t, second.Stdout, `(?m)^tests/test_b\.py \.`)
	noMatch(t, second.Stdout, `tests/test_a\.py`)
	match(t, second.Stdout, `=+ 1 passed in `)
}

// realLib is a repository whose project lib has n tests, ten to a module,
// each taking sleep seconds; the one at index block (none when negative)
// blocks while T299_BLOCK is set, after making the file T299_REACHED names:
// until the file T299_RELEASE names exists, or for 120 s. With
// T299_END_REACHED set, pytest's session end makes that file and waits for
// T299_END_RELEASE. Its change c1 is on branch feat, which changes
// lib/lib.py since tag base.
func realLib(t *testing.T, n, block int, sleep float64) string {
	t.Helper()
	files := map[string]string{
		"lib/pyproject.toml": "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/lib.py":         "def f(x):\n    return x + 1\n",
		"lib/tests/conftest.py": "import os, sys, time\nsys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))\n\n\n" +
			"def pytest_sessionfinish(session):\n    if os.environ.get(\"T299_END_REACHED\"):\n        open(os.environ[\"T299_END_REACHED\"], \"w\").close()\n" +
			"        while not os.path.exists(os.environ[\"T299_END_RELEASE\"]):\n            time.sleep(0.05)\n",
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n.tmontmp/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	}
	for m := 0; m*10 < n; m++ {
		src := "import os, time\nfrom lib import f\n"
		for i := m * 10; i < min(n, m*10+10); i++ {
			src += fmt.Sprintf("\n\ndef test_%02d():\n", i)
			if i == block {
				src += "    if os.environ.get(\"T299_BLOCK\"):\n        open(os.environ[\"T299_REACHED\"], \"w\").close()\n" +
					"        end = time.time() + 120\n        while time.time() < end and not os.path.exists(os.environ.get(\"T299_RELEASE\", \"/nonexistent\")):\n            time.sleep(0.05)\n"
			}
			src += fmt.Sprintf("    time.sleep(%g)\n    assert f(%d) == %d\n", sleep, i, i+1)
		}
		files[fmt.Sprintf("lib/tests/test_m%02d.py", m)] = src
	}
	root := tree(t, files)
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
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cache := temp(t)
			env := realUv(t, cache)
			root := realLib(t, 40, c.block, 0)
			data := testmonData(cache, filepath.Join(root, ".git"), "lib")
			reached := filepath.Join(temp(t), "reached")
			blocking := support.Env(append(append([]string{}, env...), "T299_BLOCK=1", "T299_REACHED="+reached)...)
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
			for end := time.Now().Add(60 * time.Second); !exists(reached); time.Sleep(50 * time.Millisecond) {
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
				equal(t, run.ProcessState.ExitCode(), 1, out.String())
				match(t, out.String(), "(?m)^\\.\\.\\. lib: the first run under pytest-testmon hit its 0\\.25 min deadline; "+regexp.QuoteMeta(kept)+"$")
			case "SIGINT":
				equal(t, run.ProcessState.ExitCode(), 130, out.String())
				match(t, out.String(), "(?m)^\\.\\.\\. lib: interrupted by SIGINT; "+regexp.QuoteMeta(kept)+"$")
			case "SIGKILL":
				files, _ := filepath.Glob(data + ".*.building")
				equal(t, len(files), 1, "the killed run's file")
				lockFree(t, files[0])
				data = files[0]
			}
			var pending []string
			for i := c.block; i < 40; i++ {
				pending = append(pending, fmt.Sprintf("lib/tests/test_m%02d.py::test_%02d", i/10, i))
			}
			equal(t, recordCounts(t, data), fmt.Sprintf("%d %d", c.block, 40-c.block), "the tests that finished, no more")
			equal(t, notRunYet(t, data), pending, "the test it was in and every later one are not run yet")

			r := support.Jhon(t, root, env, "executions", "prime")
			equal(t, r.Code, 0, r.Out())
			if c.cut == "SIGKILL" {
				match(t, r.Stdout, fmt.Sprintf(`(?m)^\.\.\. lib: its pytest-testmon record is now what a run that was killed left beside it \(%d of 40 tests ran\)$`, c.block))
				data = testmonData(cache, filepath.Join(root, ".git"), "lib")
			}
			match(t, r.Stdout, fmt.Sprintf(`(?m)^\.\.\. lib: its pytest-testmon record is partial: a cut run kept the record of %d of 40 tests; this run goes on from there`, c.block))
			equal(t, pytestSelected(t, r.Stdout), 40-c.block, "prime selects exactly the tests not run yet")
			match(t, r.Stdout, fmt.Sprintf(`(?m)^=+ %d passed(, \d+ deselected)? in `, 40-c.block))
			equal(t, recordCounts(t, data), "40 0", "every test is run once")
			equal(t, notRunYet(t, data), []string(nil))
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
	cache := temp(t)
	env := realUv(t, cache)
	root := realLib(t, 30, 15, 0)
	scratch := temp(t)
	run := func(n int, held, estimate string) string {
		t.Helper()
		f := func(name string) string { return filepath.Join(scratch, name+strconv.Itoa(n)) }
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
		equal(t, r.wait(t), 0, r.Stderr())
		for _, l := range progressLines(r.Stderr(), "lib") {
			if regexp.MustCompile(`tests finished`).MatchString(l) {
				match(t, l, `^\.\.\. lib: running \d+ s; \d+ of 30 tests finished \(\d+%\)((, now in lib/tests/test_m0[0-2]\.py)?; (no estimate yet|about \d+ (s|min) left (at this run's pace|by the last recorded durations))|; pytest is ending its session)$`)
			}
		}
		return r.Stderr()
	}
	// The first run takes the tests in order: 15 finished before test 15.
	first := run(1, "15", `about \d+ s left at this run's pace`)
	noMatch(t, first, `recorded`, "a first run has no duration an earlier run recorded")
	match(t, first, `(?m)^plugins: testmon-[0-9.]+$`, "pytest's header does not list Jhon's plugin")
	data := testmonData(cache, filepath.Join(root, ".git"), "lib")
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(c.execute("select system_packages from environment").fetchall())`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	noMatch(t, string(out), `jhon`, "the record's packages are the project's")
	// pytest-testmon alone, with no plugin, narrows from that record.
	bare := exec.Command("uv", "run", "--no-project", "--with", "pytest", "--with", "pytest-testmon", "pytest", "--testmon", "--rootdir="+root)
	bare.Dir, bare.Env = filepath.Join(root, "lib"), append(append([]string{}, env...), "TESTMON_DATAFILE="+data)
	b, err := bare.CombinedOutput()
	if err != nil && bare.ProcessState.ExitCode() != 5 {
		t.Fatal(err, string(b))
	}
	noMatch(t, string(b), `packages installed in your Python environment have been changed`)
	equal(t, pytestSelected(t, string(b)), 0, "every test is up to date")
	// A change of code every test runs (pytest-testmon fingerprints code,
	// not comments): the next run estimates by what the first one recorded.
	support.Write(t, root, map[string]string{"lib/lib.py": "def f(x):\n    y = x + 1\n    return y\n"})
	// pytest-testmon takes the quickest recorded first: test 15, held a
	// while in the first run, runs last.
	run(2, "29", `about \d+ (s|min) left by the last recorded durations`)
}
