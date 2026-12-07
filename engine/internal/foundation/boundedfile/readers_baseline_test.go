//go:build linux

package boundedfile_test

// T309 (odd/tasks/phase2-guards.md): one bounded reader, no behaviour
// change. This test pins what the public functions of both readers that
// existed before T309 (boundedfile.Read, ReadFile and Open, with and
// without NoFollow; sandbox.ReadBounded and sandbox.ThisHost().ReadBounded)
// answer for every kind of file a sandboxed command can leave where Jhon
// reads one. It was written and seen passing on the code before the two
// were made one, and is kept unchanged after.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// readerWithin runs call, failing the test when it does not return in 5 s
// (a reader that waits on a FIFO would hang forever).
func readerWithin(t *testing.T, what string, call func() string) string {
	t.Helper()
	done := make(chan string, 1)
	go func() { done <- call() }()
	select {
	case s := <-done:
		return s
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return in 5s", what)
	}
	return ""
}

// shownData is data as the observation shows it: its length and first bytes.
func shownData(data []byte) string {
	if data == nil {
		return "nil"
	}
	head := string(data[:min(len(data), 8)])
	return fmt.Sprintf("%d bytes %q", len(data), head)
}

// shownErr is err as the observation shows it: its text and what it is.
func shownErr(err error) string {
	if err == nil {
		return "nil"
	}
	return fmt.Sprintf("%q notread=%v notexist=%v", err.Error(), errors.Is(err, boundedfile.ErrNotRead), errors.Is(err, fs.ErrNotExist))
}

// observeReaders is every public reader's answer for the file at p with
// limit, one per line.
func observeReaders(t *testing.T, p string, limit int64) string {
	var lines []string
	add := func(name string, call func() string) {
		lines = append(lines, name+": "+readerWithin(t, name+" "+p, call))
	}
	add("Read", func() string {
		b, err := boundedfile.Read(p, limit)
		return shownData(b) + " err " + shownErr(err)
	})
	add("Read NoFollow", func() string {
		b, err := boundedfile.Read(p, limit, boundedfile.NoFollow)
		return shownData(b) + " err " + shownErr(err)
	})
	add("ReadFile", func() string {
		b, err := boundedfile.ReadFile(p)
		return shownData(b) + " err " + shownErr(err)
	})
	open := func(opts ...boundedfile.Options) string {
		f, err := boundedfile.Open(p, opts...)
		if err != nil {
			return "err " + shownErr(err)
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return "opened, no stat"
		}
		return fmt.Sprintf("opened %d bytes", fi.Size())
	}
	add("Open", func() string { return open() })
	add("Open NoFollow", func() string { return open(boundedfile.NoFollow) })
	add("sandbox.ReadBounded", func() string {
		b, present, problem := sandbox.ReadBounded(p, limit)
		return fmt.Sprintf("%s present=%v problem=%q", shownData(b), present, problem)
	})
	add("Host.ReadBounded", func() string {
		b, real, ok := sandbox.ThisHost().ReadBounded(p, limit)
		return fmt.Sprintf("%s real=%q ok=%v", shownData(b), real, ok)
	})
	return strings.Join(lines, "\n")
}

// TestBothReadersAnswerAsBefore: a regular file, an empty one, one at
// the limit and one a byte over it, a FIFO with no writer, a directory, a
// link to each of those, a link to /dev/zero, /dev/zero itself, a missing
// file, a link to it and an unreadable file, at a limit of whole MiB and at
// one of no whole KiB (the two readers name a limit differently).
func TestBothReadersAnswerAsBefore(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads a file of mode 000")
	}
	for _, limit := range []int64{1 << 20, 1500} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			dir := t.TempDir()
			at := func(name string) string { return filepath.Join(dir, name) }
			write := func(name string, n int64, mode fs.FileMode) {
				if err := os.WriteFile(at(name), []byte(strings.Repeat("x", int(n))), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("regular", 10, 0o644)
			write("empty", 0, 0o644)
			write("at-limit", limit, 0o644)
			write("over-limit", limit+1, 0o644)
			write("unreadable", 10, 0o000)
			if err := syscall.Mkfifo(at("fifo"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(at("folder"), 0o755); err != nil {
				t.Fatal(err)
			}
			targets := []string{"regular", "empty", "at-limit", "over-limit", "fifo", "folder", "missing", "unreadable"}
			for _, name := range targets {
				if err := os.Symlink(at(name), at("link-to-"+name)); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink("/dev/zero", at("link-to-dev-zero")); err != nil {
				t.Fatal(err)
			}
			cases := append([]string{}, targets...)
			for _, name := range targets {
				cases = append(cases, "link-to-"+name)
			}
			cases = append(cases, "link-to-dev-zero", "/dev/zero")
			var got []string
			for _, name := range cases {
				p := name
				if !filepath.IsAbs(p) {
					p = at(name)
				}
				got = append(got, "== "+name+"\n"+observeReaders(t, p, limit))
			}
			text := strings.Join(got, "\n")
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				text = strings.ReplaceAll(text, real, "{dir}")
			}
			text = strings.ReplaceAll(text, dir, "{dir}")
			want := readersBefore[limit]
			if text != want {
				t.Errorf("the readers answer differently (limit %d):\n--- got\n%s\n--- want\n%s", limit, text, want)
			}
		})
	}
}

