package execution

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// A run whose pytest-testmon environment is new to its copy of the record
// narrows from an environment Jhon named (the last used first) whose Python
// is the run's and whose packages differ from the run's only by which are
// installed: Jhon's plugin, in the run's own Python before pytest-testmon
// reads the record, copies that environment's tests and their fingerprints
// under the run's name and packages, and says which one it copied. Any other
// record is left as it was.

// siblingEnv is an environment of a fixture record: its packages and Python
// as pytest-testmon stores them, and its tests, each with the files of its
// fingerprints.
type siblingEnv struct {
	Name     string              `json:"name"`
	Packages any                 `json:"packages"` // nil is SQL NULL, not an empty list
	Python   string              `json:"python"`
	Tests    map[string][]string `json:"tests"`
}

// siblingRecord writes at path a pytest-testmon record of envs, with
// pytest-testmon's own schema.
func siblingRecord(t *testing.T, path string, envs ...siblingEnv) {
	t.Helper()
	b, _ := json.Marshal(envs)
	cmd := exec.Command("python3", "-I", "-c", `import json, sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("""
create table metadata (dataid text primary key, data text);
create table environment (id integer primary key asc, environment_name text, system_packages text, python_version text, unique (environment_name, system_packages, python_version));
create table test_execution (id integer primary key asc, environment_id integer, test_name text, duration float, failed bit, forced bit, foreign key(environment_id) references environment(id) on delete cascade);
create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text, unique (filename, fsha, method_checksums));
create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer, primary key (test_execution_id, fingerprint_id), foreign key(test_execution_id) references test_execution(id) on delete cascade, foreign key(fingerprint_id) references file_fp(id)) without rowid;
""")
for e in json.load(sys.stdin):
    env = c.execute("insert into environment (environment_name, system_packages, python_version) values (?, ?, ?)", (e["name"], e["packages"], e["python"])).lastrowid
    for test, files in sorted(e["tests"].items()):
        tid = c.execute("insert into test_execution (environment_id, test_name, duration, failed, forced) values (?, ?, 1.5, 0, 0)", (env, test)).lastrowid
        for f in files:
            row = c.execute("select id from file_fp where filename = ?", (f,)).fetchone()
            fp = row[0] if row else c.execute("insert into file_fp (filename, method_checksums, mtime, fsha) values (?, x'01', 1.0, 'abc')", (f,)).lastrowid
            c.execute("insert into test_execution_file_fp values (?, ?)", (tid, fp))
c.commit()`, path)
	cmd.Stdin = strings.NewReader(string(b))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// siblingRows is the record at path as siblingRecord writes it: each
// environment by name, with its tests and their fingerprints' files.
func siblingRows(t *testing.T, path string) map[string]siblingEnv {
	t.Helper()
	out, err := exec.Command("python3", "-I", "-c", `import json, sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
out = {}
for i, name, packages, python in c.execute("select id, environment_name, system_packages, python_version from environment"):
    tests = {}
    for tid, test in c.execute("select id, test_name from test_execution where environment_id = ? and duration = 1.5 and failed = 0", (i,)):
        tests[test] = sorted(r[0] for r in c.execute("select f.filename from test_execution_file_fp x join file_fp f on f.id = x.fingerprint_id where x.test_execution_id = ?", (tid,)))
    out[name] = {"name": name, "packages": packages, "python": python, "tests": tests}
print(json.dumps(out))`, path).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	got := map[string]siblingEnv{}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err, string(out))
	}
	return got
}

