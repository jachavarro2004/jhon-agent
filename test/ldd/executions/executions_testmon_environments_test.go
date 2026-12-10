// T336: one shared pytest-testmon record holds a test environment per set of
// packages. A run never throws away another environment's tests nor the
// tests of its own a narrowed run did not run (E1, E4); Jhon reads the
// checkout's environment's tests only (E3); a run in an environment new to
// the record runs every test once and says so (E5); a record that holds few
// of a project's modules never ends in an empty run that passes (E5);
// environments no checkout uses go (E6); and a record from before
// environments were named is kept as its packages' environment (E7).
//
// No pytest runs here: the fake uv (lddtest.FakeUvScript) says the environment
// it was told (FAKE_UV_ENV) on the plugin's pipe and writes the record it is
// given. executions_testmon_env_real_test.go runs the real pytest-testmon.
package executions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// fakeEnv is one environment of a record envRecord writes: its name, its
// packages and Python as pytest-testmon stores them, and its tests, those
// that ran with a fingerprint of fp (a file with a sha), those pending with
// none, as pytest-testmon 2.4.1 leaves them.
type fakeEnv struct {
	Name     string   `json:"name"`
	Packages string   `json:"packages"`
	Python   string   `json:"python"`
	Ran      []string `json:"ran"`
	Pending  []string `json:"pending"`
	FP       string   `json:"fp"`
	// Hit are tests that ran whose fingerprint is lib/util.py's, which the
	// change touches.
	Hit []string `json:"hit"`
}

// envRecord writes at path a pytest-testmon record of envs, with
// pytest-testmon's own schema. The versions it names are the checkout's: the
// base's lib/util.py, which the change edits (so a run judges it and its hit
// tests), and lib/other.py as every checkout leaves it (so a run judges it
// not); a pending test's own module has no version yet, as a cut run leaves
// it (P40b E1).
func envRecord(t *testing.T, path string, envs ...fakeEnv) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	spec, _ := json.Marshal(envs)
	script := `import json, sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("""
create table metadata (dataid text primary key, data text);
create table environment (id integer primary key asc, environment_name text, system_packages text, python_version text, unique (environment_name, system_packages, python_version));
create table test_execution (id integer primary key asc, environment_id integer, test_name text, duration float, failed bit, forced bit, foreign key(environment_id) references environment(id) on delete cascade);
create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text, unique (filename, fsha, method_checksums));
create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer, primary key (test_execution_id, fingerprint_id), foreign key(test_execution_id) references test_execution(id) on delete cascade, foreign key(fingerprint_id) references file_fp(id)) without rowid;
""")
for e in json.loads(sys.argv[2]):
    env = c.execute("insert into environment (environment_name, system_packages, python_version) values (?, ?, ?)", (e["name"], e["packages"], e["python"])).lastrowid
    fp = c.execute("select id from file_fp where filename = ? and fsha = ?", (e["fp"], sys.argv[4])).fetchone()
    fp = fp[0] if fp else c.execute("insert into file_fp (filename, method_checksums, mtime, fsha) values (?, x'01', 1.0, ?)", (e["fp"], sys.argv[4])).lastrowid
    hit = c.execute("select id from file_fp where filename = 'lib/util.py' and fsha = ?", (sys.argv[3],)).fetchone()
    hit = hit[0] if hit else c.execute("insert into file_fp (filename, method_checksums, mtime, fsha) values ('lib/util.py', x'01', 1.0, ?)", (sys.argv[3],)).lastrowid
    for name in (e["hit"] or []) + (e["ran"] or []) + (e["pending"] or []):
        ran = name not in (e["pending"] or [])
        tid = c.execute("insert into test_execution (environment_id, test_name, duration, failed, forced) values (?, ?, ?, 0, 0)", (env, name, 10 if ran else None)).lastrowid
        if name in (e["hit"] or []):
            f = hit
        elif ran:
            f = fp
        else:
            f = c.execute("insert or ignore into file_fp (filename, method_checksums, mtime, fsha) values (?, x'02', null, null)", (name.split("::")[0],)).lastrowid
        c.execute("insert into test_execution_file_fp values (?, ?)", (tid, f))
c.executescript("pragma user_version=15;")
c.commit()`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("python3", "-I", "-c", script, path, string(spec), lddtest.Version(lddtest.BaseUtil), lddtest.Version(lddtest.OtherFile)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	return path
}

