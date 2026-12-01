//go:build unix

package execution

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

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
// planted at the first run's cut marker or at a WAL copy's name leaves the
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
	if err := os.WriteFile(src+"-wal", []byte("wal"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(owner, dst+"-wal"); err != nil {
		t.Fatal(err)
	}
	_ = copyWAL(src, dst)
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