// fakeTestmonPytest is a pytest that loads Jhon's real plugin from the folder
// Jhon put first on PYTHONPATH, with stand-ins for pytest's module and
// pytest-testmon's: pytest-testmon's environment expression evaluates to
// FAKE_PYTEST_ENV and its installed packages are FAKE_PACKAGES (patch
// versions kept, as drop_patch_version leaves "M.m"). It configures, says
// what it collected (none), reports FAKE_REPORTS (`<nodeid>|<when>|<outcome>`
// separated by `;`, an outcome `xfail` an expected failure) and ends.
func fakeTestmonPytest(t *testing.T, dir string) {
	t.Helper()
	write(t, filepath.Join(dir, "stub", "pytest.py"), "def hookimpl(**kw):\n    return lambda f: f\n")
	write(t, filepath.Join(dir, "stub", "testmon", "__init__.py"), "")
	write(t, filepath.Join(dir, "stub", "testmon", "common.py"), "import os\ndef get_system_packages(ignore=None):\n    return os.environ['FAKE_PACKAGES']\ndef drop_patch_version(s):\n    return s\n")
	write(t, filepath.Join(dir, "stub", "testmon", "testmon_core.py"), "import os\ndef eval_environment(expression, **kw):\n    return os.environ['FAKE_PYTEST_ENV'] if expression else ''\n")
	write(t, filepath.Join(dir, "bin", "pytest"), `#!/usr/bin/env python3
import os, sys
sys.path.insert(0, os.path.join(os.environ["FAKE_PYTEST_DIR"], "stub"))
import _jhon_progress_plugin as plugin


class O:
    pass


config = O()
config.getoption = lambda name, default=None: None
config.getini = lambda name: [] if name == "testmon_ignore_dependencies" else "the expression"
config.testmon_data = O()
config.testmon_data.environment = os.environ["FAKE_PYTEST_ENV"]
session = O()
session.config = config
session.items = []
for nodeid in os.getenv("FAKE_COLLECTED", "").split():
    item = O()
    item.nodeid = nodeid
    session.items.append(item)
plugin.pytest_configure(config)
plugin.pytest_collection_finish(session)
for spec in filter(None, os.environ.get("FAKE_REPORTS", "").split(";")):
    r = O()
    r.nodeid, r.when, outcome = spec.split("|")
    r.outcome, r.duration = "skipped" if outcome == "xfail" else outcome, 0.0
    r.passed, r.skipped, r.failed = r.outcome == "passed", r.outcome == "skipped", r.outcome == "failed"
    if outcome == "xfail":
        r.wasxfail = ""
    plugin.pytest_runtest_logreport(r)
plugin.pytest_sessionfinish(session)
`)
	os.Chmod(filepath.Join(dir, "bin", "pytest"), 0o755)
}

