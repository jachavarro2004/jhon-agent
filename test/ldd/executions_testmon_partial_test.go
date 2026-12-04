// T291 (L70): a pytest-testmon record that holds no test of most of a
// project's test modules. pytest-testmon runs every test it holds no record
// of whatever changed, so such a record (one a change of the test
// environment emptied, which a run narrowed to a few modules then rebuilt)
// runs most of the suite on every run, past a deadline that cuts it before
// the record is written. The run says so before the project starts, runs
// it as a wide one, and names the commands that let it end once; with no
// test module touched it runs under pytest-testmon under the first-run
// deadline (T336 E5), never an empty run that passes.
package ldd

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// partialRecord writes at db a record whose only test is lib's
// tests/test_util.py::test_x, which ran lib/other.py alone; heldToo adds a
// test of each of lib's three other modules.
func partialRecord(t *testing.T, db string, heldToo bool) {
	t.Helper()
	writeRecord(t, db, 0)
	more := ""
	if heldToo {
		more = "lib/tests/test_m1.py lib/tests/test_m2.py lib/tests/test_m3.py"
	}
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("delete from test_execution")
c.execute("delete from test_execution_file_fp")
for i, m in enumerate(["lib/tests/test_util.py"] + sys.argv[2].split()):
    c.execute("insert into test_execution values (?, 1, ?, 1, 0, 0)", (i, m + "::test_x"))
    c.execute("insert into test_execution_file_fp values (?, 1)", (i,))
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, db, more).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

const partialWhy = "its pytest-testmon record holds tests of 1 of the 4 test modules pytest collects in it, and pytest-testmon would run every test of 3 more (9 test functions of its 10) whatever changed, which no recorded duration estimates: a run its deadline cuts writes no record, so every run would run them all again (the same run with `--timeout <minutes>` gives it the time to end once and complete the record; or `jhon executions forget lib` drops it, and `jhon executions prime --timeout <minutes>` builds it whole)"

func TestExecutionsRunsWideARecordThatHoldsFewOfTheModules(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	three := "def test_a():\n    pass\n\n\ndef test_b():\n    pass\n\n\ndef test_c():\n    pass\n"
	support.Write(t, p.root, map[string]string{"lib/tests/test_m1.py": three, "lib/tests/test_m2.py": three, "lib/tests/test_m3.py": three})
	support.Git(t, p.root, "add", "-A")
	support.Git(t, p.root, "commit", "-q", "-m", "three more test modules")
	support.Git(t, p.root, "tag", "-f", "base")
	support.Write(t, p.root, map[string]string{"lib/util.py": "X = 4\n"})
	support.Git(t, p.root, "commit", "-qam", "a change no recorded test reaches")
	partialRecord(t, p.data, false)

	// No test module of it changed: never an empty run that passes (T336
	// E5, L338), pytest-testmon runs what the record holds none of, once,
	// under the first-run deadline, and completes the record.
	command, tests, notes := p.plan(t, "--affected", "base")
	equal(t, command, p.narrowed(), "pytest-testmon over lib")
	equal(t, tests, "testmon")
	match(t, notes, `(?m)^lib: `+regexp.QuoteMeta(partialWhy)+`; no test module of it changed, so pytest-testmon runs what its record holds stale and every test of the modules it holds none of, under the first-run deadline of 180 min, once, to complete the record, and the rest is left to the PR's CI, whose green checks test the delivery$`)
	noMatch(t, notes, `new to it, or never run to the end`)
	human := p.jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--dry-run")
	equal(t, human.Code, 0, human.Out())
	match(t, human.Stdout, `(?m)^note  lib: `+regexp.QuoteMeta(partialWhy)+`;`)
	match(t, human.Stdout, `(?m)^would run  lib: .*; deadline 180 min\)$`)

	// The run says it before it starts, and runs pytest-testmon once.
	r := p.jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--json")
	equal(t, r.Code, 0, r.Out())
	match(t, strings.Join(notesOf(t, r.Stdout), "\n"), `(?m)^lib: `+regexp.QuoteMeta(partialWhy)+`;`)
	equal(t, p.calls(t), []string{p.data + ".run|run --with pytest-testmon --extra dev pytest --testmon --rootdir=" + p.root + envArgs}, "pytest-testmon ran once")
	partialRecord(t, p.data, false)

	// A run that names its deadline runs it under pytest-testmon, said.
	command, tests, notes = p.plan(t, "--affected", "base", "--timeout", "90")
	equal(t, command, p.narrowed(), "with --timeout")
	equal(t, tests, "testmon")
	match(t, notes, `(?m)^lib: pytest-testmon also runs every test of the 3 test modules pytest collects that its record holds none of \(9 test functions; new to it, or never run to the end under it\) whatever changed, which no recorded duration estimates; a run that ends and whose record is kept records them: tests/test_m1\.py, tests/test_m2\.py, tests/test_m3\.py$`)

	// PRESERVE: a record that holds every module narrows as before.
	partialRecord(t, p.data, true)
	command, tests, notes = p.plan(t, "--affected", "base")
	equal(t, command, p.narrowed(), "a record of every module")
	equal(t, tests, "testmon")
	noMatch(t, notes, `holds none of|holds tests of`)
}

// T291 verify B3 (L75): only the test modules pytest collects by the
// project's own configuration count as ones the record holds none of:
// lib's e2e/ is outside its testpaths, so a record of every collected test
// is complete, and the run is narrowed by pytest-testmon.
func TestExecutionsCountsOnlyCollectedModulesAsUnheld(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	tests := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString("def test_" + strconv.Itoa(i) + "():\n    pass\n\n\n")
		}
		return b.String()
	}
	support.Write(t, p.root, map[string]string{
		"lib/pytest.ini":          "[pytest]\ntestpaths = tests\n",
		"lib/tests/test_other.py": tests(10),
		"lib/e2e/test_flow.py":    tests(8),
		"lib/e2e/test_more.py":    tests(8),
	})
	support.Git(t, p.root, "add", "-A")
	support.Git(t, p.root, "commit", "-q", "-m", "collected and uncollected test modules")
	support.Git(t, p.root, "tag", "-f", "base")
	support.Write(t, p.root, map[string]string{"lib/util.py": "X = 4\n"})
	support.Git(t, p.root, "commit", "-qam", "a change to util")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into file_fp values (1, 'lib/util.py', x'00', 0, 'a'), (2, 'lib/other.py', x'00', 0, 'b')")
c.execute("insert into test_execution values (0, 1, 'lib/tests/test_util.py::test_x', 1, 0, 0)")
c.execute("insert into test_execution_file_fp values (0, 1)")
for i in range(10):
    c.execute("insert into test_execution values (?, 1, ?, 1, 0, 0)", (i + 1, "lib/tests/test_other.py::test_%d" % i))
    c.execute("insert into test_execution_file_fp values (?, 2)", (i + 1,))
c.commit()`
	if err := os.MkdirAll(filepath.Dir(p.data), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("python3", "-I", "-c", script, p.data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	command, tests_, notes := p.plan(t, "--affected", "base")
	equal(t, command, p.narrowed(), "a record of every collected module narrows")
	equal(t, tests_, "testmon")
	noMatch(t, notes, `holds none of|holds tests of`)
}
