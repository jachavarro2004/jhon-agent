package execution

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A new uv.lock is a new pytest-testmon environment, which holds no duration
// of any test: the progress line estimates the tests left by the durations
// the nearest earlier environment recorded for them, says so, and counts
// the tests only this run's pace estimates. With durations of the run's own
// environment, or no record at all, the line is what it was.
func TestTheEstimateSaysWhichDurationsItUsed(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, state, want string
	}{
		{"the previous packages' durations alone", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":0,"spent":10,"earlier_left":120,"earlier_tests":20,"earlier":true}`,
			"about 2 min left by the durations recorded with the previous packages"},
		{"the previous packages' durations and the pace", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":5,"spent":10,"earlier_left":90,"earlier_tests":15,"earlier":true}`,
			"about 2 min left by the durations recorded with the previous packages and this run's pace (5 tests have none)"},
		{"one test has none", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":1,"spent":10,"earlier_left":59,"earlier_tests":19,"earlier":true}`,
			"about 1 min left by the durations recorded with the previous packages and this run's pace (1 test has none)"},
		{"this environment's and the previous packages'", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":30,"unrecorded_left":0,"spent":10,"earlier_left":60,"earlier_tests":10,"earlier":true}`,
			"about 2 min left by the last recorded durations and those recorded with the previous packages"},
		{"all three", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":30,"unrecorded_left":5,"spent":10,"earlier_left":30,"earlier_tests":5,"earlier":true}`,
			"about 1 min left by the last recorded durations, those recorded with the previous packages and this run's pace (5 tests have none)"},
		{"the pace alone, another environment recorded other tests", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":20,"spent":10,"earlier_left":0,"earlier_tests":0,"earlier":true}`,
			"about 20 s left at this run's pace (no recorded duration for 20 tests)"},
		{"the previous packages' durations, too few for a pace", `{"collected":30,"done":9,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":5,"spent":9,"earlier_left":90,"earlier_tests":16,"earlier":true}`,
			"no estimate yet"},
		// What a plugin without the new fields sends (an older one): as before.
		{"an older plugin's line, recorded", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":60,"unrecorded_left":0,"spent":10}`,
			"about 1 min left by the last recorded durations"},
		{"an older plugin's line, the pace", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":0,"unrecorded_left":20,"spent":10}`,
			"about 20 s left at this run's pace"},
		{"this environment's durations and the pace, another environment recorded other tests", `{"collected":30,"done":10,"module":"t/test_a.py","recorded_left":30,"unrecorded_left":5,"spent":10,"earlier_left":0,"earlier_tests":0,"earlier":true}`,
			"about 35 s left by the last recorded durations and this run's pace"},
	} {
		p := &Progress{started: at}
		p.read(strings.NewReader(c.state + "\n"))
		want := "running 12 min 30 s; 10 of 30 tests finished (33%), now in t/test_a.py; " + c.want
		if strings.Contains(c.state, `"done":9,`) {
			want = "running 12 min 30 s; 9 of 30 tests finished (30%), now in t/test_a.py; " + c.want
		}
		if got := p.Line(at.Add(12*time.Minute + 30*time.Second)); got != want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, want)
		}
	}
}