// envTests is, by environment, "<ran> <pending>: <tests>" of the record at
// data, its tests sorted.
func envTests(t *testing.T, data string) map[string]string {
	t.Helper()
	out, err := exec.Command("python3", "-I", "-c", `import json, sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
out = {}
for i, name in c.execute("select id, environment_name from environment"):
    rows = c.execute("select test_name, duration from test_execution where environment_id = ? order by test_name", (i,)).fetchall()
    out[name] = "%d %d: %s" % (sum(1 for r in rows if r[1] is not None), sum(1 for r in rows if r[1] is None), " ".join(r[0] for r in rows))
print(json.dumps(out))`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	got := map[string]string{}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err, string(out))
	}
	return got
}

// envNameOf is the name a run gives the environment of packages and python
// (pytest-testmon's environment_expression, as Jhon passes it).
func envNameOf(packages, python string) string {
	sum := sha256.Sum256([]byte(packages + " python " + python))
	return hex.EncodeToString(sum[:])[:12]
}

const (
	envA = "aaaaaaaaaaaa"
	envB = "bbbbbbbbbbbb"
)

// xs are lib's test test_x's cases from..to-1: tests of a module that exists.
func xs(from, to int) []string {
	var out []string
	for i := from; i < to; i++ {
		out = append(out, "lib/tests/test_util.py::test_x["+string(rune('0'+i))+"]")
	}
	return out
}

// ys are lib's test_two module's test_y's cases from..to-1.
func ys(from, to int) []string {
	var out []string
	for i := from; i < to; i++ {
		out = append(out, "lib/tests/test_two.py::test_y["+string(rune('0'+i))+"]")
	}
	return out
}

// withTwo adds to the change a second test module, test_two.
func withTwo(t *testing.T, p *lddtest.PytestProject) {
	t.Helper()
	support.Write(t, p.Root, map[string]string{"lib/tests/test_two.py": "def test_y(): pass\n"})
	support.Git(t, p.Root, "add", "-A")
	support.Git(t, p.Root, "commit", "-qm", "a second test module")
}

// E1, E4: a run that lost the tests of a module it did not collect
// (pytest-testmon forgets them) and lacks an environment another run added
// leaves the shared record holding both, as they were.
func TestExecutionsKeepsEveryEnvironmentAndWhatANarrowedRunDidNotRun(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	withTwo(t, p)
	envRecord(t, p.Data,
		fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: append(xs(0, 2), ys(0, 2)...), FP: "lib/other.py"},
		fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Ran: []string{"lib/tests/test_b.py::test_b"}, FP: "lib/other.py"})
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"),
		fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 2), FP: "lib/other.py"})
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, envTests(t, p.Data), map[string]string{
		envA: "4 0: " + strings.Join(append(ys(0, 2), xs(0, 2)...), " "),
		envB: "1 0: lib/tests/test_b.py::test_b",
	}, "the run's environment keeps the tests of the module it did not collect, the other its own")
}

// T336 round 2, item 1: of a module the run collected, the run's own rows
// are the truth: a parametrization it no longer found (test_x[2], test_x[3])
// is not put back, though its function still exists.
func TestExecutionsRestoresNoTestOfAModuleTheRunCollected(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	envRecord(t, p.Data, fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"})
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 2), FP: "lib/other.py"})
	for range 2 {
		r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base", "--force")
		lddtest.Equal(t, r.Code, 0, r.Out())
		lddtest.Equal(t, envTests(t, p.Data), map[string]string{envA: "2 0: " + strings.Join(xs(0, 2), " ")}, "the cases the run collected, no more")
	}
	for _, e := range testRuns(lddtest.ReadRecord(t, p.Root)) {
		if e["project"] == "lib" {
			lddtest.Equal(t, e["testmon_environment"], envA, "the record says whose tests the run's are")
		}
	}
}