func TestARunNarrowsFromTheLastUsedSiblingWhosePackagesDifferOnlyByPresence(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 runs Jhon's plugin")
	}
	out, err := exec.Command("python3", "-I", "-c", `import sys; print("%d.%d.%d" % sys.version_info[:3])`).Output()
	if err != nil {
		t.Fatal(err)
	}
	python := strings.TrimSpace(string(out))
	// keyless is an environment a jhon from before skipped tests were kept
	// recorded: the record names none of its skipped tests, not even none.
	const run, a, b, keyless = "999999999999", "aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc"
	tests := map[string][]string{"t/test_a.py::test_x": {"lib/a.py", "t/test_a.py"}, "t/test_a.py::test_y": {"lib/b.py"}}
	other := map[string][]string{"t/test_a.py::test_z": {"lib/c.py"}}
	for _, c := range []struct {
		name     string
		record   []siblingEnv
		siblings []string
		packages string
		// from is the environment copied, "" when none is (the record is
		// left as it was); here and there the packages present only in
		// the run's environment and only in that one.
		from        string
		here, there int
	}{
		{"a superset of the packages", []siblingEnv{{a, "pa 1.0", python, tests}}, []string{a}, "pa 1.0, pb 2.0", a, 1, 0},
		{"packages present on either side only", []siblingEnv{{a, "pa 1.0, pc 3.0, pd 1.0", python, tests}}, []string{a}, "pa 1.0, pb 2.0", a, 1, 2},
		{"the last used first", []siblingEnv{{a, "pa 1.0", python, other}, {b, "pa 1.0", python, tests}}, []string{b, a}, "pa 1.0, pb 2.0", b, 1, 0},
		{"the next when the last used has a package of another version", []siblingEnv{{a, "pa 1.0", python, tests}, {b, "pa 1.1", python, other}}, []string{b, a}, "pa 1.0, pb 2.0", a, 1, 0},
		{"unknown source packages", []siblingEnv{{a, nil, python, tests}}, []string{a}, "pa 2.0", "", 0, 0},
		{"source version missing", []siblingEnv{{a, "pa", python, tests}}, []string{a}, "pa 2.0", "", 0, 0},
		{"unusable target packages", []siblingEnv{{a, "pa 1.0", python, tests}}, []string{a}, "pa 2.0,pb 3.0", "", 0, 0},
		{"empty source list", []siblingEnv{{a, "", python, tests}}, []string{a}, "pa 2.0", a, 1, 0},
		{"empty target list", []siblingEnv{{a, "pa 1.0", python, tests}}, []string{a}, "", a, 0, 1},
		{"a package of another version", []siblingEnv{{a, "pa 1.1", python, tests}}, []string{a}, "pa 1.0, pb 2.0", "", 0, 0},
		{"a package of another version spelled in another case", []siblingEnv{{a, "Pillow 9.5", python, tests}}, []string{a}, "pb 1.0, pillow 11.0", "", 0, 0},
		{"a package of another version spelled with other separators", []siblingEnv{{a, "zope.interface 6.1", python, tests}}, []string{a}, "pb 1.0, zope-interface 7.0", "", 0, 0},
		{"another Python", []siblingEnv{{a, "pa 1.0", "3.0.0", tests}}, []string{a}, "pa 1.0, pb 2.0", "", 0, 0},
		{"an environment Jhon did not name", []siblingEnv{{a, "pa 1.0", python, tests}}, []string{b}, "pa 1.0, pb 2.0", "", 0, 0},
		{"none named", []siblingEnv{{a, "pa 1.0", python, tests}}, nil, "pa 1.0, pb 2.0", "", 0, 0},
		{"the run's environment is in the record", []siblingEnv{{a, "pa 1.0", python, tests}, {run, "pa 1.0, pb 2.0", python, other}}, []string{a}, "pa 1.0, pb 2.0", "", 0, 0},
		{"the next when the last used does not say which tests it skipped", []siblingEnv{{keyless, "pa 1.0", python, other}, {a, "pa 1.0", python, tests}}, []string{keyless, a}, "pa 1.0, pb 2.0", a, 1, 0},
		{"only one that does not say which tests it skipped", []siblingEnv{{keyless, "pa 1.0", python, tests}}, []string{keyless}, "pa 1.0, pb 2.0", "", 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := tempDir(t)
			fakeTestmonPytest(t, dir)
			data := filepath.Join(dir, "testmon.db")
			siblingRecord(t, data, c.record...)
			for _, e := range c.record {
				if e.Name != keyless {
					skippedIn(t, data, e.Name)
				}
			}
			before := siblingRows(t, data)
			t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
			t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("FAKE_PYTEST_DIR", dir)
			t.Setenv("FAKE_PYTEST_ENV", run)
			t.Setenv("FAKE_PACKAGES", c.packages)
			t.Setenv("TESTMON_DATAFILE", data)
			p := NewProgress()
			if o := RunOne("pytest -q", dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Progress: p, Siblings: c.siblings}); o.Code == nil || *o.Code != 0 {
				t.Fatalf("%+v", o)
			}
			if got, want := p.NarrowedFrom(), (Narrowed{From: c.from, OnlyHere: c.here, OnlyThere: c.there}); got != want {
				t.Errorf("the plugin says it narrowed from %+v, want %+v", got, want)
			}
			after := siblingRows(t, data)
			if c.from == "" {
				if !reflect.DeepEqual(after, before) {
					t.Errorf("the record changed:\n%v\nwant\n%v", after, before)
				}
				return
			}
			want := before
			want[run] = siblingEnv{run, c.packages, python, before[c.from].Tests}
			if !reflect.DeepEqual(after, want) {
				t.Errorf("the record:\n%v\nwant\n%v", after, want)
			}
		})
	}
}

func TestNative17SiblingProgressUsesNodeDurations(t *testing.T) {
	dir := tempDir(t)
	fakeTestmonPytest(t, dir)
	data := filepath.Join(dir, "testmon%23?#.db")
	readFixtureSQL(t, data, readFixture17+`update test set duration=30 where duration is not null;`)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PYTEST_DIR", dir)
	t.Setenv("FAKE_PYTEST_ENV", "one")
	t.Setenv("FAKE_COLLECTED", "test_db.py::TestDb::test_query[1] test_unheld.py::test_other")
	t.Setenv("TESTMON_DATAFILE", data)
	p := NewProgress()
	if o := RunOne("pytest -q", dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Progress: p}); o.Code == nil || *o.Code != 0 {
		t.Fatalf("%+v", o)
	}
	if got := p.Line(time.Now()); !strings.HasSuffix(got, "about 1 min left by the last recorded durations and those recorded with the previous packages") {
		t.Fatal(got)
	}
}

