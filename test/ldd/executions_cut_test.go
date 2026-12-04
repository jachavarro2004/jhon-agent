// T299 part 2: a priming run that is cut keeps what it recorded. A first run
// (no record yet) cut by its deadline, by a signal to jhon, or by a SIGKILL
// of jhon, keeps the tests pytest-testmon finished as the record's start,
// says so with what is left, and the next `jhon executions prime` goes on
// from there; the next affected run runs the rest under pytest-testmon or,
// when most never ran and no --timeout is given, runs only the touched
// modules and names prime.
//
// No pytest runs here: the fake uv (fakeUvScript) writes the record it is
// given, as pytest-testmon leaves a run (fakeRecord). A real pytest-testmon
// drives the same paths in executions_testmon_real_test.go.
package ldd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// fakeRecord writes at path a pytest-testmon record as pytest-testmon 2.4.1
// leaves a run that finished ran of lib's tests and collected pending more
// (measured, T299): a test that ran has a duration and a fingerprint with
// its file's sha (here of lib/other.py, which the change does not touch);
// one not run yet has neither, its fingerprint its own module's.
func fakeRecord(t *testing.T, path string, ran, pending int) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table environment (id integer primary key, environment_name text, system_packages text, python_version text); create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into environment values (1, 'default', '', '3.12')")
ran, pending = int(sys.argv[2]), int(sys.argv[3])
c.execute("insert into file_fp values (2, 'lib/tests/test_util.py', x'02', null, null)")
if ran:
    c.execute("insert into file_fp values (1, 'lib/other.py', x'01', 1.0, 'abc')")
for i in range(ran + pending):
    c.execute("insert into test_execution values (?, 1, ?, ?, 0, 0)", (i, "lib/tests/test_util.py::test_%d" % i, 10 if i < ran else None))
    c.execute("insert into test_execution_file_fp values (?, ?)", (i, 1 if i < ran else 2))
c.commit()`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("python3", "-I", "-c", script, path, strconv.Itoa(ran), strconv.Itoa(pending)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// recordCounts is "<ran> <pending>" of the record at data, "" when there is none.
func recordCounts(t *testing.T, data string) string {
	t.Helper()
	if !exists(data) {
		return ""
	}
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(*c.execute("select count(duration), count(*) - count(duration) from test_execution").fetchone())`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	return strings.TrimSpace(string(out))
}

// partialRecord is a record of lib's 8 tests of which ran finished.
func (p *pytestProject) partialRecord(t *testing.T, ran int) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(p.made), "ran"+strconv.Itoa(ran)+".db")
	if !exists(path) {
		fakeRecord(t, path, ran, 8-ran)
	}
	return path
}

// beside is what is beside lib's record but the record and what sqlite keeps
// beside it.
func besideRecord(t *testing.T, p *pytestProject) []string {
	t.Helper()
	var out []string
	for _, n := range leftBeside(t, p) {
		if !strings.HasSuffix(n, ".db-wal") && !strings.HasSuffix(n, ".db-shm") {
			out = append(out, n)
		}
	}
	return out
}

// cutMinutes is the deadline of a run cut here by its deadline: the fake uv
// writes its record at once and then sleeps, and the cut must come after the
// record is written, which a deadline (the wall's clock) cannot be told to
// wait for; 6 s is the margin a loaded machine has to start a shell and copy
// a 20 KB file. A stop or a kill is sent once the fake says its record is
// written (FAKE_UV_READY), and waits for nothing.
const cutMinutes = "0.1"

const keptLine = "kept the record of %s of 8 tests; `jhon executions prime --timeout <minutes>` goes on from there"

func kept(ran int) string { return strings.ReplaceAll(keptLine, "%s", strconv.Itoa(ran)) }

