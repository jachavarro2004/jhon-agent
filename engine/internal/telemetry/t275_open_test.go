//go:build unix

package telemetry

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// T275 (B1 of its round): Record never waits on what it opens. The day's
// file is where a hook writes on every guarded call; a FIFO, a link, a
// device or a folder planted there means no record, at once, and is left
// as it was (T301's rule for a write where a command can plant a file).
func TestT275RecordNeverWaitsOnWhatTheDaysFileIs(t *testing.T) {
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		what  string
		plant func(t *testing.T, file string)
		kind  os.FileMode
	}{
		{"a FIFO with no reader", func(t *testing.T, file string) {
			if err := syscall.Mkfifo(file, 0o600); err != nil {
				t.Fatal(err)
			}
		}, os.ModeNamedPipe},
		{"a FIFO with a reader", func(t *testing.T, file string) {
			if err := syscall.Mkfifo(file, 0o600); err != nil {
				t.Fatal(err)
			}
			r, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				buf := make([]byte, 64)
				if n, _ := r.Read(buf); n > 0 {
					t.Errorf("the FIFO was written: %q", buf[:n])
				}
				r.Close()
			})
		}, os.ModeNamedPipe},
		{"a link to a file elsewhere", func(t *testing.T, file string) {
			target := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.WriteFile(target, []byte("theirs\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, file); err != nil {
				t.Fatal(err)
			}
		}, os.ModeSymlink},
		{"a folder", func(t *testing.T, file string) {
			if err := os.Mkdir(file, 0o700); err != nil {
				t.Fatal(err)
			}
		}, os.ModeDir},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("JHON_TELEMETRY", "on")
			if err := os.MkdirAll(Dir(), 0o700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(Dir(), "2026-10-30.jsonl")
			c.plant(t, file)
			done := make(chan struct{})
			go func() {
				defer close(done)
				Record(Event{Time: at, Name: "jhon.hook", Attributes: map[string]any{"jhon.decision": "allow"}})
			}()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatalf("Record still waits 3 s after it was called on %s", c.what)
			}
			fi, err := os.Lstat(file)
			if err != nil || fi.Mode().Type() != c.kind {
				t.Errorf("%s was not left as it was: %v %v", c.what, fi, err)
			}
			if c.kind == os.ModeSymlink {
				if b, _ := os.ReadFile(file); string(b) != "theirs\n" {
					t.Errorf("the link's target was written: %q", b)
				}
			}
		})
	}
}

// PRESERVE: an ordinary record is appended to the day's regular file as
// before: the line Line gives, after what the file held, the file's mode
// 0600 when Record creates it.
func TestT275AnOrdinaryRecordIsAppendedAsBefore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JHON_TELEMETRY", "on")
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	first := Event{Time: at, Name: "jhon.hook", Severity: "WARN", Attributes: map[string]any{"jhon.decision": "deny", "process.exit.code": 2}}
	second := Event{Time: at, Name: "jhon.command"}
	Record(first)
	Record(second)
	file := filepath.Join(Dir(), "2026-10-30.jsonl")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if want := string(Line(first)) + string(Line(second)); string(b) != want {
		t.Errorf("got  %q\nwant %q", b, want)
	}
	if fi, _ := os.Stat(file); fi == nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi)
	}
}