// A numeric ID that exists only in another environment isn't a usable edge.
func TestNative17SiblingCopyRollsBackUnresolvedIDs(t *testing.T) {
	dir := tempDir(t)
	fakeTestmonPytest(t, dir)
	python, err := exec.Command("python3", "-I", "-c", `import platform; print(platform.python_version())`).Output()
	if err != nil {
		t.Fatal(err)
	}
	const source, target = "aaaaaaaaaaaa", "bbbbbbbbbbbb"
	data := filepath.Join(dir, "testmon.db")
	readFixtureSQL(t, data, readFixture17+`update environment set environment_name='`+source+`', python_version='`+strings.TrimSpace(string(python))+`' where id=1;
update test set deps=deps(789) where file_id=3 and name='::test_pass';`)
	skippedIn(t, data, source)
	before, ok := TestmonEnvironments(data)
	if !ok {
		t.Fatal("could not read source environments")
	}
	if got := runFakeTestmonPytest(t, dir, data, target, "new 1.0", "", []string{source}); got.From != "" {
		t.Fatal("adopted an unresolved edge", got)
	}
	if after, ok := TestmonEnvironments(data); !ok || !slices.Equal(before, after) {
		t.Fatalf("partially copied environments: %v, originally %v", after, before)
	}
}

// envRecordOf writes at data a record holding environments of these names.
func envRecordOf(t *testing.T, data string, names ...string) {
	t.Helper()
	var envs []siblingEnv
	for _, n := range names {
		envs = append(envs, siblingEnv{n, "p " + n, "3.12.0", map[string][]string{"t/test_" + n + ".py::test_a": {"lib/a.py"}}})
	}
	siblingRecord(t, data, envs...)
}

// remembered makes the memory of the checkout top, of stamp, name env, used
// ago.
func remembered(t *testing.T, data, stamp, top, env string, ago time.Duration) {
	t.Helper()
	Remember(data, stamp, top, env)
	when := time.Now().Add(-ago)
	if err := os.Chtimes(data+memoryPrefix+stamp+"-"+checkoutKey(top), when, when); err != nil {
		t.Fatal(err)
	}
}