// A first run its deadline cut keeps what it ran; the next affected run
// runs only the touched modules while most tests never ran (no --timeout),
// or the rest under pytest-testmon (--timeout); prime goes on from the cut,
// keeps what it ran when cut again, and completes the record.
func TestExecutionsACutFirstRunKeepsWhatItRan(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	r := p.jhon(t, []string{"FAKE_UV_RECORD=" + p.partialRecord(t, 2), "FAKE_UV_SLEEP=30"}, "executions", "run", "c1", "--affected", "base", "--json", "--timeout", cutMinutes)
	equal(t, r.Code, 1, r.Out())
	said := "lib: the first run under pytest-testmon hit its " + cutMinutes + " min deadline; " + kept(2)
	match(t, r.Stderr, "(?m)^\\.\\.\\. "+regexp.QuoteMeta(said)+"$")
	noMatch(t, r.Stderr, `no record was kept`)
	match(t, strings.Join(notesOf(t, r.Stdout), "\n"), "(?m)^"+regexp.QuoteMeta(said)+"$")
	var status any
	for _, e := range testRuns(readRecord(t, p.root)) {
		if e["project"] == "lib" {
			status = e["status"]
		}
	}
	equal(t, status, "timeout", "the deadline and the exit code mean what they meant")
	equal(t, recordCounts(t, p.data), "2 6", "the tests it finished, and the rest as not run yet")
	equal(t, besideRecord(t, p), []string(nil), "nothing half-written is left beside it")

	// The next affected run, with or without a deadline of its own, runs
	// under pytest-testmon every test the record holds as not run, those it
	// marks failed and those the change reaches, and says so: running more
	// is the safe side (T291; L131 B1). It is never a wide one.
	for _, args := range [][]string{nil, {"--timeout", "30"}} {
		command, tests, notes := p.plan(t, append([]string{"--affected", "base"}, args...)...)
		equal(t, command, p.narrowed(), args)
		equal(t, tests, "testmon", args)
		match(t, notes, "(?m)^lib: its pytest-testmon record is partial \\(a cut run kept the record of 2 of 8 tests\\): pytest-testmon also runs the 6 it never ran, whatever changed; a run that ends, or is cut again, keeps what it ran$", args)
		match(t, notes, `(?m)^lib: pytest-testmon would run about 6 of its 8 tests, `, "the estimate counts the tests never run")
		noMatch(t, notes, `has no record|left to the PR's CI`, args)
	}

	// prime goes on from the cut: pytest-testmon on a private copy, not
	// every test again; cut again, it keeps what it ran.
	calls := len(p.calls(t))
	r = p.jhon(t, []string{"FAKE_UV_RECORD=" + p.partialRecord(t, 5), "FAKE_UV_SLEEP=30"}, "executions", "prime", "--timeout", cutMinutes)
	equal(t, r.Code, 1, r.Out())
	equal(t, p.calls(t)[calls:], []string{p.data + ".run|run --with pytest-testmon --extra dev pytest --testmon --rootdir=" + p.root + envArgs})
	equal(t, private(r.Stdout), "jhon executions prime: each first run's deadline is "+cutMinutes+" min (--timeout sets another)\n"+
		"... lib: its pytest-testmon record is partial: a cut run kept the record of 2 of 8 tests; this run goes on from there: pytest-testmon runs the 6 it never ran, and any test a change since reaches\n"+
		"==> lib: "+p.narrowed()+"\n"+
		"<== lib: timeout after "+cutMinutes+" min; its process group was killed; "+kept(5)+"\n"+
		"jhon executions prime: 0 of 1 record(s) built; run it again with a longer `--timeout <minutes>`\n")
	equal(t, recordCounts(t, p.data), "5 3")
	equal(t, besideRecord(t, p), []string(nil))

	// A prime that ends completes it; then there is nothing to build.
	whole := filepath.Join(filepath.Dir(p.made), "whole.db")
	fakeRecord(t, whole, 8, 0)
	r = p.jhon(t, []string{"FAKE_UV_RECORD=" + whole}, "executions", "prime", "--timeout", "5")
	equal(t, r.Code, 0, r.Out())
	match(t, r.Stdout, `(?m)^<== lib: exit 0; its pytest-testmon record is kept\njhon executions prime: 1 of 1 record\(s\) built\n$`)
	equal(t, recordCounts(t, p.data), "8 0")
	r = p.jhon(t, nil, "executions", "prime")
	equal(t, r.Stdout, "jhon executions prime: every pytest project has its pytest-testmon record; nothing to build\n")
	command, _, notes := p.plan(t, "--affected", "base")
	equal(t, command, p.narrowed(), "a whole record narrows as before")
	noMatch(t, notes, `partial`)
}

