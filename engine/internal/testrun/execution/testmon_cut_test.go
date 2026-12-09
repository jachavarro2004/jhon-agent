package execution

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// testmonFake writes at path a pytest-testmon record as pytest-testmon
// 2.4.1 leaves a run that finished ran tests and collected pending more: each
// test ran has a duration and a fingerprint of its module with its sha; each
// pending one, no duration and a fingerprint with none (`not_run_yet`).
func testmonFake(t *testing.T, path string, ran, pending int) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript('''pragma user_version=15;
create table metadata(dataid text primary key, data text);
create table environment (id integer primary key, environment_name text, system_packages text, python_version text, unique(environment_name, system_packages, python_version));
create table test_execution (id integer primary key, environment_id integer references environment on delete cascade, test_name text, duration float, failed bit, forced bit);
create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text, unique(filename, fsha, method_checksums));
create table test_execution_file_fp (test_execution_id integer references test_execution on delete cascade, fingerprint_id integer references file_fp, primary key(test_execution_id, fingerprint_id)) without rowid;''')
c.execute("insert into environment values (1, 'default', '', '3.12')")
c.execute("insert into file_fp values (1, 'lib/tests/test_a.py', x'01', 1.0, 'abc'), (2, 'lib/tests/test_a.py', x'02', null, null)")
ran, pending = int(sys.argv[2]), int(sys.argv[3])
for i in range(ran + pending):
    c.execute("insert into test_execution values (?, 1, ?, ?, 0, 0)", (i, "lib/tests/test_a.py::test_%d" % i, 0.5 if i < ran else None))
    c.execute("insert into test_execution_file_fp values (?, ?)", (i, 1 if i < ran else 2))