// E4: a run of an environment new to the record that its deadline cut keeps
// what it ran, beside the environment the record held whole.
func TestExecutionsACutRunOfANewEnvironmentKeepsWhatItRan(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	a := fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	envRecord(t, p.Data, a)
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), a,
		fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Ran: xs(0, 2), Pending: xs(2, 5), FP: "lib/other.py"})
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envB, "FAKE_UV_SLEEP=30"}, "executions", "run", "c1", "--affected", "base", "--timeout", cutMinutes)
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^\.\.\. lib: cut at its `+regexp.QuoteMeta(cutMinutes)+` min deadline; kept the record of 2 of 5 tests`)
	lddtest.Equal(t, envTests(t, p.Data), map[string]string{
		envA: "4 0: " + strings.Join(xs(0, 4), " "),
		envB: "2 3: " + strings.Join(xs(0, 5), " "),
	}, "the new environment's tests it ran, the rest as not run yet, and the other environment whole")
}

// E3: once a checkout's run named its environment, Jhon reads that
// environment's tests only: the estimate counts none of another's.
func TestExecutionsReadsTheCheckoutsEnvironmentOnly(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	envRecord(t, p.Data,
		fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Hit: xs(0, 1), Ran: xs(1, 4), FP: "lib/other.py"},
		fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Hit: xs(1, 9), FP: "lib/other.py"})
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	_, _, notes := p.Plan(t, "--affected", "base")
	lddtest.Match(t, notes, `(?m)^lib: pytest-testmon would run about 1 of its 4 tests`, "environment A's tests only")
}

// A new lock changes the checkout stamp, not necessarily the installed
// environment. Keep the first-run budget but don't predict a full run.
func TestExecutionsANewEnvironmentRunsEveryTestOnceAndSaysSo(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	envRecord(t, p.Data, fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"})
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	support.Write(t, p.Root, map[string]string{"lib/uv.lock": "version = 1\n# pb 2.0\n"})
	support.Git(t, p.Root, "add", "-A")
	support.Git(t, p.Root, "commit", "-qm", "a new dependency")
	var plan lddtest.PlanJSON
	r = p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--dry-run", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	if err := json.Unmarshal([]byte(r.Stdout), &plan); err != nil {
		t.Fatal(err, r.Stdout)
	}
	for _, s := range plan.Plan {
		if s.Project == "lib" {
			lddtest.Equal(t, lddtest.Private(s.Command), lddtest.Private(p.Narrowed()), "the whole project under pytest-testmon")
			lddtest.Equal(t, s.TimeoutMinutes, 180.0, "the first-run deadline")
		}
	}
	notes := strings.Join(plan.Notes, "\n")
	lddtest.Match(t, notes, `(?m)^lib: no matching checkout stamp; shared history contains `+envA+`\. At startup pytest-testmon narrows if the installed environment matches; otherwise it runs all collected tests\.$`)
	lddtest.NoMatch(t, notes, `new to it, or never run to the end`)
}

// fewModules is a repository whose project lib has ten test modules, a
// change since base that touches lib/util.py only, and the fake uv.
func fewModules(t *testing.T) *lddtest.PytestProject {
	t.Helper()
	p := lddtest.NewPytestProject(t)
	files := map[string]string{}
	for i := range 10 {
		files["lib/tests/test_m"+string(rune('0'+i))+".py"] = "def test_a():\n    pass\n"
	}
	support.Write(t, p.Root, files)
	support.Git(t, p.Root, "add", "-A")
	support.Git(t, p.Root, "commit", "-qm", "ten modules")
	support.Git(t, p.Root, "tag", "-f", "base")
	support.Write(t, p.Root, map[string]string{"lib/util.py": "X = 4\n"})
	support.Git(t, p.Root, "commit", "-qam", "touch the source only")
	return p
}

// E5 (L338): a record that holds the tests of 1 of the 10 modules and a
// change that touches no test module never ends in an empty run that
// passes: pytest-testmon runs, under the first-run deadline, and completes
// the record.
func TestExecutionsARecordOfFewModulesNeverEndsInAnEmptyPass(t *testing.T) {
	t.Parallel()
	p := fewModules(t)
	envRecord(t, p.Data, fakeEnv{Name: "default", Packages: "pa 1.0", Python: "3.12.0", Ran: []string{"lib/tests/test_m0.py::test_a"}, FP: "lib/other.py"})
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), fakeEnv{Name: "default", Packages: "pa 1.0", Python: "3.12.0", Ran: []string{"lib/tests/test_m0.py::test_a"}, FP: "lib/other.py"})
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + made}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^pass +lib$`, "lib's tests ran")
	lddtest.Equal(t, len(p.Calls(t)), 1, "pytest-testmon ran")
	lddtest.Match(t, r.Stdout, `runs what its record holds stale and every test of the modules it holds none of, under the first-run deadline of 180 min, once, to complete the record`)
}

