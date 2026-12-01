//go:build unix

package boundedfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// WriteFile writes only a regular file of this user's: a link at the path
// (to a file, or dangling) is refused and nothing changes where it points; a
// FIFO is refused at once; a regular file is truncated and written.
func TestWriteFileNeverWritesThroughALinkOrIntoAFIFO(t *testing.T) {
	dir := t.TempDir()
	owner := filepath.Join(dir, "owner")
	if err := os.WriteFile(owner, []byte("# owner\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(owner, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling")
	gone := filepath.Join(dir, "gone")
	if err := os.Symlink(gone, dangling); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, what string }{{link, "a symbolic link"}, {dangling, "a symbolic link"}, {fifo, "a socket or a FIFO"}} {
		done := make(chan error, 1)
		go func() { done <- WriteFile(c.path, []byte("5"), 0o600) }()
		select {
		case err := <-done:
			var e *Error
			if !errors.As(err, &e) || e.What != c.what || e.Path != c.path {
				t.Errorf("%s: %v; want %q", c.path, err, c.what)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: WriteFile did not return in 5s", c.path)
		}
	}
	if b, _ := os.ReadFile(owner); string(b) != "# owner\n" {
		t.Errorf("the linked file became %q", b)
	}
	if _, err := os.Lstat(gone); err == nil {
		t.Error("a file was created where the dangling link points")
	}
	plain := filepath.Join(dir, "plain")
	for _, text := range []string{"a longer first text", "5"} {
		if err := WriteFile(plain, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(plain); string(b) != text {
			t.Errorf("plain: %q; want %q", b, text)
		}
	}
}

// WriteNew creates a new file only: anything there, a dangling link too,
// is fs.ErrExist and left alone.
func TestWriteNewCreatesOnlyANewFile(t *testing.T) {
	dir := t.TempDir()
	gone := filepath.Join(dir, "gone")
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(gone, dangling); err != nil {
		t.Fatal(err)
	}
	if err := WriteNew(dangling, []byte("x"), 0o600); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a dangling link: %v; want fs.ErrExist", err)
	}
	if _, err := os.Lstat(gone); err == nil {
		t.Error("a file was created where the dangling link points")
	}
	fresh := filepath.Join(dir, "fresh")
	if err := WriteNew(fresh, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(fresh); string(b) != "x" {
		t.Errorf("fresh: %q", b)
	}
}
