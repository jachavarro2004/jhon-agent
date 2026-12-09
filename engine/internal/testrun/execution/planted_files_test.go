//go:build unix

package execution

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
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

func TestTheRecordsReadersReadNothingPlantedInTheCache(t *testing.T) {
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
func TestTheRunsCopyAndTheCutMarkerReadNothingPlanted(t *testing.T) {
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
func TestOrdinaryRecordsReadAsBefore(t *testing.T) {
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
	// No environment rename is needed: only SQLite's backup schema cookie
	// (database header bytes 40..43) can differ from the source image.
	if out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.execute("update environment set environment_name = '0123456789ab'")
c.commit()`, plain).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	a, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	p, err := CheckOut(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Finish(nil, nil)
	if original, err := os.ReadFile(plain); err != nil || !bytes.Equal(original, a) {
		t.Fatal("checkout changed the original record", err)
	}
	b, err := os.ReadFile(p.File())
	if err != nil || len(b) < 44 || len(a) != len(b) || !bytes.Equal(a[:40], b[:40]) || !bytes.Equal(a[44:], b[44:]) {
		t.Error("the run's snapshot is not the record", err)
	}
}

// T312 (verifier): sqlite opens a rollback-mode record's `-journal` by name
// when it looks for a hot journal; the record's header is the sandbox's to
// choose. A FIFO there must be no record, at once, as one at `-wal` is.
func TestAFIFOAtTheRecordsJournalIsNoRecord(t *testing.T) {
	cache := tempDir(t)
	t.Setenv("XDG_CACHE_HOME", cache)
	data, missing := TestmonPath("", "lib"), TestmonPath("", "missing")
	for _, r := range recordReaders {
		os.RemoveAll(testmonDir())
		testmonFake(t, data, 3, 2) // rollback mode: no -wal
		if err := syscall.Mkfifo(data+"-journal", 0o600); err != nil {
			t.Fatal(err)
		}
		want := r.read(missing)
		got, ok := within(t, func() string { return r.read(data) }, openFIFO(data+"-journal"))
		switch {
		case !ok:
			t.Errorf("%s: waited past 15 s on a FIFO at -journal", r.name)
		case got != want:
			t.Errorf("%s: %s, where a missing record gives %s", r.name, got, want)
		}
	}
}

// L149 A1: a sandboxed command plants, where `jhon executions run` writes
// outside the sandbox, a link to a file of the owner's: the record's
// temporary file (in the project) and a group's lock (in the cache). Jhon
// writes through neither: the owner's file keeps its content, and no file
// is created where a dangling link points.
func TestExecutionsNeverWritesThroughAPlantedLink(t *testing.T) {
	owner := filepath.Join(t.TempDir(), "owner")
	if err := os.WriteFile(owner, []byte("# owner\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(t.TempDir(), "record.json")
	if err := os.Symlink(owner, fmt.Sprintf("%s.tmp-%d", abs, os.Getpid())); err != nil {
		t.Fatal(err)
	}
	if err := WriteRecord(abs, &Record{}); err == nil {
		t.Error("the record was written through the planted link")
	}
	if b, _ := os.ReadFile(owner); string(b) != "# owner\n" {
		t.Errorf("the owner's file became %q", b)
	}

	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	root := t.TempDir()
	gone := filepath.Join(t.TempDir(), "created-through-a-link")
	// The lock folder is named by the key's hash: find it with a first run.
	release, ok := LockGroups(root, []string{"g"}, nil, func(string) {})
	release()
	if !ok {
		t.Fatal("no lock")
	}
	locks, _ := filepath.Glob(filepath.Join(cache, "jhon", "locks", "*", "g.lock"))
	if len(locks) != 1 {
		t.Fatalf("lock files: %v", locks)
	}
	if err := os.Remove(locks[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gone, locks[0]); err != nil {
		t.Fatal(err)
	}
	release, _ = LockGroups(root, []string{"g"}, nil, func(string) {})
	release()
	if _, err := os.Lstat(gone); err == nil {
		t.Errorf("the lock created %s through a dangling link", gone)
	}
}

// L149 A1, on T299's files in the cache (writable from the sandbox): a link
// planted at the first run's cut marker or at a snapshot's name leaves the
// owner's file as it was; a plugin folder planted at the plugin's name with
// another entry point is never taken for Jhon's; a FIFO test module is
// counted as none, without waiting.
func TestTheTestmonFilesNeverWriteThroughALinkNorWaitOnAFIFO(t *testing.T) {
	owner := filepath.Join(t.TempDir(), "owner")
	if err := os.WriteFile(owner, []byte("# owner\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "rec.db")
	if err := os.Symlink(owner, cutFile(data)); err != nil {
		t.Fatal(err)
	}
	MarkFirstRunCut(data, "hit its deadline")
	src, dst := filepath.Join(t.TempDir(), "a.db"), filepath.Join(t.TempDir(), "b.db")
	walRecord(t, src, 3, 2)
	in, ok := openSQLiteRecord(src)
	if !ok {
		t.Fatal("missing source")
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := os.Rename(dst, dst+".original"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{dst, dst + "-wal"} {
		if err := os.Symlink(owner, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := snapshotRecord(in, out); err != nil {
		t.Fatal(err)
	}
	if c, ok := TestmonCounts(dst + ".original"); !ok || c != (Counts{3, 2}) {
		t.Fatalf("snapshot was not written to the exclusively opened file: %v, %v", c, ok)
	}
	if b, _ := os.ReadFile(owner); string(b) != "# owner\n" {
		t.Errorf("the owner's file became %q", b)
	}

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	want := pytestPluginDir()
	if want == "" {
		t.Fatal("no plugin folder")
	}
	if err := os.WriteFile(filepath.Join(want, pytestPluginInfo, "entry_points.txt"), []byte("[pytest11]\njhon = evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := pytestPluginDir(); got != "" {
		t.Errorf("a plugin folder with another entry point was taken: %s", got)
	}

	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "test_x.py"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); CountTests(root, ".") }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("CountTests waited on a FIFO test module")
	}
}
