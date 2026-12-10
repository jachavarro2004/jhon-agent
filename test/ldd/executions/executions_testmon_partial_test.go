// T291 (L70): a pytest-testmon record that holds no test of most of a
// project's test modules. pytest-testmon runs every test it holds no record
// of whatever changed, so such a record (one a change of the test
// environment emptied, which a run narrowed to a few modules then rebuilt)
// runs most of the suite on every run, past a deadline that cuts it before
// the record is written. The run says so before the project starts, runs
// it as a wide one, and names the commands that let it end once; with no
// test module touched it runs under pytest-testmon under the first-run
// deadline (T336 E5), never an empty run that passes.
package executions

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// partialRecord writes at db a record whose only test is lib's
// tests/test_util.py::test_x, which ran lib/other.py alone; heldToo adds a
// test of each of lib's three other modules.
func partialRecord(t *testing.T, db string, heldToo bool) {
	t.Helper()
	lddtest.WriteRecord(t, db, 0)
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
	p := lddtest.NewPytestProject(t)
	three := "def test_a():\n    pass\n\n\ndef test_b():\n    pass\n\n\ndef test_c():\n    pass\n"
	support.Write(t, p.Root, map[string]string{"lib/tests/test_m1.py": three, "lib/tests/test_m2.py": three, "lib/tests/test_m3.py": three})
	support.Git(t, p.Root, "add", "-A")
	support.Git(t, p.Root, "commit", "-q", "-m", "three more test modules")
	support.Git(t, p.Root, "tag", "-f", "base")
	support.Write(t, p.Root, map[string]string{"lib/util.py": "X = 4\n"})
	support.Git(t, p.Root, "commit", "-qam", "a change no recorded test reaches")
	partialRecord(t, p.Data, false)

	// No test module of it changed: never an empty run that passes (T336
	// E5, L338), pytest-testmon runs what the record holds none of, once,
	// under the first-run deadline, and completes the record.
	command, tests, notes := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, p.Narrowed(), "pytest-testmon over lib")
	lddtest.Equal(t, tests, "testmon")
	lddtest.Match(t, notes, `(?m)^lib: `+regexp.QuoteMeta(partialWhy)+`; no test module of it changed, so pytest-testmon runs what its record holds stale and every test of the modules it holds none of, under the first-run deadline of 180 min, once, to complete the record, and the rest is left to the PR's CI, whose green checks test the delivery$`)
	lddtest.NoMatch(t, notes, `new to it, or never run to the end`)
	human := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--dry-run")
	lddtest.Equal(t, human.Code, 0, human.Out())
	lddtest.Match(t, human.Stdout, `(?m)^note  lib: `+regexp.QuoteMeta(partialWhy)+`;`)
	lddtest.Match(t, human.Stdout, `(?m)^would run  lib: .*; deadline 180 min\)$`)

	// The run says it before it starts, and runs pytest-testmon once.
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), `(?m)^lib: `+regexp.QuoteMeta(partialWhy)+`;`)
	lddtest.Equal(t, p.Calls(t), []string{p.Data + ".run|run --with pytest-testmon==2.4.1 --extra dev pytest --testmon --rootdir=" + p.Root + envArgs}, "pytest-testmon ran once")
	partialRecord(t, p.Data, false)

	// A run that names its deadline runs it under pytest-testmon, said.
	command, tests, notes = p.Plan(t, "--affected", "base", "--timeout", "90")
	lddtest.Equal(t, command, p.Narrowed(), "with --timeout")
	lddtest.Equal(t, tests, "testmon")
	lddtest.Match(t, notes, `(?m)^lib: pytest-testmon also runs every test of the 3 test modules pytest collects that its record holds none of \(9 test functions; new to it, or never run to the end under it\) whatever changed, which no recorded duration estimates; a run that ends and whose record is kept records them: tests/test_m1\.py, tests/test_m2\.py, tests/test_m3\.py$`)

	// PRESERVE: a record that holds every module narrows as before.
	partialRecord(t, p.Data, true)
	command, tests, notes = p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, p.Narrowed(), "a record of every module")
	lddtest.Equal(t, tests, "testmon")
	lddtest.NoMatch(t, notes, `holds none of|holds tests of`)
}

// T291 verify B3 (L75): only the test modules pytest collects by the
// project's own configuration count as ones the record holds none of:
// lib's e2e/ is outside its testpaths, so a record of every collected test
// is complete, and the run is narrowed by pytest-testmon.
func TestExecutionsCountsOnlyCollectedModulesAsUnheld(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	tests := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString("def test_" + strconv.Itoa(i) + "():\n    pass\n\n\n")
		}
		return b.String()
	}
	support.Write(t, p.Root, map[string]string{
		"lib/pytest.ini":          "[pytest]\ntestpaths = tests\n",
		"lib/tests/test_other.py": tests(10),
		"lib/e2e/test_flow.py":    tests(8),
		"lib/e2e/test_more.py":    tests(8),
	})
	support.Git(t, p.Root, "add", "-A")
	support.Git(t, p.Root, "commit", "-q", "-m", "collected and uncollected test modules")
	support.Git(t, p.Root, "tag", "-f", "base")
	support.Write(t, p.Root, map[string]string{"lib/util.py": "X = 4\n"})
	support.Git(t, p.Root, "commit", "-qam", "a change to util")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into file_fp values (1, 'lib/util.py', x'00', 0, 'a'), (2, 'lib/other.py', x'00', 0, 'b')")
c.execute("insert into test_execution values (0, 1, 'lib/tests/test_util.py::test_x', 1, 0, 0)")
c.execute("insert into test_execution_file_fp values (0, 1)")
for i in range(10):
    c.execute("insert into test_execution values (?, 1, ?, 1, 0, 0)", (i + 1, "lib/tests/test_other.py::test_%d" % i))
    c.execute("insert into test_execution_file_fp values (?, 2)", (i + 1,))
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text); create table if not exists environment(id integer primary key, environment_name text, system_packages text, python_version text);")
c.commit()`
	if err := os.MkdirAll(filepath.Dir(p.Data), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("python3", "-I", "-c", script, p.Data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	command, tests_, notes := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, command, p.Narrowed(), "a record of every collected module narrows")
	lddtest.Equal(t, tests_, "testmon")
	lddtest.NoMatch(t, notes, `holds none of|holds tests of`)
}
