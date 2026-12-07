package vcs

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// slowDiffGit puts a git on PATH whose diff writes two paths and then
// waits 30 s before it ends, as a diff whose rest is still being written;
// every other git is the real one.
func slowDiffGit(t *testing.T) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not on PATH")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" diff \"*) printf 'p1\\np2\\n'; exec sleep 30;; esac\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestTreeDiffEachHandsEveryPathInTreeDiffsOrder(t *testing.T) {
	root := repo(t, true)
	empty := CandidateOf(root, nil).Tree
	for _, p := range []string{"b.txt", "a.txt", "d/c.txt", "d/a.txt"} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(p), 0o644)
	}
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "files")
	want, ok := TreeDiff(root, empty, "HEAD^{tree}")
	if !ok || len(want) != 4 {
		t.Fatalf("TreeDiff = %q, %v", want, ok)
	}
	var got []string
	if !TreeDiffEach(root, empty, "HEAD^{tree}", func(p string) bool { got = append(got, p); return true }) {
		t.Error("TreeDiffEach failed on two trees that resolve")
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("paths = %q; want TreeDiff's %q", got, want)
	}
}

func TestTreeDiffEachFailsWhenATreeDoesNotResolve(t *testing.T) {
	root := repo(t, true)
	empty := CandidateOf(root, nil).Tree
	called := 0
	if TreeDiffEach(root, empty, "nope", func(string) bool { called++; return true }) {
		t.Error("TreeDiffEach of a tree that does not resolve succeeded")
	}
	if called != 0 {
		t.Errorf("%d paths handed for a diff git could not write; want none", called)
	}
}

// Stopping at a path ends git at once: the rest of the diff is neither
// read nor waited for, and the stop is no stall and no failure.
func TestTreeDiffEachStopsAtThePathThatSaysSoAndEndsGit(t *testing.T) {
	root := repo(t, true)
	slowDiffGit(t)
	stalls := len(project.GitStalls())
	var got []string
	start := time.Now()
	ok := TreeDiffEach(root, "a", "b", func(p string) bool { got = append(got, p); return false })
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %v; want git ended at the first path, not waited for", took)
	}
	if !ok {
		t.Error("ok = false; want true: stopping at a path is no failure")
	}
	if !reflect.DeepEqual(got, []string{"p1"}) {
		t.Errorf("paths handed = %q; want only the first", got)
	}
	if n := len(project.GitStalls()); n != stalls {
		t.Errorf("%d stalls recorded; want %d: an ended git is no stall", n, stalls)
	}
}

// A git cut at its deadline mid-read is a failure, and its stall is
// recorded as for any read.
func TestTreeDiffEachFailsWhenGitIsCutAtItsDeadline(t *testing.T) {
	root := repo(t, true)
	slowDiffGit(t)
	t.Setenv(project.GitReadTimeEnv, "300")
	stalls := len(project.GitStalls())
	var got []string
	if TreeDiffEach(root, "a", "b", func(p string) bool { got = append(got, p); return true }) {
		t.Error("ok = true for a git cut at its deadline")
	}
	if !reflect.DeepEqual(got, []string{"p1", "p2"}) {
		t.Errorf("paths handed = %q; want the two written before the cut", got)
	}
	after := project.GitStalls()
	if len(after) != stalls+1 || !strings.Contains(after[len(after)-1], "diff") {
		t.Errorf("stalls = %q; want the diff's recorded", after[stalls:])
	}
}
