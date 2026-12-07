package execution

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// With pytest-xdist workers, the tests run side by side: the progress line
// divides the per-test seconds left by the workers and says how many run,
// in place of the module of the last test started (one of several). Every
// wording of the estimate composes with it. A line with one worker, or
// none (a serial run, or a plugin from before workers), is as before.
func TestTheLineWithWorkersSaysThemAndDividesTheEstimate(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	const head = "running 12 min 30 s; 10 of 30 tests finished (33%)"
	for _, c := range []struct {
		name, state, want string
	}{
		{"recorded durations", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":120,"unrecorded_left":0,"spent":10,"workers":4}`,
			head + "; about 30 s left by the last recorded durations, with 4 workers"},
		{"this run's pace", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":20,"spent":10,"workers":4}`,
			head + "; about 5 s left at this run's pace, with 4 workers"},
		{"recorded durations and the pace", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":30,"unrecorded_left":5,"spent":10,"workers":4}`,
			head + "; about 9 s left by the last recorded durations and this run's pace, with 4 workers"},
		{"the previous packages' durations", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":0,"spent":10,"earlier_left":120,"earlier_tests":20,"earlier":true,"workers":4}`,
			head + "; about 30 s left by the durations recorded with the previous packages, with 4 workers"},
		{"the previous packages' durations and the pace", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":5,"spent":10,"earlier_left":90,"earlier_tests":15,"earlier":true,"workers":4}`,
			head + "; about 24 s left by the durations recorded with the previous packages and this run's pace (5 tests have none), with 4 workers"},
		{"this environment's and the previous packages'", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":30,"unrecorded_left":0,"spent":10,"earlier_left":90,"earlier_tests":10,"earlier":true,"workers":4}`,
			head + "; about 30 s left by the last recorded durations and those recorded with the previous packages, with 4 workers"},
		{"all three", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":30,"unrecorded_left":5,"spent":10,"earlier_left":30,"earlier_tests":5,"earlier":true,"workers":4}`,
			head + "; about 16 s left by the last recorded durations, those recorded with the previous packages and this run's pace (5 tests have none), with 4 workers"},
		{"the pace alone, another environment recorded other tests", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":20,"spent":10,"earlier":true,"workers":4}`,
			head + "; about 5 s left at this run's pace (no recorded duration for 20 tests), with 4 workers"},
		{"minutes", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":960,"unrecorded_left":0,"spent":10,"workers":4}`,
			head + "; about 4 min left by the last recorded durations, with 4 workers"},
		{"too few for a pace", `{"collected":30,"done":9,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":20,"spent":9,"workers":4}`,
			"running 12 min 30 s; 9 of 30 tests finished (30%); no estimate yet, with 4 workers"},
		{"every test finished", `{"collected":30,"done":30,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":0,"spent":30,"workers":4}`,
			"running 12 min 30 s; 30 of 30 tests finished (100%); pytest is ending its session"},
		{"one worker", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":120,"unrecorded_left":0,"spent":10,"workers":1}`,
			head + ", now in t/test_a.py; about 2 min left by the last recorded durations"},
		{"a serial run", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":120,"unrecorded_left":0,"spent":10,"workers":0}`,
			head + ", now in t/test_a.py; about 2 min left by the last recorded durations"},
		{"a plugin from before workers", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":120,"unrecorded_left":0,"spent":10}`,
			head + ", now in t/test_a.py; about 2 min left by the last recorded durations"},
	} {
		p := &Progress{started: at}
		p.read(strings.NewReader(c.state + "\n"))
		if got := p.Line(at.Add(12*time.Minute + 30*time.Second)); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// fakeXdistController is a pytest-xdist controller that loads Jhon's real
// plugin from the folder Jhon put first on PYTHONPATH, with a stand-in for
// pytest's own module: its own collection is empty, as a controller's is;
// each of its workers, as many as its --tx specs (FAKE_PYTEST_TX) start,
// collects t/test_a.py::test_00 to test_29; the first 10 finish, 1 s each.
func fakeXdistController(t *testing.T, dir string) {
	t.Helper()
	write(t, filepath.Join(dir, "stub", "pytest.py"), "def hookimpl(**kw):\n    return lambda f: f\n")
	write(t, filepath.Join(dir, "bin", "pytest"), `#!/usr/bin/env python3
import os, sys
sys.path.insert(0, os.path.join(os.environ["FAKE_PYTEST_DIR"], "stub"))
import _jhon_progress_plugin as plugin


class O:
    pass


tx = os.environ["FAKE_PYTEST_TX"].split()
config = O()
config.testmon_data = O()
config.testmon_data.environment = "e1"
config.getoption = lambda name, default=None: tx if name == "tx" else default
session = O()
session.config = config
session.items = []
plugin.pytest_configure(config)
plugin.pytest_collection_finish(session)
ids = ["t/test_a.py::test_%02d" % i for i in range(30)]
for spec in tx:
    node = O()
    node.config = config
    plugin.pytest_xdist_node_collection_finished(node, ids)
for i in ids[:10]:
    plugin.pytest_runtest_logstart(i, None)
    for when in ("setup", "call", "teardown"):
        r = O()
        r.nodeid, r.when, r.passed, r.duration = i, when, True, 1.0 if when == "call" else 0.0
        plugin.pytest_runtest_logreport(r)
`)
	os.Chmod(filepath.Join(dir, "bin", "pytest"), 0o755)
}

// Jhon's plugin says how many workers pytest-xdist starts, as its --tx
// specs say (`-n 4` is four `popen`, `3*popen` three), and the progress line
// says them; one worker reads as a serial run.
func TestThePluginSaysHowManyWorkersRun(t *testing.T) {
	dir := tempDir(t)
	fakeXdistController(t, dir)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PYTEST_DIR", dir)
	t.Setenv("TESTMON_DATAFILE", "")
	for _, c := range []struct{ tx, want string }{
		{"popen popen popen popen", "10 of 30 tests finished (33%); about 5 s left at this run's pace, with 4 workers"},
		{"3*popen", "10 of 30 tests finished (33%); about 7 s left at this run's pace, with 3 workers"},
		{"popen", "10 of 30 tests finished (33%), now in t/test_a.py; about 20 s left at this run's pace"},
	} {
		t.Setenv("FAKE_PYTEST_TX", c.tx)
		p := NewProgress()
		if o := RunOne("pytest -q", dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Progress: p}); o.Code == nil || *o.Code != 0 {
			t.Fatalf("%s: %+v", c.tx, o)
		}
		if got := p.Line(time.Now()); !strings.HasSuffix(got, "; "+c.want) {
			t.Errorf("--tx %s: %q, want it to end %q", c.tx, got, c.want)
		}
	}
}