// fakePytest is a pytest that loads Jhon's real plugin from the folder Jhon
// put first on PYTHONPATH, with a stand-in for pytest's own module: it
// collects the 30 tests t/test_a.py::test_00 to test_29 in the environment
// env, finishes the first 10 (1 s each by their reports) and ends, so the
// progress line is the one of that point. It writes into the file `collect`
// in its folder the seconds the plugin took when pytest had collected.
func fakePytest(t *testing.T, dir string) {
	t.Helper()
	write(t, filepath.Join(dir, "stub", "pytest.py"), "def hookimpl(**kw):\n    return lambda f: f\n")
	write(t, filepath.Join(dir, "bin", "pytest"), `#!/usr/bin/env python3
import os, sys, time
sys.path.insert(0, os.path.join(os.environ["FAKE_PYTEST_DIR"], "stub"))
import _jhon_progress_plugin as plugin


class O:
    pass


config = O()
config.testmon_data = O()
config.testmon_data.environment = os.environ["FAKE_PYTEST_ENV"]
session = O()
session.config = config
session.items = []
for i in range(30):
    item = O()
    item.nodeid = "t/test_a.py::test_%02d" % i
    session.items.append(item)
plugin.pytest_configure(config)
start = time.monotonic()
plugin.pytest_collection_finish(session)
took = time.monotonic() - start
for item in session.items[:10]:
    plugin.pytest_runtest_logstart(item.nodeid, None)
    for when in ("setup", "call", "teardown"):
        r = O()
        r.nodeid, r.when, r.passed, r.duration = item.nodeid, when, True, 1.0 if when == "call" else 0.0
        plugin.pytest_runtest_logreport(r)
open(os.path.join(os.environ["FAKE_PYTEST_DIR"], "collect"), "w").write("%f" % took)
`)
	os.Chmod(filepath.Join(dir, "bin", "pytest"), 0o755)
}

// recordRows are an environment's rows in a fixture record: its name, its id
// in the environment table, and its tests' durations by name.
type recordRows struct {
	Name      string             `json:"name"`
	ID        int                `json:"id"`
	Durations map[string]float64 `json:"durations"`
}

// testmonRecord writes at path a pytest-testmon record holding envs, their
// rows written in that order (the last one's the most recently written).
func testmonRecord(t *testing.T, path string, envs ...recordRows) {
	t.Helper()
	b, _ := json.Marshal(envs)
	cmd := exec.Command("python3", "-I", "-c", `import json, sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table environment (id integer primary key, environment_name text, system_packages text, python_version text); create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit)")
for e in json.load(sys.stdin):
    c.execute("insert into environment values (?, ?, 'pk', '3.12')", (e["id"], e["name"]))
    c.executemany("insert into test_execution (environment_id, test_name, duration, failed, forced) values (?, ?, ?, 0, 0)", [(e["id"], n, d) for n, d in sorted((e["durations"] or {}).items())])
c.commit()`, path)
	cmd.Stdin = strings.NewReader(string(b))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
}

// durations are tests from..to-1 of t/test_a.py, each of seconds.
func durations(from, to int, seconds float64) map[string]float64 {
	out := map[string]float64{}
	for i := from; i < to; i++ {
		out["t/test_a.py::test_"+strconv.Itoa(i/10)+strconv.Itoa(i%10)] = seconds
	}
	return out
}

// progressOfFakePytest runs the fake pytest in the environment env over the
// record at data ("" for none) and is the progress line it leaves, 12 min
// 30 s after it started, and the seconds the plugin took at collection.
func progressOfFakePytest(t *testing.T, dir, data, env string) (string, float64) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PYTEST_DIR", dir)
	t.Setenv("FAKE_PYTEST_ENV", env)
	t.Setenv("TESTMON_DATAFILE", data)
	p := NewProgress()
	if o := RunOne("pytest -q", dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Progress: p}); o.Code == nil || *o.Code != 0 {
		t.Fatalf("%+v", o)
	}
	b, err := os.ReadFile(filepath.Join(dir, "collect"))
	if err != nil {
		t.Fatal("the fake pytest did not end:", err)
	}
	took, _ := strconv.ParseFloat(string(b), 64)
	return p.Line(p.started.Add(12*time.Minute + 30*time.Second)), took
}