// E6: a run drops from the record the environments no checkout used for 14
// days and those past the 4 used last (one no checkout remembers first),
// never its own; while another run holds a copy of the record, none.
func TestExecutionsPrunesEnvironmentsNoCheckoutUses(t *testing.T) {
	t.Parallel()
	for _, held := range []bool{false, true} {
		p := lddtest.NewPytestProject(t)
		names := []string{envA, "cccccccccccc", "dddddddddddd", "eeeeeeeeeeee", "ffffffffffff", "999999999999", "888888888888"}
		var envs []fakeEnv
		for i, n := range names {
			envs = append(envs, fakeEnv{Name: n, Packages: "p " + n, Python: "3.12.0", Ran: xs(i, i+1), FP: "lib/other.py"})
		}
		envRecord(t, p.Data, envs...)
		made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), envs...)
		// When a checkout last used each, in days; 999… none remembers.
		for n, days := range map[string]int{"cccccccccccc": 1, "dddddddddddd": 2, "eeeeeeeeeeee": 30, "ffffffffffff": 40, "888888888888": 3} {
			memory := p.Data + ".env-" + strings.Repeat(n[:1], 16)
			support.Write(t, filepath.Dir(memory), map[string]string{filepath.Base(memory): n + "\n"})
			when := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
			if err := os.Chtimes(memory, when, when); err != nil {
				t.Fatal(err)
			}
		}
		if held {
			other := p.Data + ".7-7.run"
			support.Write(t, filepath.Dir(other), map[string]string{filepath.Base(other): "", filepath.Base(other) + ".lock": ""})
			f, err := os.Open(other + ".lock")
			if err != nil {
				t.Fatal(err)
			}
			if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			defer f.Close()
		}
		r := p.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
		lddtest.Equal(t, r.Code, 0, r.Out())
		var got []string
		for n := range envTests(t, p.Data) {
			got = append(got, n)
		}
		want := []string{"888888888888", envA, "cccccccccccc", "dddddddddddd"}
		if held {
			want = names
		}
		lddtest.Equal(t, lddtest.SortedCopy(got), lddtest.SortedCopy(want), held)
		lddtest.Equal(t, lddtest.Exists(p.Data+".env-ffffffffffffffff"), held, "a memory older than 14 days goes with them", held)
	}
}