// A record a cut run kept whose untested part is small: the next affected
// run is narrowed by pytest-testmon as before, and runs the rest with it.
func TestExecutionsAMostlyRunCutRecordNarrowsAndRunsTheRest(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	r := p.jhon(t, []string{"FAKE_UV_RECORD=" + p.partialRecord(t, 6), "FAKE_UV_SLEEP=30"}, "executions", "run", "c1", "--affected", "base", "--json", "--timeout", cutMinutes)
	equal(t, r.Code, 1, r.Out())
	command, tests, notes := p.plan(t, "--affected", "base")
	equal(t, command, p.narrowed())
	equal(t, tests, "testmon")
	match(t, notes, "(?m)^lib: its pytest-testmon record is partial \\(a cut run kept the record of 6 of 8 tests\\): pytest-testmon also runs the 2 it never ran")
}

// A stop (SIGINT or SIGTERM to jhon) of a first run keeps what it ran too:
// sent once the fake uv wrote its record, while it waits for a file nobody
// makes.
func TestExecutionsAStoppedFirstRunKeepsWhatItRan(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		p := newPytestProject(t)
		scratch := temp(t)
		ready, never := filepath.Join(scratch, "ready"), filepath.Join(scratch, "never")
		endAtCleanup(t, ready)
		run := startJhon(t, p.root, support.Env(append(append([]string{}, p.env...), "FAKE_UV_RECORD="+p.partialRecord(t, 2), "FAKE_UV_READY="+ready, "FAKE_UV_WAIT="+never)...), "executions", "run", "c1", "--affected", "base", "--json")
		waitFile(t, ready)
		run.cmd.Process.Signal(sig)
		equal(t, run.wait(t), 128+int(sig), run.Stderr())
		name := map[syscall.Signal]string{syscall.SIGINT: "SIGINT", syscall.SIGTERM: "SIGTERM"}[sig]
		match(t, run.Stderr(), "(?m)^\\.\\.\\. lib: interrupted by "+name+"; "+regexp.QuoteMeta(kept(2))+"$")
		match(t, run.Stderr(), "(?m)^jhon executions: interrupted by "+name+"; the partial record \\S+ holds [0-9]+ execution\\(s\\)$")
		equal(t, recordCounts(t, p.data), "2 6", name)
		equal(t, besideRecord(t, p), []string(nil), name)
	}
}

// lockFree waits until nobody holds file's lock: what a killed jhon's
// command started has ended.
func lockFree(t *testing.T, file string) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		f, err := os.OpenFile(file+".lock", os.O_RDWR, 0)
		if err != nil {
			return
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		f.Close()
		if err == nil {
			return
		}
	}
	t.Fatal("the killed run's lock is still held")
}

