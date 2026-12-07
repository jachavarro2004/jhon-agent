//go:build unix

package boundedfile

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// readWithin is Read, failing the test when it does not return in 5 s (a
// FIFO read blocks forever).
func readWithin(t *testing.T, path string, limit int64, opts ...Options) ([]byte, error) {
	t.Helper()
	type result struct {
		b   []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		b, err := Read(path, limit, opts...)
		done <- result{b, err}
	}()
	select {
	case r := <-done:
		return r.b, r.err
	case <-time.After(5 * time.Second):
		t.Fatalf("Read(%s) did not return in 5s", path)
	}
	return nil, nil
}

// Every kind of file a sandboxed command can leave where Jhon reads one:
// only a regular file within the limit is read, wherever a link leads
// (unless NoFollow); every other is an *Error naming the file and what it
// is, without blocking; a missing file is fs.ErrNotExist.
func TestReadReadsOnlyARegularFileWithinTheLimit(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	link := func(name, target string) string {
		p := filepath.Join(dir, name)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	regular := write("regular", "gitdir: x\n")
	big := write("big", strings.Repeat("x", 65))
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "sock")
	// A socket is bound by its whole path, 108 bytes at most: bind it by its
	// name from its folder, so a long temporary folder does not fail the test.
	t.Chdir(dir)
	l, err := net.Listen("unix", "sock")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.WriteFile(filepath.Join(outside, "f"), []byte("far"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, path string
		opts       []Options
		want, what string
	}{
		{"a regular file", regular, nil, "gitdir: x\n", ""},
		{"a file at the limit", write("at", strings.Repeat("y", 64)), nil, strings.Repeat("y", 64), ""},
		{"a file over the limit", big, nil, "", "a file of more than 64 bytes"},
		{"a FIFO", fifo, nil, "", "a FIFO"},
		{"a link to a FIFO", link("to-fifo", fifo), nil, "", "a FIFO"},
		{"a directory", sub, nil, "", "a directory"},
		{"a socket", sock, nil, "", "a socket or a FIFO"},
		{"a link to a device", link("to-dev", "/dev/zero"), nil, "", "a device"},
		{"a link to a tty device", link("to-tty", "/dev/tty"), nil, "", ""},
		{"a link to a file outside", link("to-outside", filepath.Join(outside, "f")), nil, "far", ""},
		{"a link, not followed", link("to-outside-nf", filepath.Join(outside, "f")), []Options{NoFollow}, "", "a symbolic link"},
		{"a regular file, not followed", regular, []Options{NoFollow}, "gitdir: x\n", ""},
	} {
		b, err := readWithin(t, c.path, 64, c.opts...)
		var e *Error
		switch {
		case c.name == "a link to a tty device":
			// /dev/tty opens only on a terminal; either way it is not read.
			if err == nil || !errors.Is(err, ErrNotRead) {
				t.Errorf("%s: %q, %v; want it not read", c.name, b, err)
			}
		case c.what == "":
			if err != nil || string(b) != c.want {
				t.Errorf("%s: %q, %v; want %q", c.name, b, err, c.want)
			}
		case !errors.As(err, &e) || e.What != c.what || e.Path != c.path || b != nil:
			t.Errorf("%s: %q, %v; want an Error %q for %s", c.name, b, err, c.what, c.path)
		case !errors.Is(err, ErrNotRead):
			t.Errorf("%s: %v is not ErrNotRead", c.name, err)
		case !strings.HasPrefix(err.Error(), c.path+" is "+c.what+", which Jhon does not read: only a regular file of at most 64 bytes"):
			t.Errorf("%s: message %q", c.name, err)
		}
	}
	if _, err := readWithin(t, filepath.Join(dir, "missing"), 64); !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotRead) {
		t.Errorf("a missing file: %v; want fs.ErrNotExist", err)
	}
	if _, err := readWithin(t, filepath.Join(regular, "below"), 64); err == nil || errors.Is(err, ErrNotRead) {
		t.Errorf("a path below a file: %v; want the open's error", err)
	}
}

// The limit's unit in the message.
func TestSizeNamesTheLimitInItsUnit(t *testing.T) {
	for limit, want := range map[int64]string{64: "64 bytes", 64 << 10: "64 KiB", 4 << 20: "4 MiB", 1<<20 + 1: "1048577 bytes"} {
		if got := size(limit); got != want {
			t.Errorf("size(%d) = %q; want %q", limit, got, want)
		}
	}
}

// Open is Read's judgement with no limit: a regular file of any size is
// opened; a FIFO is not, without blocking.
func TestOpenOpensOnlyARegularFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "transcript")
	if err := os.WriteFile(p, []byte(strings.Repeat("z", 1<<16)), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Open(p)
	if err != nil {
		t.Fatalf("a regular file: %v", err)
	}
	f.Close()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		f, err := Open(fifo)
		if f != nil {
			f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		var e *Error
		if !errors.As(err, &e) || e.What != "a FIFO" || err.Error() != fifo+" is a FIFO, which Jhon does not read: only a regular file" {
			t.Errorf("a FIFO: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Open of a FIFO did not return in 5s")
	}
}
