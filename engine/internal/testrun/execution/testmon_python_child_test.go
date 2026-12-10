//go:build unix

package execution

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/suitepriority"
)

// T324 (L356, L357 F3): the python3 child that reads or merges a record is
// bounded for every script: its standard output is capped
// (boundedfile.RecordOutputLimit) and one over the cap is no output, its
// process group is killed at the timeout, and it writes its temporary files
// in a folder of its own under Jhon's, removed after it, each file within
// boundedfile.TestmonRecordLimit.

// gone is whether the process pid has ended (or is a zombie no one reaped
// yet), within a few seconds.
func gone(pid int) bool {
	for range 50 {
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return true
		}
		if f := strings.Fields(string(b)); len(f) > 2 && f[2] == "Z" {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func TestAReadersOutputOverTheCapIsNoRecord(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	// A record of 2,000 tests, each with a name of about 12 KB, every one of
	// which ran lib/tests/test_a.py: the reader's output is about 24 MB (a
	// view in an 8 KiB record printed 20 MB, L253).
	data := filepath.Join(tempDir(t), "0123456789abcdef.db")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("""
create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text);
insert into file_fp values (1, 'lib/tests/test_a.py', x'01', 1.0, 'abc');
create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit);
create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer);
""")
c.executemany("insert into test_execution values (?, 1, ?, 0.5, 0, 0)", ((i, "lib/tests/test_a.py::test_%012000d" % i) for i in range(2000)))
c.execute("insert into test_execution_file_fp select id, 1 from test_execution")
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text); create table if not exists environment(id integer primary key, environment_name text, system_packages text, python_version text);")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	start := time.Now()
	if reach, ok := TestmonReachers(data, "", []string{"lib/tests/test_a.py"}); ok {
		n := 0
		for _, names := range reach {
			n += len(names)
		}
		t.Errorf("an output over the cap was read: %d names", n)
	}
	if took := time.Since(start); took > time.Minute {
		t.Errorf("the reader took %s: its timeout, not its cap, ended it", took)
	}
}

func TestTheTimeoutKillsTheChildsProcessGroup(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	was := recordTimeout
	recordTimeout = 2 * time.Second
	t.Cleanup(func() { recordTimeout = was })
	pids := filepath.Join(tempDir(t), "pids")
	script := `import os, subprocess, sys, time
p = subprocess.Popen(["sleep", "300"])
with open(sys.argv[1], "w") as f:
    f.write("%d %d" % (os.getpid(), p.pid))
time.sleep(300)`
	start := time.Now()
	if _, err := recordPython(script, pids); err == nil {
		t.Error("a child its timeout killed read as one that ended")
	}
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("the call took %s", took)
	}
	b, err := os.ReadFile(pids)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range strings.Fields(string(b)) {
		pid, _ := strconv.Atoi(f)
		t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
		if !gone(pid) {
			t.Errorf("process %d is alive after the timeout", pid)
		}
	}
}

// L362: the child's temporary files are sqlite's, in Jhon's TMPDIR, and
// nothing is left there after a call, nor after its group is killed at the
// timeout: sqlite removes each from the folder as it opens it. The script
// spills a temp table to disk (its descriptors open in TMPDIR are counted,
// so the test fails if none was) before it ends or waits to be killed.
func TestNothingIsLeftInTMPDIRAfterAChild(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	was := recordTimeout
	recordTimeout = 5 * time.Second
	t.Cleanup(func() { recordTimeout = was })
	jhonTemp := tempDir(t)
	t.Setenv("TMPDIR", jhonTemp)
	work := tempDir(t)
	script := `import os, sqlite3, sys, time
c = sqlite3.connect(sys.argv[1])
c.execute("pragma temp_store = file")
c.execute("pragma cache_size = -64")
c.execute("create temp table spill as with recursive n(i) as (select 1 union all select i + 1 from n where i < 100000) select printf('%0200d', i) as x from n order by x desc")
tmp = os.path.realpath(os.environ["TMPDIR"])
held = 0
for fd in os.listdir("/proc/self/fd"):
    try:
        held += os.readlink("/proc/self/fd/" + fd).startswith(tmp + "/")
    except OSError:
        pass
with open(sys.argv[2], "w") as f:
    f.write(str(held))
if sys.argv[3] == "wait":
    time.sleep(300)`
	for _, end := range []string{"end", "wait"} {
		held := filepath.Join(work, end+".held")
		_, err := recordPython(script, filepath.Join(work, end+".db"), held, end)
		if (err != nil) != (end == "wait") {
			t.Errorf("%s: %v", end, err)
		}
		if b, err := os.ReadFile(held); err != nil || string(b) == "0" {
			t.Fatalf("%s: the child held no temporary file in TMPDIR (%q, %v): nothing spilled", end, b, err)
		}
		if left, _ := os.ReadDir(jhonTemp); len(left) > 0 {
			t.Errorf("%s: %v left in TMPDIR", end, left)
		}
	}
}

