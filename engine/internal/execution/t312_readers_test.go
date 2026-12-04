//go:build unix

package execution

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/boundedfile"
)

// T312: the pytest-testmon records' folder is in the cache, which a
// sandboxed command can write (pytest-testmon writes its record there from
// inside). Jhon reads those records outside the sandbox, through python3's
// sqlite3 or its own reads. A link, a FIFO, a folder, a file over
// boundedfile.TestmonRecordLimit or a link at a folder above the record,
// planted where a reader opens, is no record to that reader: it says what
// it says of a missing one, at once.

// recordReaders are the readers of a record outside the sandbox, each
// giving what it says of the record at data as text.
var recordReaders = []struct {
	name string
	read func(data string) string
}{
	{"TestmonCounts", func(d string) string { return fmt.Sprint(TestmonCounts(d)) }},
	{"TestmonRecord", func(d string) string { return TestmonRecord(d) }},
	{"TestmonReach", func(d string) string { return fmt.Sprint(TestmonReach(d, "", []string{"lib/tests/test_a.py"})) }},
	{"TestmonReachers", func(d string) string { return fmt.Sprint(TestmonReachers(d, "", []string{"lib/tests/test_a.py"})) }},
	{"TestmonHeld", func(d string) string { return fmt.Sprint(TestmonHeld(d, "", []string{"lib/tests/test_a.py"})) }},
}

// within runs read in a bounded time: ok is false when it waited past it;
// unblock then lets it go (a writer opening the FIFO it waits on).
func within(t *testing.T, read func() string, unblock func()) (got string, ok bool) {
	t.Helper()
	done := make(chan string, 1)
	go func() { done <- read() }()
	select {
	case got = <-done:
		return got, true
	case <-time.After(15 * time.Second):
	}
	if unblock != nil {
		unblock()
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the reader still waits after its FIFO was opened")
	}
	return "", false
}

// openFIFO opens the FIFO at p for writing and closes it, which lets a
// reader waiting on its open go on (to its end of file).
func openFIFO(p string) func() {
	return func() {
		if f, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	}
}

