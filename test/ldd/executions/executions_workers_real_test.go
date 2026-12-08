// With real pytest, pytest-testmon and pytest-xdist: a project whose test
// command runs its tests with workers (`-n 4`) is run as written. Jhon's
// plugin loads in the controller only, its count reaches all of the tests,
// the time left is divided by the workers and says them, pytest-testmon's
// environment is the serial command's, its selection after an edit holds,
// and a first run cut by a stop says it kept none of what finished. Skipped,
// with the reason logged, without uv or when uv cannot run pytest,
// pytest-testmon and pytest-xdist from its cache offline: it never reaches
// the network.
package executions

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

const (
	serialCommand  = "uv run --no-project --with pytest --with pytest-xdist pytest"
	workersCommand = serialCommand + " -n 4"
)

// realXdist is realUv's environment when uv can also run pytest-xdist
// offline; it skips the test when it cannot.
func realXdist(t *testing.T, cache string) []string {
	t.Helper()
	env := realUv(t, cache)
	probe := exec.Command("uv", "run", "--with", "pytest-testmon", "--no-project", "--with", "pytest", "--with", "pytest-xdist", "pytest", "--version")
	probe.Dir, probe.Env = lddtest.Temp(t), env
	if b, err := probe.CombinedOutput(); err != nil {
		t.Skipf("uv cannot run pytest-xdist offline: %s", b)
	}
	t.Log("runs the real pytest-testmon and pytest-xdist through uv, offline")
	return env
}

// workersConftest puts lib on sys.path; with WORKERS_PROBE naming a folder,
// each pytest process writes there whether Jhon's plugin is loaded in it and
// the JHON_PYTEST variables it sees; with WORKERS_END_REACHED set, the
// controller's session end makes that file and waits for
// WORKERS_END_RELEASE's.
const workersConftest = `import json, os, sys, time
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))


def pytest_configure(config):
    if os.environ.get("WORKERS_PROBE"):
        with open(os.path.join(os.environ["WORKERS_PROBE"], "%d.json" % os.getpid()), "w") as f:
            json.dump({"worker": os.environ.get("PYTEST_XDIST_WORKER", ""), "plugin": "_jhon_progress_plugin" in sys.modules,
                       "env": sorted(k for k in os.environ if k.startswith("JHON_PYTEST"))}, f)


def pytest_sessionfinish(session):
    if os.environ.get("WORKERS_END_REACHED") and not os.environ.get("PYTEST_XDIST_WORKER"):
        open(os.environ["WORKERS_END_REACHED"], "w").write(str(os.getpid()))
        while not os.path.exists(os.environ["WORKERS_END_RELEASE"]):
            try:
                time.sleep(0.05)
            except KeyboardInterrupt:
                pass
`