// E7: a record from before environments were named (`default`) is kept as
// the environment of the packages it recorded, and the run says so.
func TestExecutionsAdoptsTheRecordFromBeforeEnvironments(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	envRecord(t, p.Data, fakeEnv{Name: "default", Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 2), FP: "lib/other.py"})
	name := envNameOf("pa 1.0", "3.12.0")
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + name}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, "(?m)^\\.\\.\\. lib: its pytest-testmon record from before environments were named \\(`default`\\) is kept as the environment of the packages it recorded: a checkout with those packages narrows from it, one with other packages runs all its tests once, beside it$")
	lddtest.Equal(t, envTests(t, p.Data), map[string]string{name: "2 0: " + strings.Join(xs(0, 2), " ")}, "its tests, under its packages' name")
	r = p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + name}, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.NoMatch(t, r.Stdout, `before environments were named`, "said once")
}

// ageMemories makes every memory of an environment beside the record at
// data as old as days.
func ageMemories(t *testing.T, data string, days int) {
	t.Helper()
	files, _ := filepath.Glob(data + ".env-*")
	if len(files) == 0 {
		t.Fatal("no memory beside the record")
	}
	when := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	for _, f := range files {
		if err := os.Chtimes(f, when, when); err != nil {
			t.Fatal(err)
		}
	}
}

// T336 round 2, item 2: a checkout whose environment a run pruned says, on
// its next run, why its tests run whole: its environment's record was
// dropped, not that its lock or command are new. The worktree that pruned it
// has another uv.lock, so no checkout of the first one's stamp has an
// environment it could narrow from.
func TestExecutionsSaysWhyAPrunedEnvironmentRunsWhole(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	q := p.Worktree(t)
	support.Write(t, q.Root, map[string]string{"lib/uv.lock": "version = 1\n# pb 2.0\n"})
	support.Git(t, q.Root, "add", "-A")
	support.Git(t, q.Root, "commit", "-qm", "another lock")
	x := fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	y := fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Ran: xs(0, 4), FP: "lib/other.py"}
	envRecord(t, p.Data, x)
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	ageMemories(t, p.Data, 20)
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), x, y)
	r = q.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envB}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	got := envTests(t, p.Data)
	lddtest.Equal(t, len(got), 1, "A, unused for 20 days, is pruned", got)
	_, _, notes := p.Plan(t, "--affected", "base")
	lddtest.Match(t, notes, `(?m)^lib: first run for this checkout's environment: its record was dropped, since no checkout had used it for 14 days, so all its tests run once \(1 test function in 1 module\) and are recorded beside the other environments', under the first-run deadline of 180 min; later runs are narrowed$`)
	lddtest.NoMatch(t, notes, `uv\.lock`)
}

// T336 round 2, item 3: pruning never drops the run's own environment, even
// when its memory is older than 14 days and more environments than the
// record keeps were used since.
func TestExecutionsPruningKeepsTheRunsOwnEnvironment(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	envRecord(t, p.Data, fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 1), FP: "lib/other.py"})
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	ageMemories(t, p.Data, 30)
	envs := []fakeEnv{{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Ran: xs(0, 1), FP: "lib/other.py"}}
	for i, n := range []string{"cccccccccccc", "dddddddddddd", "eeeeeeeeeeee", "ffffffffffff", "999999999999"} {
		envs = append(envs, fakeEnv{Name: n, Packages: "p " + n, Python: "3.12.0", Ran: xs(i+1, i+2), FP: "lib/other.py"})
		memory := p.Data + ".env-" + strings.Repeat(n[:1], 16)
		support.Write(t, filepath.Dir(memory), map[string]string{filepath.Base(memory): n + "\n"})
		when := time.Now().Add(-time.Duration(i+1) * time.Hour)
		if err := os.Chtimes(memory, when, when); err != nil {
			t.Fatal(err)
		}
	}
	made := envRecord(t, filepath.Join(lddtest.Temp(t), "made.db"), envs...)
	r = p.Jhon(t, []string{"FAKE_UV_RECORD=" + made, "FAKE_UV_ENV=" + envA}, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, r.Code, 0, r.Out())
	got := envTests(t, p.Data)
	if _, ok := got[envA]; !ok || len(got) != 4 {
		t.Errorf("the record keeps %v, want the run's own and the 3 used last", got)
	}
}