// forkingShell is a folder holding a stand-in `sh` that, as dash does,
// runs its command in a child of its own and waits for it, never exec'ing
// it (bash execs a -c string's last simple command; dash, Ubuntu's sh, does
// not: L144). Put first on jhon's PATH, it is the shell jhon's command runs
// under (exec.Command("sh") looks it up there).
func forkingShell(t *testing.T) string {
	t.Helper()
	dir := temp(t)
	support.Write(t, dir, map[string]string{"sh": "#!/bin/bash\n# A shell that forks its command and waits, as dash does.\n/bin/bash \"$@\"\nexit $?\n"})
	if err := os.Chmod(filepath.Join(dir, "sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// shellShapes are the two shapes of the shell jhon's command runs under:
// one that execs the command (bash) and one that forks it and waits (dash),
// each as what it does to an environment: the second puts forkingShell
// first on its PATH.
func shellShapes(t *testing.T) map[string]func([]string) []string {
	dir := forkingShell(t)
	return map[string]func([]string) []string{
		"a shell that execs":           func(env []string) []string { return env },
		"a shell that forks and waits": func(env []string) []string { return withFirstOnPath(env, dir) },
	}
}

// withFirstOnPath is env with dir first on its PATH (the last PATH it sets,
// else this process's).
func withFirstOnPath(env []string, dir string) []string {
	path := os.Getenv("PATH")
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	return append(append([]string{}, env...), "PATH="+dir+string(os.PathListSeparator)+path)
}

// A jhon killed with SIGKILL (a job's stop) leaves its first run's file and
// lock; its command's whole process group gets SIGTERM, whatever the shell
// (jhon's watchdog: L144), and ends, and the next run keeps what it ran as
// the record, and says so. The kill is sent once the fake uv wrote its
// record, while it waits for a file nobody makes until the test ends:
// nothing here races the wall's clock.
func TestExecutionsAKilledFirstRunIsKeptByTheNextRun(t *testing.T) {
	t.Parallel()
	for shape, shell := range shellShapes(t) {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()
			killedFirstRun(t, shell)
		})
	}
}

func killedFirstRun(t *testing.T, shell func([]string) []string) {
	p := newPytestProject(t)
	scratch := temp(t)
	ready, never := filepath.Join(scratch, "ready"), filepath.Join(scratch, "never")
	// Whatever happens, the fake uv is ended when the test ends.
	endAtCleanup(t, ready)
	run := startJhon(t, p.root, support.Env(shell(append(append([]string{}, p.env...), "FAKE_UV_RECORD="+p.partialRecord(t, 2), "FAKE_UV_READY="+ready, "FAKE_UV_WAIT="+never))...), "executions", "run", "c1", "--affected", "base", "--json")
	waitFile(t, ready)
	files, _ := filepath.Glob(p.data + ".*.building")
	equal(t, len(files), 1, "the first run's file")
	file := files[0]
	run.cmd.Process.Kill()
	run.wait(t)
	equal(t, exists(file) && exists(file+".lock"), true, "the killed run's file and lock are left")
	lockFree(t, file)
	r := p.jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--json", "--dry-run")
	noMatch(t, r.Stdout, `killed`, "a dry run adopts nothing")
	equal(t, exists(file), true)
	r = p.jhon(t, []string{"FAKE_UV_RECORD=" + p.partialRecord(t, 2)}, "executions", "run", "c1", "--affected", "base", "--json")
	match(t, strings.Join(notesOf(t, r.Stdout), "\n"), `(?m)^lib: its pytest-testmon record is now what a run that was killed left beside it \(2 of 8 tests ran\)$`)
	equal(t, recordCounts(t, p.data), "2 6")
	equal(t, besideRecord(t, p), []string(nil), "the killed run's file and lock are gone")
}

// A command with no plugin of Jhon's (here not pytest at all) that starts a
// child of its own: when jhon is killed with SIGKILL, that child ends too,
// whatever the shell, within the grace (jhon's watchdog ends the command's
// whole process group: L144). The child waits for a file nobody makes until
// the test ends, and says its pid first.
func TestExecutionsAKilledRunEndsTheCommandsChildren(t *testing.T) {
	t.Parallel()
	for shape, shell := range shellShapes(t) {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()
			root := nodeWorkspace(t, map[string]string{
				"openspec/config.yaml": "test_command_override:\n  lib: true\n  app: sh run.sh\n  tool: true\n  other: true\n",
				"app/run.sh":           "sh -c 'echo $$ > \"$T299_CHILD\"; while [ ! -e \"$T299_NEVER\" ]; do sleep 0.05; done' &\nwait\n",
			})
			scratch := temp(t)
			child, never := filepath.Join(scratch, "child"), filepath.Join(scratch, "never")
			// Whatever happens, the command's child is ended when the test ends.
			endAtCleanup(t, child)
			run := startJhon(t, root, support.Env(shell([]string{"T299_CHILD=" + child, "T299_NEVER=" + never})...), "executions", "run", "c1", "--jobs", "1")
			waitFile(t, child, run)
			var pid int
			for end := time.Now().Add(30 * time.Second); pid == 0 && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				b, _ := os.ReadFile(child)
				pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			}
			if pid == 0 {
				t.Fatal("the child said no pid")
			}
			run.cmd.Process.Kill()
			run.wait(t)
			// Within the grace: 5 s for a command with no plugin (60 s here, a
			// bound, never a wait the test needs).
			for end := time.Now().Add(60 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(50 * time.Millisecond) {
				if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil && strings.Contains(string(b), ") Z ") {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("the command's child %d outlived the killed jhon", pid)
				}
			}
		})
	}
}
