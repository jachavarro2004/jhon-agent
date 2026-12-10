package execution

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"
)

// T138: the tests whose last execution in a pytest-testmon record ran each
// of the files asked about, by file, as TestmonReach counts them.
func TestTestmonReachers(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the record")
	}
	db := filepath.Join(t.TempDir(), "t.db")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into file_fp values (1, 'app/repo/query.py', x'00', 0, 'a'), (2, 'app/repo/other.py', x'00', 0, 'b')")
# t_old reached query.py once, and its last execution no longer does.
c.execute("insert into test_execution values (1, 1, 't_old', 1, 0, 0), (2, 1, 't_db', 1, 0, 0), (3, 1, 't_old', 1, 0, 0), (4, 1, 't_unit', 1, 0, 0)")
c.execute("insert into test_execution_file_fp values (1, 1), (2, 1), (2, 2), (3, 2), (4, 1)")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, db).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	got, ok := TestmonReachers(db, "", []string{"app/repo/query.py", "app/repo/none.py"})
	want := map[string][]string{"app/repo/query.py": {"t_db", "t_unit"}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("reachers: %v %v, want %v", got, ok, want)
	}
	if _, ok := TestmonReachers(filepath.Join(t.TempDir(), "none.db"), "", []string{"a.py"}); ok {
		t.Error("no record reads as one")
	}
}

// P42 E2, E4: a record of several environments with many tests reads its
// reachers at once: each test's last execution is found once, not again for
// every row the files' fingerprints join (98 s on the owner's record of 5
// environments), only what the files asked about need is copied out of the
// record (4.9 s copying the owner's 2.7 M test-fingerprint rows), and they
// are the same.
func TestTestmonReachersOfALargeRecordAnswerAtOnce(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the record")
	}
	const envs, tests, modules = 5, 2500, 240
	db := filepath.Join(t.TempDir(), "history.db")
	// Every environment holds every test; in environment e, test k ran
	// app/repo/query.py when k+e is even. Its last execution is the last
	// environment's (the rows of all of them, env ""), or its environment's.
	// Every test ran each of modules other files too.
	script := `import sqlite3, struct, sys
E, N, M = int(sys.argv[2]), int(sys.argv[3]), int(sys.argv[4])
c = sqlite3.connect(sys.argv[1])
c.executescript("""pragma user_version=17;
create table metadata(dataid text primary key, data text);
create table environment(id integer primary key, environment_name text, system_packages text, python_version text);
create table file(id integer primary key, environment_id integer, path text, fsha text);
create table fp(id integer primary key, file_id integer, checksums blob, stale integer);
create table test(environment_id integer, file_id integer, name text, duration real, failed integer, forced integer, deps blob);""")
for e in range(1, E + 1):
    c.execute("insert into environment values(?, ?, '', '3.12')", (e, "env%d" % e))
    fid, fp = {}, {}
    for path in ["app/repo/query.py", "app/other.py", "tests/test_x.py"] + ["app/m%d.py" % m for m in range(M)]:
        fid[path] = c.execute("insert into file(environment_id, path, fsha) values(?, ?, 's')", (e, path)).lastrowid
        fp[path] = c.execute("insert into fp(file_id, checksums, stale) values(?, x'00', 0)", (fid[path],)).lastrowid
    rows = []
    for k in range(N):
        deps = [fp["tests/test_x.py"], fp["app/other.py"]] + [fp["app/m%d.py" % m] for m in range(M)] + ([fp["app/repo/query.py"]] if (k + e) % 2 == 0 else [])
        rows.append((e, fid["tests/test_x.py"], "::test_%d" % k, struct.pack("=%dI" % len(deps), *deps)))
    c.executemany("insert into test values(?, ?, ?, 1, 0, 0, ?)", rows)
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, db, strconv.Itoa(envs), strconv.Itoa(tests), strconv.Itoa(modules)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	reached := func(e int) []string {
		var names []string
		for k := range tests {
			if (k+e)%2 == 0 {
				names = append(names, fmt.Sprintf("tests/test_x.py::test_%d", k))
			}
		}
		slices.Sort(names)
		return names
	}
	files := []string{"app/repo/query.py", "app/none.py"}
	start := time.Now()
	got, ok := TestmonReachers(db, "", files)
	took := time.Since(start)
	if want := map[string][]string{"app/repo/query.py": reached(envs)}; !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("every environment: %d files, ok=%t, want the %d tests whose last execution ran it", len(got), ok, len(want["app/repo/query.py"]))
	}
	if took > 2500*time.Millisecond {
		t.Errorf("the reachers of %d tests in %d environments, %d files each, took %s", envs*tests, envs, modules+3, took)
	}
	if got, ok := TestmonReachers(db, "env2", files); !ok || !reflect.DeepEqual(got, map[string][]string{"app/repo/query.py": reached(2)}) {
		t.Errorf("one environment: %d files, ok=%t", len(got), ok)
	}
}

// T145 E1: the test modules a pytest-testmon record holds tests of, which a
// wide run narrows by it; one it holds none of (new, or unknown to it) runs
// whole.
func TestTestmonHeld(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the record")
	}
	db := filepath.Join(t.TempDir(), "t.db")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit)")
c.execute("insert into test_execution values (1, 1, 'lib/tests/test_util.py::test_x', 1, 0, 0), (2, 1, 'lib/tests/test_util.py::K::test_y[1]', 1, 0, 0), (3, 1, 'lib/tests/test_other.py::test_z', 1, 0, 0), (4, 1, 'lib/tests/test_util_more.py', 1, 0, 0)")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, db).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	got, ok := TestmonHeld(db, "", []string{"lib/tests/test_util.py", "lib/tests/test_new.py", "lib/tests/test_other.py", "lib/tests/test_util_more.py"})
	if want := []string{"lib/tests/test_util.py", "lib/tests/test_other.py"}; !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("held: %v %v, want %v", got, ok, want)
	}
	if _, ok := TestmonHeld(filepath.Join(t.TempDir(), "none.db"), "", []string{"a.py"}); ok {
		t.Error("no record reads as one")
	}
}