// workersLib is a repository whose project lib runs command and has 40
// tests in 4 modules, each taking sleep seconds; those of test_m01.py call
// lib/other.py, the others lib/lib.py. Its change c1 is on branch feat,
// which changes lib/lib.py since tag base.
func workersLib(t *testing.T, command string, sleep float64) string {
	t.Helper()
	files := map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/lib.py":                   "def f(x):\n    return x + 1\n",
		"lib/other.py":                 "def f(x):\n    return x + 1\n",
		"lib/tests/conftest.py":        workersConftest,
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + command + "\n",
	}
	for m := 0; m < 4; m++ {
		from := "lib"
		if m == 1 {
			from = "other"
		}
		src := "import time\nfrom " + from + " import f\n"
		for i := m * 10; i < m*10+10; i++ {
			src += fmt.Sprintf("\n\ndef test_%02d():\n    time.sleep(%g)\n    assert f(%d) == %d\n", i, sleep, i, i+1)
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

// workersItems is pytest-xdist's `4 workers [40 items]`.
var workersItems = regexp.MustCompile(`(?m)^4 workers \[(\d+) items?\]$`)

func TestExecutionsRunsATestCommandWithWorkersWithRealXdist(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realXdist(t, cache)
	root := workersLib(t, serialCommand, 0.25)
	// The serial command builds the record.
	r := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	m := testmonEnvLine.FindStringSubmatch(r.Stdout)
	if m == nil {
		t.Fatalf("pytest-testmon named no environment:\n%s", r.Stdout)
	}
	serialEnv := m[1]

	// The command with workers, after an edit the 30 tests that call lib.py reach.
	support.Write(t, root, map[string]string{
		"openspec/config.yaml": "test_command_override:\n  lib: " + workersCommand + "\n",
		"lib/lib.py":           "def f(x):\n    y = x\n    return y + 1\n",
	})
	support.Git(t, root, "commit", "-qam", "workers; f changes")
	probe, scratch := lddtest.Temp(t), lddtest.Temp(t)
	reached, release := filepath.Join(scratch, "reached"), filepath.Join(scratch, "release")
	t.Cleanup(func() { os.WriteFile(release, nil, 0o644) })
	endAtCleanup(t, reached)
	run := startJhon(t, root, support.Env(append(append([]string{}, env...), "JHON_EXECUTIONS_PROGRESS=0.2,0.2",
		"WORKERS_PROBE="+probe, "WORKERS_END_REACHED="+reached, "WORKERS_END_RELEASE="+release)...), "executions", "run", "c1", "--affected", "base")
	waitFile(t, reached, run)
	run.waitLines(t, "lib", `; 30 of 30 tests finished \(100%\); pytest is ending its session$`, 1)
	touch(t, release)
	lddtest.Equal(t, run.wait(t), 0, run.Stderr())
	out := run.Stdout()
	if n := workersItems.FindStringSubmatch(out); n == nil || n[1] != "30" {
		t.Fatalf("pytest-xdist did not run the 30 tests f reaches on 4 workers:\n%s", out)
	}
	if m := testmonEnvLine.FindStringSubmatch(out); m == nil || m[1] != serialEnv {
		t.Errorf("the environment with workers is %v, the serial command's %s:\n%s", m, serialEnv, out)
	}
	// The estimate is the recorded seconds left divided by the 4 workers
	// (each test took about 0.25 s): undivided it would be 4 times that.
	estimate := regexp.MustCompile(`; (\d+) of 30 tests finished \(\d+%\); about (\d+) s left by the last recorded durations, with 4 workers$`)
	estimated := 0
	for _, l := range progressLines(run.Stderr(), "lib") {
		lddtest.NoMatch(t, l, `now in`, "a module is one of several")
		if e := estimate.FindStringSubmatch(l); e != nil {
			done, _ := strconv.Atoi(e[1])
			s, _ := strconv.Atoi(e[2])
			if limit := float64(30-done)*0.4/4 + 1.5; float64(s) > limit {
				t.Errorf("%q: over the %.1f s the 4 workers take", l, limit)
			}
			if done <= 20 {
				estimated++
			}
		}
	}
	if estimated == 0 {
		t.Errorf("no line estimated the time left with 4 workers:\n%s", run.Stderr())
	}
	// Jhon's plugin is the controller's alone: no worker loads it or sees
	// its pipe.
	entries, _ := os.ReadDir(probe)
	workers := 0
	for _, e := range entries {
		var p struct {
			Worker string
			Plugin bool
			Env    []string
		}
		b, _ := os.ReadFile(filepath.Join(probe, e.Name()))
		if err := json.Unmarshal(b, &p); err != nil {
			t.Fatal(err, string(b))
		}
		if p.Worker == "" {
			lddtest.Equal(t, p.Plugin, true, "the controller loads Jhon's plugin")
		} else {
			workers++
			lddtest.Equal(t, p.Plugin, false, p.Worker, "loads no plugin of Jhon's")
		}
		lddtest.Equal(t, len(p.Env), 0, p.Worker, "no JHON_PYTEST variable reaches pytest's processes")
	}
	lddtest.Equal(t, workers, 4)

	// An edit of what one module's tests call selects those alone.
	support.Write(t, root, map[string]string{"lib/other.py": "def f(x):\n    z = x\n    return z + 1\n"})
	support.Git(t, root, "commit", "-qam", "other changes")
	r = support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	if n := workersItems.FindStringSubmatch(r.Stdout); n == nil || n[1] != "10" {
		t.Fatalf("pytest-testmon did not select test_m01.py's 10 tests:\n%s", r.Stdout)
	}
	lddtest.Match(t, r.Stdout, `=+ 10 passed in `)
}

func TestExecutionsAStoppedFirstRunWithWorkersSaysItKeptNoneWithRealXdist(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realXdist(t, cache)
	root := workersLib(t, workersCommand, 1)
	run := startJhon(t, root, support.Env(append(append([]string{}, env...), "JHON_EXECUTIONS_PROGRESS=0.2,0.2")...), "executions", "run", "c1", "--affected", "base")
	run.waitLines(t, "lib", `; ([4-9]|[1-3]\d) of 40 tests finished`, 1)
	run.cmd.Process.Signal(syscall.SIGINT)
	lddtest.Equal(t, run.wait(t), 130, run.Stderr())
	lddtest.Match(t, run.Stdout(), "(?m)^\\.\\.\\. lib: interrupted by SIGINT; kept none of the \\d+ tests that finished: under pytest-xdist, pytest-testmon writes a worker's tests only every 250 of them or at the session's end; ")
	lddtest.Equal(t, recordCounts(t, lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")), "", "no record")
}
