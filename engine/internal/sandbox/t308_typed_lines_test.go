//go:build !windows

package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	typing "github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// T308: the sandbox's fixes name a worktree's folder (from git's list of
// worktrees) and an AWS profile (from the agent's line); typed in fish,
// bash, zsh or sh, each hands git, rm or jhon exactly those values.
func TestT308TheSandboxesFixLinesAreLiteral(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range typing.Hostile {
		w := filepath.Join(base, string(rune('a'+i)), n)
		if err := os.MkdirAll(w, 0o755); err != nil {
			t.Fatal(err)
		}
		in := Input{Worktrees: []string{w}}
		_, gone, _ := strings.Cut(in.worktreeFix(w), "in a terminal: ")
		typing.Literal(t, gone, [][]string{{"rm", "-r", w}}, typing.Options{Stubs: []string{"rm"}})
		if err := os.WriteFile(filepath.Join(w, ".git"), []byte("gitdir: x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		listed := in.worktreeFix(w)
		_, line, _ := strings.Cut(listed, "in a terminal: ")
		typing.Literal(t, line, [][]string{{"git", "worktree", "remove", w}}, typing.Options{Stubs: []string{"git"}})

		msg := ListedProblem(n, []string{"dev"})
		typing.Literal(t, typing.Cut(t, msg, "jhon settings set sandbox.deploy_profiles ", "` in their own terminal"),
			[][]string{{"jhon", "settings", "set", "sandbox.deploy_profiles", "dev," + n}}, typing.Options{Stubs: []string{"jhon"}})
	}
}

// T308 PRESERVE: for ordinary values the fixes read as before T308.
func TestT308TheSandboxesFixLinesForOrdinaryValuesAreUnchanged(t *testing.T) {
	if got, want := ListedProblem("prod", []string{"dev"}), "it uses the AWS profile prod, which sandbox.deploy_profiles does not list (it lists dev); fix: the owner runs `jhon settings set sandbox.deploy_profiles dev,prod` in their own terminal (inside the sandbox Jhon's settings are read-only)"; got != want {
		t.Errorf("ListedProblem = %q", got)
	}
	in := Input{Worktrees: []string{"/nonexistent/t308/app-worktrees/x"}}
	if got, want := in.worktreeFix("/nonexistent/t308/app-worktrees/x"), "git has already removed the rest of the worktree and its record, so git worktree remove no longer knows it: remove what is left outside the sandbox, in a terminal: rm -r /nonexistent/t308/app-worktrees/x"; got != want {
		t.Errorf("worktreeFix = %q", got)
	}
}