func TestNoFileTheChildWritesGrowsPastTheRecordsLimit(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	t.Setenv("TMPDIR", tempDir(t))
	// A sparse write past the limit uses no disk; under the limit it fails.
	script := `import os
with open(os.path.join(os.environ["TMPDIR"], "big"), "wb") as f:
    f.seek(` + strconv.Itoa(1<<30) + `)
    f.write(b"x")`
	if _, err := recordPython(script); err == nil {
		t.Error("the child wrote a file past the record's limit")
	}
	if _, err := recordPython(`print(1)`); err != nil {
		t.Errorf("an ordinary child failed: %v", err)
	}
}

// F4: with no python3 Jhon may run (none on PATH outside the folders a
// sandboxed command may write), a record reads as one python3 cannot read,
// as with no python3 at all: never a failure.
func TestWithNoPython3JhonMayRunARecordReadsAsWithoutPython3(t *testing.T) {
	data := filepath.Join(tempDir(t), "0123456789abcdef.db")
	testmonFake(t, data, 3, 0)
	if got := TestmonRecord(data); got != RecordUsable {
		t.Fatalf("TestmonRecord = %s", got)
	}
	was := PythonFor
	PythonFor = func([]string) string { return "" }
	t.Cleanup(func() { PythonFor = was })
	pythonMu.Lock()
	clear(pythonFound)
	pythonMu.Unlock()
	t.Cleanup(func() {
		pythonMu.Lock()
		clear(pythonFound)
		pythonMu.Unlock()
	})
	if got := TestmonRecord(data); got != RecordUnknown {
		t.Errorf("TestmonRecord = %s, want %s", got, RecordUnknown)
	}
	if _, ok := TestmonCounts(data); ok {
		t.Error("a record was read with no python3")
	}
}

// T0 (L5): the python3 that reads or merges a record is started with
// project.GroupKill, so the kernel sends it the parent-death signal when the
// THREAD that forked it ends, and Go ends a thread as soon as the goroutine
// locked to it returns, which suitepriority.startLowered does on purpose
// (P33, #215). An unpinned reader died with that thread, as a run whose
// private pytest-testmon copy failed with "signal: killed" did (L5): each
// reader stays on its OS thread from Start until Wait returns.
func TestARecordReaderIsNotKilledWithTheThreadThatForkedIt(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	const readers, suites = 40, 200
	finished := make(chan struct{})
	close(finished)
	policy := new(suitepriority.Policy)
	var reading, started sync.WaitGroup
	var mu sync.Mutex
	var killed, failed int
	for range readers {
		reading.Add(1)
		go func() {
			defer reading.Done()
			_, err := recordPython("import time; time.sleep(0.5)")
			if err == nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			failed++
			if strings.Contains(err.Error(), "signal: killed") {
				killed++
			}
		}()
	}
	for range suites {
		started.Add(1)
		go func() {
			defer started.Done()
			cmd := exec.Command("true")
			if policy.Start(cmd, finished) == nil {
				_ = cmd.Wait()
			}
		}()
	}
	reading.Wait()
	started.Wait()
	if failed > 0 {
		t.Errorf("%d of %d readers failed, %d of them killed with the thread that forked them", failed, readers, killed)
	}
}
