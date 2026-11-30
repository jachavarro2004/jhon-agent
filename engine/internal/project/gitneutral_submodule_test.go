package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// T293 B4 (odd/tasks/phase2-guards.md L124): a submodule is a git of its
// own, whose filter drivers gitFilters never reads (it empties the outer
// repository's). Jhon's own status and diff, run outside the sandbox, do not
// look into a submodule's work tree, so a clean filter a sandboxed command
// planted in the submodule's configuration never runs; the outer
// repository's own changes are still listed.
func TestJhonsOwnGitRunsNoProgramASubmoduleNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skipped: the planted program is a shell script")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("skipped: no git")
	}
	base := t.TempDir()
	repo, ran := filepath.Join(base, "r"), filepath.Join(base, "ran")
	sub := filepath.Join(repo, "sub")
	plant := filepath.Join(base, "clean.sh")
	if err := os.WriteFile(plant, []byte("#!/bin/sh\necho ran >> '"+ran+"'\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var clean []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			clean = append(clean, kv)
		}
	}
	clean = append(clean, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	git := func(dir string, args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		c.Env = clean
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "init", "-q", "-b", "main")
	write(filepath.Join(repo, "a.txt"), "a\n")
	git(sub, "init", "-q", "-b", "main")
	write(filepath.Join(sub, "s.txt"), "s\n")
	git(sub, "add", ".")
	git(sub, "commit", "-q", "-m", "s")
	git(repo, "add", "a.txt", "sub")
	git(repo, "commit", "-q", "-m", "one")
	git(sub, "config", "filter.planted.clean", plant)
	git(repo, "config", "submodule.sub.ignore", "none")
	write(filepath.Join(sub, ".gitattributes"), "* filter=planted\n")
	write(filepath.Join(sub, "s.txt"), "t\n")
	write(filepath.Join(repo, "a.txt"), "b\n")
	for i, args := range [][]string{{"status", "--porcelain"}, {"diff", "--stat"}, {"diff", "HEAD"}} {
		stamp := time.Date(2001, 1, i+1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(sub, "s.txt"), stamp, stamp); err != nil {
			t.Fatal(err)
		}
		out, err := ReadGitCmd(repo, args...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Fatalf("git %v ran the submodule's planted clean filter", args)
		}
		if args[0] == "status" && !strings.Contains(string(out), "a.txt") {
			t.Errorf("git status no longer lists the outer repository's own change: %q", out)
		}
	}
	if env := GitReadEnv(); !strings.Contains(strings.Join(env, "\n"), "diff.ignoreSubmodules") {
		t.Error("GitReadEnv carries no diff.ignoreSubmodules")
	}
}