// readersBefore is what the readers answered before T309, per limit.
var readersBefore = map[int64]string{
	1 << 20: `== regular
Read: 10 bytes "xxxxxxxx" err nil
Read NoFollow: 10 bytes "xxxxxxxx" err nil
ReadFile: 10 bytes "xxxxxxxx" err nil
Open: opened 10 bytes
Open NoFollow: opened 10 bytes
sandbox.ReadBounded: 10 bytes "xxxxxxxx" present=true problem=""
Host.ReadBounded: 10 bytes "xxxxxxxx" real="{dir}/regular" ok=true
== empty
Read: 0 bytes "" err nil
Read NoFollow: 0 bytes "" err nil
ReadFile: 0 bytes "" err nil
Open: opened 0 bytes
Open NoFollow: opened 0 bytes
sandbox.ReadBounded: 0 bytes "" present=true problem=""
Host.ReadBounded: 0 bytes "" real="{dir}/empty" ok=true
== at-limit
Read: 1048576 bytes "xxxxxxxx" err nil
Read NoFollow: 1048576 bytes "xxxxxxxx" err nil
ReadFile: 1048576 bytes "xxxxxxxx" err nil
Open: opened 1048576 bytes
Open NoFollow: opened 1048576 bytes
sandbox.ReadBounded: 1048576 bytes "xxxxxxxx" present=true problem=""
Host.ReadBounded: 1048576 bytes "xxxxxxxx" real="{dir}/at-limit" ok=true
== over-limit
Read: nil err "{dir}/over-limit is a file of more than 1 MiB, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/over-limit is a file of more than 1 MiB, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
ReadFile: 1048577 bytes "xxxxxxxx" err nil
Open: opened 1048577 bytes
Open NoFollow: opened 1048577 bytes
sandbox.ReadBounded: nil present=true problem="a file of more than 1024 KiB"
Host.ReadBounded: nil real="" ok=false
== fifo
Read: nil err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
ReadFile: nil err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a FIFO"
Host.ReadBounded: nil real="" ok=false
== folder
Read: nil err "{dir}/folder is a directory, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/folder is a directory, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
ReadFile: nil err "{dir}/folder is a directory, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/folder is a directory, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/folder is a directory, which Jhon does not read: only a regular file" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a directory"
Host.ReadBounded: nil real="" ok=false
== missing
Read: nil err "open {dir}/missing: no such file or directory" notread=false notexist=true
Read NoFollow: nil err "open {dir}/missing: no such file or directory" notread=false notexist=true
ReadFile: nil err "open {dir}/missing: no such file or directory" notread=false notexist=true
Open: err "open {dir}/missing: no such file or directory" notread=false notexist=true
Open NoFollow: err "open {dir}/missing: no such file or directory" notread=false notexist=true
sandbox.ReadBounded: nil present=false problem=""
Host.ReadBounded: nil real="" ok=false
== unreadable
Read: nil err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
ReadFile: nil err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a file that cannot be opened (open {dir}/unreadable: permission denied)"
Host.ReadBounded: nil real="" ok=false
== link-to-regular
Read: 10 bytes "xxxxxxxx" err nil
Read NoFollow: nil err "{dir}/link-to-regular is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-regular in place of the link (it points to {dir}/regular)" notread=true notexist=false
ReadFile: 10 bytes "xxxxxxxx" err nil
Open: opened 10 bytes
Open NoFollow: err "{dir}/link-to-regular is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-regular in place of the link (it points to {dir}/regular)" notread=true notexist=false
sandbox.ReadBounded: 10 bytes "xxxxxxxx" present=true problem=""
Host.ReadBounded: 10 bytes "xxxxxxxx" real="{dir}/regular" ok=true
== link-to-empty
Read: 0 bytes "" err nil
Read NoFollow: nil err "{dir}/link-to-empty is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-empty in place of the link (it points to {dir}/empty)" notread=true notexist=false
ReadFile: 0 bytes "" err nil
Open: opened 0 bytes
Open NoFollow: err "{dir}/link-to-empty is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-empty in place of the link (it points to {dir}/empty)" notread=true notexist=false
sandbox.ReadBounded: 0 bytes "" present=true problem=""
Host.ReadBounded: 0 bytes "" real="{dir}/empty" ok=true
== link-to-at-limit
Read: 1048576 bytes "xxxxxxxx" err nil
Read NoFollow: nil err "{dir}/link-to-at-limit is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-at-limit in place of the link (it points to {dir}/at-limit)" notread=true notexist=false
ReadFile: 1048576 bytes "xxxxxxxx" err nil
Open: opened 1048576 bytes
Open NoFollow: err "{dir}/link-to-at-limit is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-at-limit in place of the link (it points to {dir}/at-limit)" notread=true notexist=false
sandbox.ReadBounded: 1048576 bytes "xxxxxxxx" present=true problem=""
Host.ReadBounded: 1048576 bytes "xxxxxxxx" real="{dir}/at-limit" ok=true
== link-to-over-limit
Read: nil err "{dir}/link-to-over-limit is a file of more than 1 MiB, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-over-limit is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-over-limit in place of the link (it points to {dir}/over-limit)" notread=true notexist=false
ReadFile: 1048577 bytes "xxxxxxxx" err nil
Open: opened 1048577 bytes
Open NoFollow: err "{dir}/link-to-over-limit is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-over-limit in place of the link (it points to {dir}/over-limit)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a file of more than 1024 KiB"
Host.ReadBounded: nil real="" ok=false
== link-to-fifo
Read: nil err "{dir}/link-to-fifo is a FIFO, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-fifo is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-fifo in place of the link (it points to {dir}/fifo)" notread=true notexist=false
ReadFile: nil err "{dir}/link-to-fifo is a FIFO, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/link-to-fifo is a FIFO, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/link-to-fifo is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-fifo in place of the link (it points to {dir}/fifo)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a FIFO"
Host.ReadBounded: nil real="" ok=false
== link-to-folder
Read: nil err "{dir}/link-to-folder is a directory, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-folder is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-folder in place of the link (it points to {dir}/folder)" notread=true notexist=false
ReadFile: nil err "{dir}/link-to-folder is a directory, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/link-to-folder is a directory, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/link-to-folder is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-folder in place of the link (it points to {dir}/folder)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a directory"
Host.ReadBounded: nil real="" ok=false
== link-to-missing
Read: nil err "open {dir}/link-to-missing: no such file or directory" notread=false notexist=true
Read NoFollow: nil err "{dir}/link-to-missing is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-missing in place of the link (it points to {dir}/missing)" notread=true notexist=false
ReadFile: nil err "open {dir}/link-to-missing: no such file or directory" notread=false notexist=true
Open: err "open {dir}/link-to-missing: no such file or directory" notread=false notexist=true
Open NoFollow: err "{dir}/link-to-missing is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-missing in place of the link (it points to {dir}/missing)" notread=true notexist=false
sandbox.ReadBounded: nil present=false problem=""
Host.ReadBounded: nil real="" ok=false
== link-to-unreadable
Read: nil err "{dir}/link-to-unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-unreadable is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-unreadable in place of the link (it points to {dir}/unreadable)" notread=true notexist=false
ReadFile: nil err "{dir}/link-to-unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/link-to-unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/link-to-unreadable is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-unreadable in place of the link (it points to {dir}/unreadable)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a file that cannot be opened (open {dir}/link-to-unreadable: permission denied)"
Host.ReadBounded: nil real="" ok=false
== link-to-dev-zero
Read: nil err "{dir}/link-to-dev-zero is a device, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-dev-zero is a symbolic link, which Jhon does not read: only a regular file of at most 1 MiB; fix: put the file itself at {dir}/link-to-dev-zero in place of the link (it points to /dev/zero)" notread=true notexist=false
ReadFile: nil err "{dir}/link-to-dev-zero is a device, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/link-to-dev-zero is a device, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/link-to-dev-zero is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-dev-zero in place of the link (it points to /dev/zero)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a device"
Host.ReadBounded: nil real="" ok=false
== /dev/zero
Read: nil err "/dev/zero is a device, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
Read NoFollow: nil err "/dev/zero is a device, which Jhon does not read: only a regular file of at most 1 MiB" notread=true notexist=false
ReadFile: nil err "/dev/zero is a device, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "/dev/zero is a device, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "/dev/zero is a device, which Jhon does not read: only a regular file" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a device"
Host.ReadBounded: nil real="" ok=false`,
	1500: `== regular
Read: 10 bytes "xxxxxxxx" err nil
Read NoFollow: 10 bytes "xxxxxxxx" err nil
ReadFile: 10 bytes "xxxxxxxx" err nil
Open: opened 10 bytes
Open NoFollow: opened 10 bytes
sandbox.ReadBounded: 10 bytes "xxxxxxxx" present=true problem=""
Host.ReadBounded: 10 bytes "xxxxxxxx" real="{dir}/regular" ok=true
== empty
Read: 0 bytes "" err nil
Read NoFollow: 0 bytes "" err nil
ReadFile: 0 bytes "" err nil
Open: opened 0 bytes
Open NoFollow: opened 0 bytes
sandbox.ReadBounded: 0 bytes "" present=true problem=""
Host.ReadBounded: 0 bytes "" real="{dir}/empty" ok=true
== at-limit
Read: 1500 bytes "xxxxxxxx" err nil
Read NoFollow: 1500 bytes "xxxxxxxx" err nil
ReadFile: 1500 bytes "xxxxxxxx" err nil
Open: opened 1500 bytes
Open NoFollow: opened 1500 bytes
sandbox.ReadBounded: 1500 bytes "xxxxxxxx" present=true problem=""
Host.ReadBounded: 1500 bytes "xxxxxxxx" real="{dir}/at-limit" ok=true
== over-limit
Read: nil err "{dir}/over-limit is a file of more than 1500 bytes, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/over-limit is a file of more than 1500 bytes, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
ReadFile: 1501 bytes "xxxxxxxx" err nil
Open: opened 1501 bytes
Open NoFollow: opened 1501 bytes
sandbox.ReadBounded: nil present=true problem="a file of more than 1 KiB"
Host.ReadBounded: nil real="" ok=false
== fifo
Read: nil err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
ReadFile: nil err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/fifo is a FIFO, which Jhon does not read: only a regular file" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a FIFO"
Host.ReadBounded: nil real="" ok=false
== folder
Read: nil err "{dir}/folder is a directory, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/folder is a directory, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
ReadFile: nil err "{dir}/folder is a directory, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/folder is a directory, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/folder is a directory, which Jhon does not read: only a regular file" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a directory"
Host.ReadBounded: nil real="" ok=false
== missing
Read: nil err "open {dir}/missing: no such file or directory" notread=false notexist=true
Read NoFollow: nil err "open {dir}/missing: no such file or directory" notread=false notexist=true
ReadFile: nil err "open {dir}/missing: no such file or directory" notread=false notexist=true
Open: err "open {dir}/missing: no such file or directory" notread=false notexist=true
Open NoFollow: err "open {dir}/missing: no such file or directory" notread=false notexist=true
sandbox.ReadBounded: nil present=false problem=""
Host.ReadBounded: nil real="" ok=false
== unreadable
Read: nil err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
ReadFile: nil err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a file that cannot be opened (open {dir}/unreadable: permission denied)"
Host.ReadBounded: nil real="" ok=false
== link-to-regular
Read: 10 bytes "xxxxxxxx" err nil
Read NoFollow: nil err "{dir}/link-to-regular is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-regular in place of the link (it points to {dir}/regular)" notread=true notexist=false
ReadFile: 10 bytes "xxxxxxxx" err nil
Open: opened 10 bytes
Open NoFollow: err "{dir}/link-to-regular is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-regular in place of the link (it points to {dir}/regular)" notread=true notexist=false
sandbox.ReadBounded: 10 bytes "xxxxxxxx" present=true problem=""
Host.ReadBounded: 10 bytes "xxxxxxxx" real="{dir}/regular" ok=true
== link-to-empty
Read: 0 bytes "" err nil
Read NoFollow: nil err "{dir}/link-to-empty is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-empty in place of the link (it points to {dir}/empty)" notread=true notexist=false
ReadFile: 0 bytes "" err nil
Open: opened 0 bytes
Open NoFollow: err "{dir}/link-to-empty is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-empty in place of the link (it points to {dir}/empty)" notread=true notexist=false
sandbox.ReadBounded: 0 bytes "" present=true problem=""
Host.ReadBounded: 0 bytes "" real="{dir}/empty" ok=true
== link-to-at-limit
Read: 1500 bytes "xxxxxxxx" err nil
Read NoFollow: nil err "{dir}/link-to-at-limit is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-at-limit in place of the link (it points to {dir}/at-limit)" notread=true notexist=false
ReadFile: 1500 bytes "xxxxxxxx" err nil
Open: opened 1500 bytes
Open NoFollow: err "{dir}/link-to-at-limit is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-at-limit in place of the link (it points to {dir}/at-limit)" notread=true notexist=false
sandbox.ReadBounded: 1500 bytes "xxxxxxxx" present=true problem=""
Host.ReadBounded: 1500 bytes "xxxxxxxx" real="{dir}/at-limit" ok=true
== link-to-over-limit
Read: nil err "{dir}/link-to-over-limit is a file of more than 1500 bytes, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-over-limit is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-over-limit in place of the link (it points to {dir}/over-limit)" notread=true notexist=false
ReadFile: 1501 bytes "xxxxxxxx" err nil
Open: opened 1501 bytes
Open NoFollow: err "{dir}/link-to-over-limit is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-over-limit in place of the link (it points to {dir}/over-limit)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a file of more than 1 KiB"
Host.ReadBounded: nil real="" ok=false
== link-to-fifo
Read: nil err "{dir}/link-to-fifo is a FIFO, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-fifo is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-fifo in place of the link (it points to {dir}/fifo)" notread=true notexist=false
ReadFile: nil err "{dir}/link-to-fifo is a FIFO, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/link-to-fifo is a FIFO, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/link-to-fifo is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-fifo in place of the link (it points to {dir}/fifo)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a FIFO"
Host.ReadBounded: nil real="" ok=false
== link-to-folder
Read: nil err "{dir}/link-to-folder is a directory, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-folder is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-folder in place of the link (it points to {dir}/folder)" notread=true notexist=false
ReadFile: nil err "{dir}/link-to-folder is a directory, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/link-to-folder is a directory, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/link-to-folder is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-folder in place of the link (it points to {dir}/folder)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a directory"
Host.ReadBounded: nil real="" ok=false
== link-to-missing
Read: nil err "open {dir}/link-to-missing: no such file or directory" notread=false notexist=true
Read NoFollow: nil err "{dir}/link-to-missing is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-missing in place of the link (it points to {dir}/missing)" notread=true notexist=false
ReadFile: nil err "open {dir}/link-to-missing: no such file or directory" notread=false notexist=true
Open: err "open {dir}/link-to-missing: no such file or directory" notread=false notexist=true
Open NoFollow: err "{dir}/link-to-missing is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-missing in place of the link (it points to {dir}/missing)" notread=true notexist=false
sandbox.ReadBounded: nil present=false problem=""
Host.ReadBounded: nil real="" ok=false
== link-to-unreadable
Read: nil err "{dir}/link-to-unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-unreadable is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-unreadable in place of the link (it points to {dir}/unreadable)" notread=true notexist=false
ReadFile: nil err "{dir}/link-to-unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/link-to-unreadable is a file that cannot be opened (permission denied), which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/link-to-unreadable is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-unreadable in place of the link (it points to {dir}/unreadable)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a file that cannot be opened (open {dir}/link-to-unreadable: permission denied)"
Host.ReadBounded: nil real="" ok=false
== link-to-dev-zero
Read: nil err "{dir}/link-to-dev-zero is a device, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "{dir}/link-to-dev-zero is a symbolic link, which Jhon does not read: only a regular file of at most 1500 bytes; fix: put the file itself at {dir}/link-to-dev-zero in place of the link (it points to /dev/zero)" notread=true notexist=false
ReadFile: nil err "{dir}/link-to-dev-zero is a device, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "{dir}/link-to-dev-zero is a device, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "{dir}/link-to-dev-zero is a symbolic link, which Jhon does not read: only a regular file; fix: put the file itself at {dir}/link-to-dev-zero in place of the link (it points to /dev/zero)" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a device"
Host.ReadBounded: nil real="" ok=false
== /dev/zero
Read: nil err "/dev/zero is a device, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
Read NoFollow: nil err "/dev/zero is a device, which Jhon does not read: only a regular file of at most 1500 bytes" notread=true notexist=false
ReadFile: nil err "/dev/zero is a device, which Jhon does not read: only a regular file of at most 64 MiB" notread=true notexist=false
Open: err "/dev/zero is a device, which Jhon does not read: only a regular file" notread=true notexist=false
Open NoFollow: err "/dev/zero is a device, which Jhon does not read: only a regular file" notread=true notexist=false
sandbox.ReadBounded: nil present=true problem="a device"
Host.ReadBounded: nil real="" ok=false`,
}