c.commit()`
	os.MkdirAll(filepath.Dir(path), 0o755)
	if out, err := exec.Command("python3", "-I", "-c", script, path, strconv.Itoa(ran), strconv.Itoa(pending)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func counts(t *testing.T, data string) Counts {
	t.Helper()
	c, ok := TestmonCounts(data)
	if !ok {
		t.Fatalf("%s is no sound record", data)
	}
	return c
}

func TestTestmonCountsReadsWhatARunFinished(t *testing.T) {
	dir := tempDir(t)
	data := filepath.Join(dir, "x.db")
	testmonFake(t, data, 3, 5)
	if c := counts(t, data); c != (Counts{3, 5}) || c.Total() != 8 || !c.Partial() {
		t.Errorf("%+v", c)
	}
	testmonFake(t, filepath.Join(dir, "whole.db"), 4, 0)
	if c := counts(t, filepath.Join(dir, "whole.db")); c.Partial() {
		t.Errorf("a whole record is no partial one: %+v", c)
	}
	write(t, filepath.Join(dir, "torn.db"), "SQLite format 3\x00 and then nothing")
	for _, bad := range []string{filepath.Join(dir, "missing.db"), filepath.Join(dir, "torn.db")} {
		if c, ok := TestmonCounts(bad); ok {
			t.Errorf("%s counted: %+v", filepath.Base(bad), c)
		}
	}
}

// T299 part 2: a first run its deadline or a stop cut keeps what
// pytest-testmon recorded of it as the record, when it finished a test and
// more of them than the record holds; the file and its lock go either way.
func TestACutFirstRunKeepsWhatItRan(t *testing.T) {
	for _, c := range []struct {
		name          string
		had           *Counts
		ran, pending  int
		refused       bool
		kept          bool
		record        Counts
		recordAfterOK bool
	}{
		{"no record yet", nil, 2, 6, false, true, Counts{2, 6}, true},
		{"nothing finished", nil, 0, 8, false, false, Counts{}, false},
		{"a record that holds more", &Counts{5, 3}, 2, 6, false, false, Counts{5, 3}, true},
		{"a record that holds fewer", &Counts{1, 7}, 2, 6, false, true, Counts{2, 6}, true},
		{"the environment's failures", nil, 2, 6, true, false, Counts{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := tempDir(t)
			data := filepath.Join(dir, "0123456789abcdef.db")
			if c.had != nil {
				testmonFake(t, data, c.had.Ran, c.had.Pending)
			}
			MarkFirstRunCut(data, "hit its 20 min deadline")
			StartBuild(data)
			testmonFake(t, BuildFile(data), c.ran, c.pending)
			w := NewWatch()
			if c.refused {
				w.Write([]byte("E   psycopg.OperationalError: connection refused\n"))
			}
			kept, ok, refused := CutBuild(data, w)
			if ok != c.kept || (c.refused != (refused != "")) {
				t.Fatalf("kept %v %+v, refused %q", ok, kept, refused)
			}
			if ok && kept != c.record {
				t.Errorf("kept %+v, want %+v", kept, c.record)
			}
			got, sound := TestmonCounts(data)
			if sound != c.recordAfterOK || got != c.record {
				t.Errorf("the record holds %+v (%v), want %+v", got, sound, c.record)
			}
			if _, cut := FirstRunCut(data); cut == ok {
				t.Errorf("the cut marker: %v with the record kept %v", cut, ok)
			}
			if left := beside(t, data, cutFile(data)); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

// A run that goes on from a cut run's record (prime, or a run with
// --timeout) keeps what it ran when it is cut too; a cut run on a whole
// record leaves that record as it was, as before (T255).
func TestARunThatGoesOnFromACutKeepsWhatItRanWhenCutAgain(t *testing.T) {
	for _, c := range []struct {
		name          string
		shared        Counts
		copyRan, left int
		kept          bool
		record        Counts
	}{
		{"on from a cut", Counts{2, 6}, 5, 3, true, Counts{5, 3}},
		{"nothing more finished", Counts{2, 6}, 2, 6, false, Counts{2, 6}},
		{"a whole record", Counts{8, 0}, 8, 0, false, Counts{8, 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := tempDir(t)
			data := filepath.Join(dir, "0123456789abcdef.db")
			testmonFake(t, data, c.shared.Ran, c.shared.Pending)
			p, err := CheckOut(data)
			if err != nil {
				t.Fatal(err)
			}
			os.Remove(p.File())
			testmonFake(t, p.File(), c.copyRan, c.left)
			kept, ok, refused := p.Cut(NewWatch())
			if ok != c.kept || refused != "" || ok && kept != c.record {
				t.Errorf("kept %v %+v, refused %q", ok, kept, refused)
			}
			if got := counts(t, data); got != c.record {
				t.Errorf("the record holds %+v, want %+v", got, c.record)
			}
			if left := beside(t, data); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

// A jhon killed while it ran (kill -9, a job's stop in the sandbox) leaves a
// first run's file and its lock: the next run keeps it as the record when
// nobody holds its lock and it is worth more, and drops it otherwise; a
// file whose lock a live run holds (two runs at once) is that run's, and
// left as it is; a file with no lock (a jhon's from before locks) is never
// kept.
func TestAKilledRunsFileIsKeptByTheNextRunWhenWorthIt(t *testing.T) {
	dir := tempDir(t)
	data := filepath.Join(dir, "0123456789abcdef.db")
	killed := data + ".2-11.building"
	testmonFake(t, killed, 3, 5)
	unheld(t, killed)
	c, ok := Adopt(data)
	if !ok || c != (Counts{3, 5}) {
		t.Fatalf("adopted %v %+v", ok, c)
	}
	if got := counts(t, data); got != (Counts{3, 5}) {
		t.Errorf("the record holds %+v", got)
	}
	if exists(killed) || exists(killed+".lock") {
		t.Error("the killed run's file is still beside the record")
	}
	if _, again := Adopt(data); again {
		t.Error("adopted twice")
	}

	// A killed run's copy that went on from it, and one that holds less.
	more, less := data+".2-12.run", data+".2-13.building"
	testmonFake(t, more, 6, 2)
	testmonFake(t, less, 1, 7)
	unheld(t, more)
	unheld(t, less)
	if c, ok := Adopt(data); !ok || c != (Counts{6, 2}) {
		t.Errorf("adopted %v %+v", ok, c)
	}
	if exists(less) || exists(more) {
		t.Error("the files not kept are swept")
	}

	// Two runs at once: a live run's file is never adopted or swept.
	live := data + ".2-21.building"
	testmonFake(t, live, 8, 0)
	heldBy(t, live)
	// No lock: a jhon's from before locks, or a file nobody can vouch for.
	lockless := data + ".2-22.building"
	testmonFake(t, lockless, 8, 0)
	// Not a pytest-testmon record at all.
	torn := data + ".2-23.building"
	write(t, torn, "SQLite format 3\x00 torn")
	unheld(t, torn)
	if c, ok := Adopt(data); ok {
		t.Errorf("adopted %+v", c)
	}
	if got := counts(t, data); got != (Counts{6, 2}) {
		t.Errorf("the record holds %+v", got)
	}
	if !exists(live) || !exists(live+".lock") || !exists(lockless) {
		t.Error("a live run's file, or one with no lock, was swept")
	}
	if exists(torn) {
		t.Error("a file that is no record is not swept")
	}
}

// testmonRows are the test names of the record at data, each with "ran" or
// "not run".
func testmonRows(t *testing.T, data string) map[string]string {
	t.Helper()
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
for n, d in c.execute("select test_name, duration from test_execution"):
    print(n, "ran" if d is not None else "notrun")`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	rows := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if n, st, ok := strings.Cut(l, " "); ok {
			rows[n] = st
		}
	}
	return rows
}

