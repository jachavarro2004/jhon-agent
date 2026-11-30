//go:build unix

package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/boundedfile"
)

// within runs f, failing the test when it does not return in 5 s: a read
// of a FIFO blocks forever.
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return in 5s", what)
	}
}

// plant makes p what kind names: a FIFO, a folder, a file one byte over
// limit, a link to a device, or a link to a regular file outside, which
// holds text.
func plant(t *testing.T, p, kind string, limit int64, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	var err error
	switch kind {
	case "fifo":
		err = syscall.Mkfifo(p, 0o600)
	case "dir":
		err = os.Mkdir(p, 0o755)
	case "big":
		err = os.WriteFile(p, []byte(text+strings.Repeat("\n", int(limit)+1-len(text))), 0o644)
	case "device":
		err = os.Symlink("/dev/zero", p)
	case "outside":
		far := filepath.Join(t.TempDir(), "far")
		if err = os.WriteFile(far, []byte(text), 0o644); err == nil {
			err = os.Symlink(far, p)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

var plantedKinds = []string{"fifo", "dir", "big", "device", "outside"}

// T301 (L133): the gitdir file a `.git` file names, made a FIFO, held
// ReadRepo (and so the guard hook and `jhon sandbox run`) forever. Each
// kind a sandboxed command can leave there is read without blocking, and
// proves no common dir: the folder stays the top, as for a `.git` file
// nothing points back at. A link to a file outside is followed, as git
// follows it, and still proves nothing unless that file points back.
func TestReadRepoNeverWaitsOnTheGitdirFileAWorktreeNames(t *testing.T) {
	for _, kind := range plantedKinds {
		dir := t.TempDir()
		admin := filepath.Join(dir, "main", ".git", "worktrees", "w")
		wt := filepath.Join(dir, "w")
		if err := os.MkdirAll(wt, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+admin+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		plant(t, filepath.Join(admin, "gitdir"), kind, gitPathLimit, filepath.Join(wt, ".git"))
		var r Repo
		within(t, kind, func() { r = ReadRepo(wt) })
		want := Repo{Top: Realish(wt)}
		if kind == "outside" {
			// The link is followed, as git follows it, and its file
			// points back at wt/.git.
			want.Common = Realish(filepath.Join(dir, "main", ".git"))
		}
		if r != want {
			t.Errorf("%s: ReadRepo = %+v; want %+v", kind, r, want)
		}
	}
}

// The `.git` file itself and a git folder's commondir file, of each kind:
// read without blocking; a commondir that cannot be read is the folder's
// own common dir, a `.git` file that cannot be read proves no repository.
func TestReadRepoNeverWaitsOnACommondirFile(t *testing.T) {
	for _, kind := range []string{"fifo", "dir", "big", "device"} {
		dir := t.TempDir()
		git(t, dir, "init", "-q")
		plant(t, filepath.Join(dir, ".git", "commondir"), kind, gitPathLimit, "")
		var r Repo
		within(t, kind, func() { r = ReadRepo(dir) })
		if want := (Repo{Top: Realish(dir), Common: Realish(filepath.Join(dir, ".git"))}); r != want {
			t.Errorf("%s commondir: ReadRepo = %+v; want %+v", kind, r, want)
		}
	}
}

// Worktrees never waits on an admin folder's gitdir file, and lists no
// worktree it cannot prove.
func TestWorktreesNeverWaitOnAGitdirFile(t *testing.T) {
	for _, kind := range []string{"fifo", "dir", "big", "device"} {
		dir := t.TempDir()
		git(t, dir, "init", "-q")
		plant(t, filepath.Join(dir, ".git", "worktrees", "w", "gitdir"), kind, gitPathLimit, "")
		var got []string
		within(t, kind, func() { got = ReadRepo(dir).Worktrees() })
		if len(got) != 0 {
			t.Errorf("%s: Worktrees = %v; want none", kind, got)
		}
	}
}

// The LDD config of each kind is not read, without blocking, with an
// error naming the file; every reader takes it as absent. A link is not
// followed: the hooks, outside the sandbox, would read for the session a
// file the sandbox hides.
func TestReadLddConfigReadsOnlyARegularFileOfTheProject(t *testing.T) {
	for _, kind := range plantedKinds {
		dir := t.TempDir()
		file := LddConfigFile(dir)
		plant(t, file, kind, LddConfigLimit, "context: |\n  secret\n")
		var text string
		var err error
		within(t, kind, func() { text, err = ReadLddConfig(dir) })
		var e *boundedfile.Error
		if !errors.As(err, &e) || e.Path != file || text != "" {
			t.Errorf("%s: ReadLddConfig = %q, %v; want an error naming %s", kind, text, err, file)
		}
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(LddConfigFile(dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LddConfigFile(dir), []byte("schema: spec-driven\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, err := ReadLddConfig(dir); err != nil || text != "schema: spec-driven\n" {
		t.Errorf("a regular config: %q, %v", text, err)
	}
}

// git waits forever on a FIFO as the repository's HEAD; ReadGit kills it
// past ReadGitTime and reads as git failing.
func TestReadGitNeverWaitsPastItsBound(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "x")
	if err := os.Rename(filepath.Join(dir, ".git", "HEAD"), filepath.Join(dir, "HEAD.real")); err != nil {
		t.Fatal(err)
	}
	plant(t, filepath.Join(dir, ".git", "HEAD"), "fifo", 0, "")
	saved := ReadGitTime
	ReadGitTime = 300 * time.Millisecond
	t.Cleanup(func() { ReadGitTime = saved })
	var ok bool
	start := time.Now()
	within(t, "ReadGit", func() { _, ok = ReadGit(dir, "rev-parse", "--show-toplevel") })
	if ok || time.Since(start) > 3*time.Second {
		t.Errorf("ReadGit on a FIFO HEAD: ok %v after %v; want a failure soon after %v", ok, time.Since(start), ReadGitTime)
	}
	if got := Root(dir); got != "" {
		t.Errorf("Root = %q; want no project", got)
	}
}

// PlantedFiles names each FIFO, socket or device where git and the guards
// read a file of the repository, and nothing in a clean one.
func TestPlantedFilesNamesWhatGitWouldWaitOn(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	if got := PlantedFiles(dir); len(got) != 0 {
		t.Fatalf("a clean repository: %v", got)
	}
	plant(t, filepath.Join(dir, ".git", "refs", "heads", "x"), "fifo", 0, "")
	plant(t, filepath.Join(dir, ".git", "config.inc"), "device", 0, "")
	plant(t, LddConfigFile(dir), "fifo", 0, "")
	plant(t, filepath.Join(dir, ".git", "objects", "planted"), "fifo", 0, "")
	got := PlantedFiles(filepath.Join(dir))
	want := []string{LddConfigFile(Realish(dir)), filepath.Join(Realish(dir), ".git", "config.inc"), filepath.Join(Realish(dir), ".git", "refs", "heads", "x")}
	if strings.Join(got, "\n") != strings.Join(sorted(want), "\n") {
		t.Errorf("PlantedFiles = %v; want %v", got, sorted(want))
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
