package execution

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func readFixtureSQL(t *testing.T, db, script string) {
	t.Helper()
	if out, err := exec.Command("python3", "-I", "-c", `import sqlite3, struct, sys
with sqlite3.connect(sys.argv[1]) as c:
    c.create_function('deps', -1, lambda *ids: struct.pack('=%dI' % len(ids), *ids))
    c.executescript(sys.argv[2])`, db, script).CombinedOutput(); err != nil {
		t.Fatalf("make record: %v: %s", err, out)
	}
}

const readFixture17 = `pragma user_version=17;
create table metadata(dataid text primary key, data text);
create table environment(id integer primary key, environment_name text, system_packages text, python_version text);
create table file(id integer primary key, environment_id integer, path text, fsha text);
create table fp(id integer primary key, file_id integer, checksums blob, stale integer);
create table test(environment_id integer, file_id integer, name text, duration real, failed integer, forced integer, deps blob);
insert into environment values(1,'one','','3.12'),(2,'two','','3.12');
insert into file values(1,1,'test_db.py','a'),(2,1,'query.py','b'),(3,1,'test_other.py','c'),
(4,2,'test_unheld.py','d'),(5,2,'query.py','e');
insert into fp values(711,2,x'01000000',0),(1,1,x'02000000',0),(2,3,x'03000000',0),
(3,4,x'04000000',0),(789,5,x'05000000',0);
insert into test values(1,1,'::TestDb::test_query[1]',3,0,0,deps(1,711)),
(1,3,'::test_fail',7,1,0,deps(2)),(1,3,'::test_pending',null,0,0,x''),
(1,3,'::test_pass',5,0,0,deps(2)),(2,4,'::test_other',9,0,0,deps(789,3));`

func TestNativeTestmonPlannerReads(t *testing.T) {
	const dbtest = "test_db.py::TestDb::test_query[1]"
	for _, version := range []string{"15", "17"} {
		t.Run(version, func(t *testing.T) {
			dir := t.TempDir()
			db := filepath.Join(dir, "history.db")
			if version == "17" {
				readFixtureSQL(t, db, readFixture17)
			} else {
				siblingRecord(t, db,
					siblingEnv{"one", "", "3.12", map[string][]string{
						dbtest:                        {"test_db.py", "query.py"},
						"test_other.py::test_fail":    {"test_other.py"},
						"test_other.py::test_pending": {},
						"test_other.py::test_pass":    {"test_other.py"},
					}},
					siblingEnv{"two", "", "3.12", map[string][]string{"test_unheld.py::test_other": {"query.py", "test_unheld.py"}}})
				readFixtureSQL(t, db, `pragma user_version=15; update test_execution set duration=3;
update test_execution set duration=7, failed=1 where test_name like '%::test_fail';
update test_execution set duration=5 where test_name like '%::test_pass';
update test_execution set duration=null where test_name like '%::test_pending';`)
			}
			if _, err := recordVersion(db); err != nil {
				t.Fatalf("fixture is not a supported history: %v", err)
			}
			before, err := os.ReadFile(db)
			if err != nil {
				t.Fatal(err)
			}
			files := []string{"query.py"}
			if got, ok := TestmonCountsIn(db, "one"); !ok || got != (Counts{Ran: 3, Pending: 1}) {
				t.Errorf("counts: %+v, ok=%t", got, ok)
			}
			want := Reach{Tests: 1, Total: 4, Seconds: 3, AllTime: 15, Failed: 1, Passing: 1, Selects: 3, SelectSeconds: 10, Pending: 1}
			if got, ok := TestmonReach(db, "one", files); !ok || got != want {
				t.Errorf("reach: %+v, ok=%t, want %+v", got, ok, want)
			}
			for env, test := range map[string]string{"one": dbtest, "two": "test_unheld.py::test_other"} {
				if got, ok := TestmonReachers(db, env, files); !ok || !reflect.DeepEqual(got, map[string][]string{"query.py": {test}}) {
					t.Errorf("database evidence in %s: %v, ok=%t, want %s", env, got, ok, test)
				}
			}
			for _, m := range []string{"test_db.py", "test_other.py", "test_unheld.py"} {
				write(t, filepath.Join(dir, m), "def test_case(): pass\n")
			}
			got, ok := TestmonUnheld(dir, dir, ".", db, "one", nil, nil)
			if !ok || !reflect.DeepEqual(got, Unheld{Modules: []string{"test_unheld.py"}, Tests: 1, Held: 2, All: 3, AllTests: 3}) {
				t.Errorf("unheld: %+v, ok=%t", got, ok)
			}
			if after, err := os.ReadFile(db); err != nil || !bytes.Equal(before, after) {
				t.Fatalf("planner changed the record: %v", err)
			}
		})
	}
}

func TestIncompleteNativeTestmonReads(t *testing.T) {
	for _, damage := range []string{"drop table fp", "delete from fp where id=711", "update test set deps=deps(1,789) where duration=3", "update test set deps=x'00' where duration=3"} {
		db := filepath.Join(t.TempDir(), "history.db")
		readFixtureSQL(t, db, readFixture17+damage)
		if got, ok := TestmonReach(db, "one", []string{"query.py"}); ok {
			t.Errorf("%s: incomplete reach reported as %+v", damage, got)
		}
		if got, ok := TestmonReachers(db, "one", []string{"query.py"}); ok {
			t.Errorf("%s: incomplete database evidence reported as %v", damage, got)
		}
	}
}