// T336 round 2, item 4: two worktrees with one command and one lock whose
// runs report different environments: from each one's second run on, Jhon
// reads its own environment's tests.
func TestExecutionsReadsEachCheckoutsOwnEnvironment(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	q := p.Worktree(t)
	envRecord(t, p.Data,
		fakeEnv{Name: envA, Packages: "pa 1.0", Python: "3.12.0", Hit: xs(0, 1), Ran: xs(1, 4), FP: "lib/other.py"},
		fakeEnv{Name: envB, Packages: "pa 1.0, pb 2.0", Python: "3.12.0", Hit: xs(1, 3), Ran: xs(3, 6), FP: "lib/other.py"})
	runIn := func(c *lddtest.PytestProject, env string) {
		t.Helper()
		r := c.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_ENV=" + env}, "executions", "run", "c1", "--affected", "base", "--force")
		lddtest.Equal(t, r.Code, 0, r.Out())
	}
	estimate := func(c *lddtest.PytestProject) string {
		t.Helper()
		_, _, notes := c.Plan(t, "--affected", "base")
		m := regexp.MustCompile(`(?m)^lib: pytest-testmon would run about (\d+ of its \d+) tests`).FindStringSubmatch(notes)
		if m == nil {
			t.Fatalf("no estimate:\n%s", notes)
		}
		return m[1]
	}
	runIn(p, envA)
	runIn(q, envB)
	for range 2 {
		lddtest.Equal(t, estimate(p), "1 of its 4", "p reads environment A's tests")
		lddtest.Equal(t, estimate(q), "2 of its 5", "q reads environment B's tests")
		runIn(p, envA)
		runIn(q, envB)
	}
}

// T336 round 2, item 5, the owner's decision (L351): a unit's run over a
// record that holds few of the project's modules runs none of them, as on
// main ("a unit's run never runs half the suite"): exit 0, and its note
// says why and what to run.
func TestExecutionsAUnitRunOverARecordOfFewModulesRunsNone(t *testing.T) {
	t.Parallel()
	p := fewModules(t)
	// The change's base is the ten modules' commit: its change is lib/util.py.
	support.Git(t, p.Root, "branch", "-f", "main", "base")
	envRecord(t, p.Data, fakeEnv{Name: "default", Packages: "pa 1.0", Python: "3.12.0", Ran: []string{"lib/tests/test_m0.py::test_a"}, FP: "lib/other.py"})
	r := p.Jhon(t, []string{"FAKE_UV_RECORD="}, "executions", "run", "c1", "--affected")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, p.Calls(t), []string{}, "nothing of lib runs")
	lddtest.NoMatch(t, r.Stdout, `(?m)^pass +lib$`)
	lddtest.Match(t, r.Stdout, "(?m)^note       lib: "+regexp.QuoteMeta("its pytest-testmon record holds tests of 1 of the 11 test modules pytest collects in it, and pytest-testmon would run every test of 10 more (10 test functions of its 11) whatever changed, which no recorded duration estimates: a run its deadline cuts writes no record, so every run would run them all again (the same run with `--timeout <minutes>` gives it the time to end once and complete the record; or `jhon executions forget lib` drops it, and `jhon executions prime --timeout <minutes>` builds it whole); no test module of it changed, so none runs here, and the rest is left to the PR's CI, whose green checks test the delivery")+"$")
	// The delivery does not take it as the tested tree.
	d := p.Jhon(t, nil, "deliver", "check", "c1")
	lddtest.Match(t, d.Stdout, `(?m)^merge  not ready$`)
	lddtest.Match(t, d.Stdout, regexp.QuoteMeta("the last test run was a unit's (`--affected` with no base), which runs only what changed since the change's last passing run: run `jhon executions run c1 --affected <base>` for the whole change, then `jhon deliver check`"))
}
