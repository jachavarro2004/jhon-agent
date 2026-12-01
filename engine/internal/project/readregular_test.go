//go:build !windows

package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// T305 (A2 of L178): a file a sandboxed command can plant where Jhon's
// hooks read is read only when it is a regular file within the limit, and
// the read never waits: a FIFO, a link to an endless device and a file past
// the limit are errors, at once and with no memory to speak of.
func TestReadRegularReadsOnlyARegularFileWithinTheLimit(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	must(t, os.WriteFile(plain, []byte("gitdir: x\n"), 0o644))
	linked := filepath.Join(dir, "linked")
	must(t, os.Symlink(plain, linked))
	pipe := filepath.Join(dir, "pipe")
	must(t, syscall.Mkfifo(pipe, 0o600))
	zero := filepath.Join(dir, "zero")
	must(t, os.Symlink("/dev/zero", zero))
	big := filepath.Join(dir, "big")
	must(t, os.WriteFile(big, []byte(strings.Repeat("x", 101)), 0o644))
	for _, c := range []struct {
		path, want string
		bad        error
	}{
		{plain, "gitdir: x\n", nil},
		{linked, "gitdir: x\n", nil},
		{pipe, "", ErrNotRegular},
		{zero, "", ErrNotRegular},
		{big, "", ErrTooLarge},
		{filepath.Join(dir, "absent"), "", os.ErrNotExist},
	} {
		done := make(chan struct{})
		var b []byte
		var err error
		go func() { defer close(done); b, err = ReadRegular(c.path, 100) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the read waited", c.path)
		}
		if string(b) != c.want || (c.bad == nil) != (err == nil) || (c.bad != nil && !errors.Is(err, c.bad)) {
			t.Errorf("%s: %q, %v; want %q, %v", filepath.Base(c.path), b, err, c.want, c.bad)
		}
	}
}

// A `.git` file whose admin folder's gitdir file links to /dev/zero, or is
// a FIFO: the folder is a project with no common git folder, found at once
// (it read to the end of /dev/zero, or waited forever, on 0.4.1).
func TestALinkedWorktreesGitdirThatIsNoFileProvesNothing(t *testing.T) {
	for _, plant := range []func(string){
		func(p string) { must(t, os.Symlink("/dev/zero", p)) },
		func(p string) { must(t, syscall.Mkfifo(p, 0o600)) },
	} {
		dir := t.TempDir()
		admin := filepath.Join(dir, "common", "worktrees", "w")
		must(t, os.MkdirAll(admin, 0o755))
		proj := filepath.Join(dir, "proj")
		must(t, os.MkdirAll(proj, 0o755))
		must(t, os.WriteFile(filepath.Join(proj, ".git"), []byte("gitdir: "+admin+"\n"), 0o644))
		plant(filepath.Join(admin, "gitdir"))
		done := make(chan string, 1)
		go func() { done <- linkedCommon(filepath.Join(proj, ".git")) }()
		select {
		case common := <-done:
			if common != "" {
				t.Errorf("common %q; want none", common)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("linkedCommon waited on the planted gitdir file")
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
