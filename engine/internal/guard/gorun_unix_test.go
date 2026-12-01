//go:build unix

package guard

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// T302: the go.mod the guard reads to tell Jhon's command from another
// project's is the project's own file: a FIFO, a device or a folder there
// is no go.mod it can read, never a read that blocks the hook (T301's
// class); the package is then read by its folder, as no go.mod says it is
// another module's.
func TestT302AGoModThatIsNoFileNeverBlocksTheGuard(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"fifo/engine/cmd/jhon", "dir/engine/cmd/jhon", "dir/go.mod", "null/engine/cmd/jhon"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifo", "go.mod"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/zero", filepath.Join(root, "null", "go.mod")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"fifo", "dir", "null"} {
		done := make(chan []Finding, 1)
		go func() {
			done <- Classify("go run ./engine/cmd/jhon start --approve-hooks", ContextOf(filepath.Join(root, d)))
		}()
		select {
		case fs := <-done:
			if t302Find(fs, "ask", "jhon start --approve-hooks") == nil {
				t.Errorf("%s/go.mod: %+v, want the --approve-hooks ask (the package read by its folder)", d, fs)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s/go.mod: the guard blocked reading it", d)
		}
	}
}

// T302 B4: the install record syncTree reads, for every caller (the ask of
// `jhon sync` by name, the note of a go-run sync), is a file the line's
// HOME or XDG_STATE_HOME may name: a FIFO there is no record, never a read
// that blocks the hook.
func TestT302AnInstallRecordThatIsNoFileNeverBlocksTheGuard(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("JHON_ROOT", "")
	t.Setenv("JHON_SOURCE", "")
	jh, _, _ := t302Trees(t)
	h, st := filepath.Join(filepath.Dir(jh), "fh"), filepath.Join(filepath.Dir(jh), "fst")
	t.Setenv("HOME", h)
	for _, f := range []string{filepath.Join(h, ".local", "state", "jhon", "install.json"), filepath.Join(st, "jhon", "install.json")} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(f, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for line, want := range map[string]string{
		"HOME=" + h + " jhon sync":                                               "ask",
		"XDG_STATE_HOME=" + st + " HOME=" + h + " jhon sync":                     "ask",
		"XDG_STATE_HOME=" + st + " HOME=" + h + " go run ./engine/cmd/jhon sync": "note",
	} {
		done := make(chan []Finding, 1)
		go func() { done <- Classify(line, ContextOf(jh)) }()
		select {
		case fs := <-done:
			if f := t302Find(fs, want, ""); f == nil || !strings.Contains(f.What+f.Why, filepath.Join(h, "dev", "jhon")+" (no checkout is recorded here)") {
				t.Errorf("%s: %+v, want the %s naming ~/dev/jhon (a FIFO is no record)", line, fs, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the guard blocked reading a FIFO install record", line)
		}
	}
}