func TestANewEnvironmentIsEstimatedByTheNearestEarlierOnesDurations(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 runs Jhon's plugin")
	}
	const now, previous, older = "aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc"
	head := "running 12 min 30 s; 10 of 30 tests finished (33%), now in t/test_a.py; "
	for _, c := range []struct {
		name string
		envs []recordRows
		want string
	}{
		{"every test left has a duration in the previous environment",
			[]recordRows{{now, 1, nil}, {previous, 2, durations(0, 30, 6)}},
			"about 2 min left by the durations recorded with the previous packages"},
		{"some tests are new to every environment",
			[]recordRows{{now, 1, nil}, {previous, 2, durations(0, 25, 6)}},
			"about 2 min left by the durations recorded with the previous packages and this run's pace (5 tests have none)"},
		// The older environment's rows were written first, though its id is
		// the higher: the one written last is the nearest; a test it lacks
		// takes the older one's.
		{"the nearest of two earlier environments",
			[]recordRows{{older, 3, durations(0, 30, 60)}, {now, 1, nil}, {previous, 2, durations(0, 25, 6)}},
			"about 7 min left by the durations recorded with the previous packages"},
		{"the run's environment holds some, the previous one the rest",
			[]recordRows{{previous, 2, durations(0, 30, 6)}, {now, 1, durations(10, 20, 3)}},
			"about 2 min left by the last recorded durations and those recorded with the previous packages"},
		{"another environment recorded none of these tests",
			[]recordRows{{now, 1, nil}, {previous, 2, map[string]float64{"t/test_z.py::test_other": 6}}},
			"about 20 s left at this run's pace (no recorded duration for 20 tests)"},
		// As before.
		{"the run's environment holds every test",
			[]recordRows{{previous, 2, durations(0, 30, 6)}, {now, 1, durations(0, 30, 3)}},
			"about 1 min left by the last recorded durations"},
		{"the run's environment holds some, no other environment the rest",
			[]recordRows{{now, 1, durations(10, 25, 2)}},
			"about 35 s left by the last recorded durations and this run's pace"},
		{"no record", nil, "about 20 s left at this run's pace"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := tempDir(t)
			fakePytest(t, dir)
			data := filepath.Join(dir, "testmon.db")
			if c.envs != nil {
				testmonRecord(t, data, c.envs...)
			}
			before, _ := os.ReadFile(data)
			got, _ := progressOfFakePytest(t, dir, data, now)
			if got != head+c.want {
				t.Errorf("\n got %q\nwant %q", got, head+c.want)
			}
			if after, _ := os.ReadFile(data); string(after) != string(before) {
				t.Error("reading the durations changed the record")
			}
		})
	}
}

// The earlier environments are read only when the run's own lacks a
// collected test, and their read is bounded: an earlier environment of
// 20,000 rows does not hold pytest's collection past a second.
func TestReadingAnEarlierEnvironmentIsBounded(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 runs Jhon's plugin")
	}
	big := durations(0, 30, 6)
	for i := range 20000 {
		big["t/test_big.py::test_"+strconv.Itoa(i)] = 1
	}
	for _, c := range []struct {
		name string
		envs []recordRows
		want string
	}{
		{"read", []recordRows{{"aaaaaaaaaaaa", 1, nil}, {"bbbbbbbbbbbb", 2, big}}, "about 2 min left by the durations recorded with the previous packages"},
		{"not read", []recordRows{{"bbbbbbbbbbbb", 2, big}, {"aaaaaaaaaaaa", 1, durations(0, 30, 3)}}, "about 1 min left by the last recorded durations"},
	} {
		dir := tempDir(t)
		fakePytest(t, dir)
		data := filepath.Join(dir, "testmon.db")
		testmonRecord(t, data, c.envs...)
		got, took := progressOfFakePytest(t, dir, data, "aaaaaaaaaaaa")
		if !strings.HasSuffix(got, "; "+c.want) {
			t.Errorf("%s: %q", c.name, got)
		}
		t.Logf("%s: the plugin took %.3f s at collection, over a record of 20,030 earlier rows", c.name, took)
		if took > 1 {
			t.Errorf("%s: the plugin held the collection %.3f s", c.name, took)
		}
	}
}