// walRecord makes at path a record in WAL mode whose last rows are still in
// its write-ahead log: what a run of pytest-testmon cut short leaves.
func walRecord(t *testing.T, path string, ran, pending int) {
	t.Helper()
	testmonFake(t, path, 0, 0)
	script := `import os, sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("pragma journal_mode=wal")
c.execute("pragma wal_autocheckpoint=0")
ran, pending = int(sys.argv[2]), int(sys.argv[3])
for i in range(ran + pending):
    c.execute("insert into test_execution values (?, 1, ?, ?, 0, 0)", (i, "lib/tests/test_a.py::test_%d" % i, 0.5 if i < ran else None))
    c.execute("insert into test_execution_file_fp values (?, ?)", (i, 1 if i < ran else 2))
c.commit()
os._exit(0)`
	if out, err := exec.Command("python3", "-I", "-c", script, path, fmt.Sprint(ran), fmt.Sprint(pending)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if st, err := os.Stat(path + "-wal"); err != nil || st.Size() == 0 {
		t.Fatalf("no write-ahead log beside %s: %v", path, err)
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestT312TheRecordsReadersReadNothingPlantedInTheCache(t *testing.T) {
	cache := tempDir(t)
	t.Setenv("XDG_CACHE_HOME", cache)
	data, missing := TestmonPath("", "lib"), TestmonPath("", "missing")
	owner := filepath.Join(tempDir(t), "owner.db")
	testmonFake(t, owner, 3, 2)
	if err := os.MkdirAll(testmonDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	reset := func() {
		t.Helper()
		if err := os.RemoveAll(testmonDir()); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(testmonDir(), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	plants := []struct {
		name  string
		plant func() (unblock func())
	}{
		{"(a) a link to the owner's record", func() func() {
			if err := os.Symlink(owner, data); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{"(b) a link to /dev/zero", func() func() {
			if err := os.Symlink("/dev/zero", data); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{"(c) a FIFO with no writer", func() func() {
			if err := syscall.Mkfifo(data, 0o600); err != nil {
				t.Fatal(err)
			}
			return openFIFO(data)
		}},
		{"(d) a folder", func() func() {
			if err := os.Mkdir(data, 0o755); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{"(e) a sound record of more than TestmonRecordLimit", func() func() {
			copyFile(t, owner, data)
			if err := os.Truncate(data, boundedfile.TestmonRecordLimit+1); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{"(f) a link at the records' folder", func() func() {
			elsewhere := tempDir(t)
			copyFile(t, owner, filepath.Join(elsewhere, filepath.Base(data)))
			if err := os.Remove(testmonDir()); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, testmonDir()); err != nil {
				t.Fatal(err)
			}
			return nil
		}},
		{"(g) a sound record in WAL mode with a FIFO at its write-ahead log", func() func() {
			walRecord(t, data, 3, 2)
			if err := os.Remove(data + "-wal"); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(data+"-wal", 0o600); err != nil {
				t.Fatal(err)
			}
			return openFIFO(data + "-wal")
		}},
	}
	for _, p := range plants {
		for _, r := range recordReaders {
			reset()
			want := r.read(missing)
			unblock := p.plant()
			got, ok := within(t, func() string { return r.read(data) }, unblock)
			switch {
			case !ok:
				t.Errorf("%s, %s: waited past 15 s", p.name, r.name)
			case got != want:
				t.Errorf("%s, %s: %s, where a missing record gives %s", p.name, r.name, got, want)
			}
		}
	}
}

// T312, the run's copy (CheckOut) and the cut marker (FirstRunCut): a link
// planted at the record gives the run no copy of what it leads to, a FIFO
// there no wait; a link at the marker gives no marker.
func TestT312TheRunsCopyAndTheCutMarkerReadNothingPlanted(t *testing.T) {
	cache := tempDir(t)
	t.Setenv("XDG_CACHE_HOME", cache)
	data := TestmonPath("", "lib")
	if err := os.MkdirAll(testmonDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(tempDir(t), "secret")
	write(t, secret, "the owner's secret\n")

	if err := os.Symlink(secret, cutFile(data)); err != nil {
		t.Fatal(err)
	}
	if why, cut := FirstRunCut(data); cut || why != "" {
		t.Errorf("FirstRunCut read through a link at the marker: %q, %v", why, cut)
	}
	if err := os.Remove(cutFile(data)); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(secret, data); err != nil {
		t.Fatal(err)
	}
	p, err := CheckOut(data)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p.File()); err == nil && strings.Contains(string(b), "secret") {
		t.Errorf("the run's copy holds what the link at the record leads to: %q", b)
	}
	p.Finish(nil, nil)
	if b, _ := os.ReadFile(secret); string(b) != "the owner's secret\n" {
		t.Errorf("the owner's file became %q", b)
	}
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}

	if err := syscall.Mkfifo(data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := within(t, func() string {
		p, err := CheckOut(data)
		if err != nil {
			return err.Error()
		}
		p.Finish(nil, nil)
		return ""
	}, openFIFO(data)); !ok {
		t.Error("CheckOut waited on a FIFO at the record past 15 s")
	}
}

// T312 PRESERVE: an ordinary record in the cache, and one in WAL mode whose
// last rows are still in its write-ahead log, read as before.
func TestT312OrdinaryRecordsReadAsBefore(t *testing.T) {
	cache := tempDir(t)
	t.Setenv("XDG_CACHE_HOME", cache)
	plain, wal := TestmonPath("", "plain"), TestmonPath("", "wal")
	testmonFake(t, plain, 3, 2)
	walRecord(t, wal, 3, 2)
	for _, data := range []string{plain, wal} {
		if c, ok := TestmonCounts(data); !ok || c != (Counts{3, 2}) {
			t.Errorf("TestmonCounts(%s) = %+v, %v", filepath.Base(data), c, ok)
		}
		if s := TestmonRecord(data); s != RecordUsable {
			t.Errorf("TestmonRecord(%s) = %s", filepath.Base(data), s)
		}
		if r, ok := TestmonReach(data, "", []string{"lib/tests/test_a.py"}); !ok || r.Tests != 5 || r.Total != 5 || r.Pending != 2 {
			t.Errorf("TestmonReach(%s) = %+v, %v", filepath.Base(data), r, ok)
		}
		if m, ok := TestmonReachers(data, "", []string{"lib/tests/test_a.py"}); !ok || len(m["lib/tests/test_a.py"]) != 5 {
			t.Errorf("TestmonReachers(%s) = %v, %v", filepath.Base(data), m, ok)
		}
		if h, ok := TestmonHeld(data, "", []string{"lib/tests/test_a.py", "lib/tests/test_b.py"}); !ok || fmt.Sprint(h) != "[lib/tests/test_a.py]" {
			t.Errorf("TestmonHeld(%s) = %v, %v", filepath.Base(data), h, ok)
		}
	}
	MarkFirstRunCut(plain, "hit its 20 min deadline")
	if why, cut := FirstRunCut(plain); !cut || why != "hit its 20 min deadline" {
		t.Errorf("FirstRunCut = %q, %v", why, cut)
	}
	// A record whose environment is named is copied byte for byte (one
	// named `default`, from before T336, is adopted in the copy: adoptDefault).
	if out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("update environment set environment_name = '0123456789ab'")
c.commit()`, plain).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	p, err := CheckOut(plain)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(plain)
	f, err := os.Open(p.File())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if string(a) != string(b) {
		t.Error("the run's copy is not the record")
	}
	p.Finish(nil, nil)
}