// A checkout reads its own last environment while the record holds it, else
// the one a checkout of its stamp used last that the record holds; and it
// names every environment of its stamp the record holds, the last used
// first, as those its run may narrow from. One whose stamp has none in the
// record is new, as before.
func TestCurrentEnvReadsTheLastUsedEnvironmentOfItsStamp(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	const stamp, otherStamp = "0123456789abcdef", "fedcba9876543210"
	const own, sib1, sib2, gone, foreign = "aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc", "dddddddddddd", "eeeeeeeeeeee"
	for _, c := range []struct {
		name   string
		record []string
		// mem is each checkout's memory: its environment and how many
		// hours ago it used it; "me" is the checkout asked about.
		mem  map[string][2]any
		want Env
	}{
		{"its own", []string{own, sib1, sib2}, map[string][2]any{"me": {own, 5}, "w1": {sib1, 1}, "w2": {sib2, 3}},
			Env{Name: own, From: []string{sib1, sib2, own}}},
		{"none of its own: its stamp's last used", []string{sib1, sib2}, map[string][2]any{"w1": {sib1, 4}, "w2": {sib2, 2}},
			Env{Name: sib2, Sibling: true, From: []string{sib2, sib1}}},
		{"its own gone from the record", []string{sib1}, map[string][2]any{"me": {gone, 1}, "w1": {sib1, 2}},
			Env{Name: sib1, Sibling: true, From: []string{sib1}}},
		{"the last used gone from the record", []string{sib2}, map[string][2]any{"w1": {gone, 1}, "w2": {sib2, 2}},
			Env{Name: sib2, Sibling: true, From: []string{sib2}}},
		{"another stamp's only", []string{foreign}, map[string][2]any{"other": {foreign, 1}},
			Env{New: true, Known: []string{foreign}}},
		{"its own gone, no other of its stamp", []string{foreign}, map[string][2]any{"me": {gone, 1}, "other": {foreign, 1}},
			Env{New: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := tempDir(t)
			data := filepath.Join(dir, "0123456789abcdef.db")
			envRecordOf(t, data, c.record...)
			for top, m := range c.mem {
				s := stamp
				if top == "other" {
					s = otherStamp
				}
				remembered(t, data, s, "/"+top, m[0].(string), time.Duration(m[1].(int))*time.Hour)
			}
			if got := CurrentEnv(data, stamp, "/me"); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// The end of a run whose environment is a copy keeps the copy, and pruning
// at EnvKeep drops an environment no checkout remembers before any a
// checkout remembers, however long ago that one was used.
func TestTheMergeKeepsACopiedEnvironmentAndPrunesTheUnrememberedFirst(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 merges the pytest-testmon record")
	}
	const stamp, copied = "0123456789abcdef", "999999999999"
	dir := tempDir(t)
	shared := filepath.Join(dir, "0123456789abcdef.db")
	names := []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc", "dddddddddddd"}
	envRecordOf(t, shared, names...)
	copy := shared + ".1-2.run"
	envRecordOf(t, copy, append(slices.Clone(names), copied)...)
	// a, b and c are remembered, c ten days ago; d, written last, by none.
	for i, n := range names[:3] {
		remembered(t, shared, stamp, "/w"+n, n, []time.Duration{time.Hour, 2 * time.Hour, 240 * time.Hour}[i])
	}
	if _, ok := mergeEnvironments(shared, copy, "", copied, nil); !ok {
		t.Fatal("the merge did not run")
	}
	got := siblingRows(t, copy)
	var kept []string
	for _, n := range append(slices.Clone(names), copied) {
		if _, ok := got[n]; ok {
			kept = append(kept, n)
		}
	}
	if want := []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc", copied}; !reflect.DeepEqual(kept, want) {
		t.Errorf("the record keeps %v, want %v", kept, want)
	}
}

// skippedIn notes in the record at data that the run of env skipped tests,
// as Jhon's plugin keeps it.
func skippedIn(t *testing.T, data, env string, tests ...string) {
	t.Helper()
	b, _ := json.Marshal(append([]string{}, tests...))
	if out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("insert or replace into metadata values (?, ?)", ("jhon:skipped:" + sys.argv[2], sys.argv[3]))
c.commit()`, data, env, string(b)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// skippedOf is what the record at data notes the run of each environment
// skipped, by environment.
func skippedOf(t *testing.T, data string) map[string][]string {
	t.Helper()
	out, err := exec.Command("python3", "-I", "-c", `import json, sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(json.dumps({k[len("jhon:skipped:"):]: json.loads(v) for k, v in c.execute("select dataid, data from metadata where dataid like 'jhon:skipped:%'")}))`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	got := map[string][]string{}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err, string(out))
	}
	return got
}

// runFakeTestmonPytest runs fakeTestmonPytest over the record at data in
// the environment run with packages, naming siblings, and is what the
// plugin said it narrowed from.
func runFakeTestmonPytest(t *testing.T, dir, data, run, packages, reports string, siblings []string) Narrowed {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PYTEST_DIR", dir)
	t.Setenv("FAKE_PYTEST_ENV", run)
	t.Setenv("FAKE_PACKAGES", packages)
	t.Setenv("FAKE_REPORTS", reports)
	t.Setenv("TESTMON_DATAFILE", data)
	p := NewProgress()
	if o := RunOne("pytest -q", dir, Run{Stdout: os.Stderr, Deadline: time.Minute, Progress: p, Siblings: siblings}); o.Code == nil || *o.Code != 0 {
		t.Fatalf("%+v", o)
	}
	return p.NarrowedFrom()
}

// A copy from a sibling leaves out the tests the sibling's run skipped (a
// test skipped for a package it lacks), so pytest-testmon runs them here
// once; the note counts those the sibling holds.
func TestACopyLeavesOutTheTestsTheSiblingSkipped(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 runs Jhon's plugin")
	}
	out, err := exec.Command("python3", "-I", "-c", `import sys; print("%d.%d.%d" % sys.version_info[:3])`).Output()
	if err != nil {
		t.Fatal(err)
	}
	python := strings.TrimSpace(string(out))
	const run, a = "999999999999", "aaaaaaaaaaaa"
	tests := map[string][]string{"t/test_a.py::test_x": {"lib/a.py"}, "t/test_a.py::test_y": {"lib/b.py"}, "t/test_a.py::test_z": {"lib/c.py"}}
	dir := tempDir(t)
	fakeTestmonPytest(t, dir)
	data := filepath.Join(dir, "testmon.db")
	siblingRecord(t, data, siblingEnv{a, "pa 1.0", python, tests})
	skippedIn(t, data, a, "t/test_a.py::test_y", "t/test_gone.py::test_q")
	got := runFakeTestmonPytest(t, dir, data, run, "pa 1.0, pb 2.0", "", []string{a})
	if want := (Narrowed{From: a, OnlyHere: 1, Skipped: 1}); got != want {
		t.Errorf("the plugin says it narrowed from %+v, want %+v", got, want)
	}
	rows := siblingRows(t, data)
	want := map[string][]string{"t/test_a.py::test_x": {"lib/a.py"}, "t/test_a.py::test_z": {"lib/c.py"}}
	if !reflect.DeepEqual(rows[run].Tests, want) {
		t.Errorf("the copy holds %v, want %v", rows[run].Tests, want)
	}
	if !reflect.DeepEqual(rows[a].Tests, tests) {
		t.Errorf("the sibling holds %v, want %v", rows[a].Tests, tests)
	}
}

// The plugin notes in the record, by environment, the tests its run skipped
// (in their setup or their call, an expected failure not counted), and
// keeps those an earlier run skipped that this one did not run.
func TestThePluginNotesTheTestsARunSkipped(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 runs Jhon's plugin")
	}
	const run = "999999999999"
	dir := tempDir(t)
	fakeTestmonPytest(t, dir)
	data := filepath.Join(dir, "testmon.db")
	siblingRecord(t, data, siblingEnv{run, "pa 1.0", "3.12.0", map[string][]string{"t/test_a.py::test_x": {"lib/a.py"}}})
	skippedIn(t, data, run, "t/old.py::test_skipped_before", "t/ran.py::test_passes_now")
	runFakeTestmonPytest(t, dir, data, run, "pa 1.0", "t/a.py::test_marked|setup|skipped;t/a.py::test_importorskip|setup|passed;t/a.py::test_importorskip|call|skipped;t/a.py::test_xfail|call|xfail;t/ran.py::test_passes_now|setup|passed;t/ran.py::test_passes_now|call|passed", nil)
	want := map[string][]string{run: {"t/a.py::test_importorskip", "t/a.py::test_marked", "t/old.py::test_skipped_before"}}
	if got := skippedOf(t, data); !reflect.DeepEqual(got, want) {
		t.Errorf("the record notes %v, want %v", got, want)
	}
}

// The end of a run carries the skipped tests the shared record notes of
// every other environment (another run's, newer than the copy's), and keeps
// its own environment's as the run noted them.
func TestTheMergeCarriesTheSkippedTestsOfTheOtherEnvironments(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 merges the pytest-testmon record")
	}
	const own, other = "999999999999", "aaaaaaaaaaaa"
	dir := tempDir(t)
	shared := filepath.Join(dir, "0123456789abcdef.db")
	envRecordOf(t, shared, other, own)
	skippedIn(t, shared, other, "t/test_a.py::test_new_skip")
	skippedIn(t, shared, own, "t/test_a.py::test_stale")
	copy := shared + ".1-2.run"
	envRecordOf(t, copy, other, own)
	skippedIn(t, copy, other)
	skippedIn(t, copy, own, "t/test_a.py::test_now")
	if _, ok := mergeEnvironments(shared, copy, "", own, nil); !ok {
		t.Fatal("the merge did not run")
	}
	want := map[string][]string{other: {"t/test_a.py::test_new_skip"}, own: {"t/test_a.py::test_now"}}
	if got := skippedOf(t, copy); !reflect.DeepEqual(got, want) {
		t.Errorf("the record notes %v, want %v", got, want)
	}
}

// A run that skipped no test still notes that it skipped none: a sibling
// that notes nothing is one a jhon from before recorded, never copied from.
func TestThePluginNotesThatARunSkippedNoTest(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 runs Jhon's plugin")
	}
	const run = "999999999999"
	dir := tempDir(t)
	fakeTestmonPytest(t, dir)
	data := filepath.Join(dir, "testmon.db")
	siblingRecord(t, data, siblingEnv{run, "pa 1.0", "3.12.0", map[string][]string{"t/test_a.py::test_x": {"lib/a.py"}}})
	runFakeTestmonPytest(t, dir, data, run, "pa 1.0", "t/test_a.py::test_x|setup|passed;t/test_a.py::test_x|call|passed", nil)
	want := map[string][]string{run: {}}
	if got := skippedOf(t, data); !reflect.DeepEqual(got, want) {
		t.Errorf("the record notes %v, want %v", got, want)
	}
}
