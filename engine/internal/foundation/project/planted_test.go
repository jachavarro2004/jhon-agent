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

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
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

// L149 B1: PlantedFiles follows the repository config's includes (through
// an include of an include, an includeIf whatever its condition, a loop of
// includes ending) and the files core.excludesFile names, and looks at the work tree's top-level .gitignore,
// .gitattributes, .gitmodules and .mailmap and the git folder's
// objects/info, without running git.
func TestPlantedFilesFollowsIncludesAndTheWorkTreesGitFiles(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	appendTo := func(p, text string) {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(dir, ".git", "config")
	appendTo(config, "[include]\n\tpath = one.inc ; a comment\n[includeIf \"gitdir:/nowhere/\"]\n\tpath = \"../if.fifo\"\n")
	appendTo(filepath.Join(dir, ".git", "one.inc"), "[include]\n\tpath = two.inc\n\tpath = one.inc\n")
	appendTo(filepath.Join(dir, ".git", "two.inc"), "[core]\n\tx = 1\n\texcludesFile = "+filepath.Join(dir, "ex.fifo")+"\n[include]\n\tpath = deep.fifo\n")
	for _, p := range []string{filepath.Join(dir, ".git", "deep.fifo"), filepath.Join(dir, "if.fifo"), filepath.Join(dir, "ex.fifo"), filepath.Join(dir, ".gitignore"), filepath.Join(dir, ".gitattributes"), filepath.Join(dir, ".gitmodules"), filepath.Join(dir, ".mailmap"), filepath.Join(dir, ".git", "objects", "info", "alternates")} {
		plant(t, p, "fifo", 0, "")
	}
	var got []string
	within(t, "PlantedFiles", func() { got = PlantedFiles(dir) })
	real := Realish(dir)
	want := sorted([]string{
		filepath.Join(real, ".git", "deep.fifo"), filepath.Join(real, ".git", "objects", "info", "alternates"),
		filepath.Join(real, ".gitattributes"), filepath.Join(real, ".gitignore"), filepath.Join(real, ".gitmodules"),
		filepath.Join(real, ".mailmap"), filepath.Join(real, "ex.fifo"), filepath.Join(real, "if.fifo"),
	})
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("PlantedFiles =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// L149 B1: a git read on a planted FIFO is stopped at its deadline with its
// whole process group, recorded as stalled, and leaves no git running.
func TestAGitReadIsStoppedWithItsGroupAndRecorded(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "x")
	if err := os.Rename(filepath.Join(dir, ".git", "HEAD"), filepath.Join(dir, "HEAD.real")); err != nil {
		t.Fatal(err)
	}
	plant(t, filepath.Join(dir, ".git", "HEAD"), "fifo", 0, "")
	t.Setenv(GitReadTimeEnv, "300")
	before := len(GitStalls())
	cmd := ReadGitCmd(dir, "log", "-1")
	start := time.Now()
	var err error
	within(t, "git log", func() { _, err = cmd.Output() })
	if err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("git log on a FIFO HEAD: %v after %v; want a failure soon after 300ms", err, time.Since(start))
	}
	// The filters' probe that builds the command (a git config) stalls first.
	stalls := GitStalls()[before:]
	if len(stalls) == 0 || stalls[len(stalls)-1] != "git log --no-ext-diff --no-textconv -1 (in "+dir+") did not answer in 300ms" {
		t.Errorf("stalls %q", stalls)
	}
	if err := syscall.Kill(cmd.Process.Pid, 0); err == nil {
		t.Errorf("git %d is still running", cmd.Process.Pid)
	}
}

// T293's arguments hold on every git of Jhon's, bounded or not: a status or
// a diff with --ignore-submodules=dirty, a diff, log or show with no
// external diff or textconv.
func TestEveryGitOfJhonsKeepsTheReadArguments(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		cmd  []string
		want string
	}{
		{ReadGitCmd(dir, "status", "--porcelain").Args, "status --ignore-submodules=dirty --porcelain"},
		{GitCmd(dir, "status", "--porcelain").Args, "status --ignore-submodules=dirty --porcelain"},
		{ReadGitCmd(dir, "diff", "x").Args, "diff --ignore-submodules=dirty --no-ext-diff --no-textconv x"},
		{GitCmd(dir, "show", "HEAD:go.mod").Args, "show --no-ext-diff --no-textconv HEAD:go.mod"},
	} {
		if got := strings.Join(c.cmd[3:], " "); got != c.want {
			t.Errorf("%v; want %q", c.cmd, c.want)
		}
	}
}

// EndGitReads ends a git of this process still waiting on a FIFO, before
// its deadline, as a jhon invocation ends (none outlives it).
func TestEndGitReadsEndsAGitStillWaiting(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "x")
	if err := os.Rename(filepath.Join(dir, ".git", "HEAD"), filepath.Join(dir, "HEAD.real")); err != nil {
		t.Fatal(err)
	}
	plant(t, filepath.Join(dir, ".git", "HEAD"), "fifo", 0, "")
	cmd := gitWithin(time.Minute, []string{"PATH=" + os.Getenv("PATH")}, dir, "rev-parse", "HEAD")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	time.Sleep(200 * time.Millisecond)
	EndGitReads()
	within(t, "the git EndGitReads ends", func() { _ = cmd.Wait() })
	if cmd.ProcessState == nil || cmd.ProcessState.Success() {
		t.Errorf("git: %v; want it killed", cmd.ProcessState)
	}
}