// dropRows removes from the record at data the tests named.
func dropRows(t *testing.T, data string, names ...string) {
	t.Helper()
	if out, err := exec.Command("python3", append([]string{"-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
for n in sys.argv[2:]:
    c.execute("delete from test_execution_file_fp where test_execution_id in (select id from test_execution where test_name = ?)", (n,))
    c.execute("delete from test_execution where test_name = ?", (n,))
c.commit()`, data}, names...)...).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// T299 B2 (L131): a run that ends on a partial record, under pytest-testmon,
// may lose the tests the record holds as not run (pytest-testmon forgets the
// tests of a module it did not collect that holds no test that ran): its copy
// replaces the record with those put back as not run, while their test still
// exists in the repository; a row goes from not run to run, never away.
func TestARunOverAPartialRecordKeepsWhatItHoldsAsNotRun(t *testing.T) {
	dir := tempDir(t)
	root := filepath.Join(dir, "repo")
	// test_0 to test_3 are test_a's, the module the run collected; test_4 to
	// test_6 are test_b's, which it did not collect (T336: pytest-testmon
	// forgets a not-run test of a module it did not collect); test_7 no
	// longer exists in the repository: it may go.
	write(t, filepath.Join(root, "lib/tests/test_a.py"), "def test_0(): pass\ndef test_1(): pass\ndef test_2(): pass\ndef test_3(): pass\n")
	write(t, filepath.Join(root, "lib/tests/test_b.py"), "def test_4(): pass\ndef test_5(): pass\ndef test_6(): pass\n")
	data := filepath.Join(dir, "0123456789abcdef.db")
	testmonFake(t, data, 2, 6)
	if out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("update test_execution set test_name = replace(test_name, 'test_a.py', 'test_b.py') where id >= 4")
c.commit()`, data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	p, err := CheckOutIn(data, root)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(p.File())
	// The run finished test_2 and test_3 and forgot test_4 to test_7.
	testmonFake(t, p.File(), 4, 4)
	dropRows(t, p.File(), "lib/tests/test_a.py::test_4", "lib/tests/test_a.py::test_5", "lib/tests/test_a.py::test_6", "lib/tests/test_a.py::test_7")
	if published, refused := p.Finish(ptr(0), NewWatch()); !published || refused != "" {
		t.Fatalf("published %v, refused %q", published, refused)
	}
	want := map[string]string{}
	for i := 0; i < 7; i++ {
		st := "ran"
		if i >= 4 {
			st = "notrun"
		}
		module := "test_a"
		if i >= 4 {
			module = "test_b"
		}
		want[fmt.Sprintf("lib/tests/%s.py::test_%d", module, i)] = st
	}
	if got := testmonRows(t, data); !reflect.DeepEqual(got, want) {
		t.Errorf("the record holds %v, want %v", got, want)
	}
	if c := counts(t, data); c != (Counts{4, 3}) || !c.Partial() {
		t.Errorf("%+v", c)
	}
	// Over a whole record a run's copy is the record, as before: of a module
	// it collected, the run's own rows are the truth (T336).
	testmonFake(t, filepath.Join(dir, "whole", "x.db"), 8, 0)
	q, err := CheckOutIn(filepath.Join(dir, "whole", "x.db"), root)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(q.File())
	testmonFake(t, q.File(), 3, 0)
	if published, _ := q.Finish(ptr(0), NewWatch()); !published {
		t.Fatal("not published")
	}
	if c := counts(t, filepath.Join(dir, "whole", "x.db")); c != (Counts{3, 0}) {
		t.Errorf("%+v", c)
	}
}
