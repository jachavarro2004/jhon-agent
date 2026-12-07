package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// No installed hook or PR is run. The two commits only give the refusal
// renderers a known branch and commit in a disposable repository.
func mergeMessageRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	tree := git("mktree")
	base := git("commit-tree", tree, "-m", "base")
	head := git("commit-tree", tree, "-p", base, "-m", "documentation")
	git("update-ref", "refs/heads/main", base)
	git("update-ref", "refs/heads/topic/docs", head)
	return root, head
}

const missingChangeLead = "Branch topic/docs has no open change on record. If this branch carries implementation work, open its change before requesting a merge check. Otherwise this merge is the owner's: tell the owner the "

func TestHostMergeRefusalDoesNotSuggestCheckingAnInventedChange(t *testing.T) {
	root, head := mergeMessageRepo(t)
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
	why := "no ready merge check of " + head[:12] + " is on record"
	// Run the renderer from main. Only the local docs head is a source candidate;
	// the tracking ref for the same branch is not a second local head.
	linked := filepath.Join(t.TempDir(), "docs")
	if out, err := exec.Command("git", "-C", root, "worktree", "add", "-q", linked, "topic/docs").CombinedOutput(); err != nil {
		t.Fatalf("worktree: %s: %v", out, err)
	}
	if out, err := exec.Command("git", "-C", root, "update-ref", "refs/remotes/origin/topic/docs", head).CombinedOutput(); err != nil {
		t.Fatalf("tracking ref: %s: %v", out, err)
	}
	args := []string{"pr", "merge", "8", "--rebase", "--delete-branch", "--match-head-commit", head}
	m, ok := ghMergeOf(args)
	if !ok || !m.named || m.sha != head {
		t.Fatalf("unexpected parsed input: %+v", m)
	}
	got := walk.ghRefusal(m, "gh "+strings.Join(args, " "), root, why)
	if !strings.HasSuffix(got, missingChangeLead+"pull request is ready for them to merge.") || strings.Contains(got, "jhon deliver check") || !strings.Contains(got, why) {
		t.Fatalf("unexpected refusal: %q", got)
	}
}

func TestArchivedChangeIsNotAnOpenChangeOnRecord(t *testing.T) {
	root, _ := mergeMessageRepo(t)
	// The archive keeps this change's history, but the branch has no open change.
	archived := filepath.Join(root, "openspec", "changes", "archive", "2026-12-01-topic-docs")
	if err := os.MkdirAll(archived, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archived, "tasks.md"), []byte("- [x] Documentation\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got, want := missingBranchChangeAdvice(root, "topic/docs", true), missingChangeLead+"pull request is ready for them to merge."; got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestChangeExistenceThatCannotBeReadKeepsThePreviousAdvice(t *testing.T) {
	root, _ := mergeMessageRepo(t)
	// An active-layout parent which is not a directory is not proof of no change.
	if err := os.WriteFile(filepath.Join(root, "openspec"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, location := range []string{root, t.TempDir()} {
		if got := missingBranchChangeAdvice(location, "topic/docs", true); got != "" {
			t.Fatalf("inconclusive lookup produced %q", got)
		}
	}
}

func TestHostMergeAdviceSeesTheChangeInTheSourceWorktree(t *testing.T) {
	root, head := mergeMessageRepo(t)
	source := filepath.Join(t.TempDir(), "docs")
	if out, err := exec.Command("git", "-C", root, "worktree", "add", "-q", source, "topic/docs").CombinedOutput(); err != nil {
		t.Fatalf("worktree: %s: %v", out, err)
	}
	if err := os.MkdirAll(filepath.Join(source, "openspec", "changes", "topic-docs"), 0755); err != nil {
		t.Fatal(err)
	}
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
	why := "no ready merge check of " + head[:12] + " is on record"
	got := walk.ghRefusal(ghMerge{pr: "8", named: true, sha: head}, "host merge", root, why)
	want := "`host merge` merges a pull request into the default branch main on its host, and " + why + " (the merge gate holds the commit it merges to a ready merge check). Run, in order:\n1. `jhon deliver check topic-docs --action merge` in the worktree of topic/docs, on its own line, and fix what it reports\n2. `gh pr merge --match-head-commit " + head + "`"
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestNativeMergeRefusalsDoNotSuggestCheckingAnInventedChange(t *testing.T) {
	root, head := mergeMessageRepo(t)
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
	for _, tc := range []struct {
		name string
		read func() string
	}{
		{"native reference update", func() string { return gateUpdate(root, "main", head, nil) }},
		{"plain merge", func() string { return walk.judge(root, "merge", "main", "topic/docs", root, moveHeld) }},
		{"push", func() string { return walk.judgePushed(root, "push", "main", "topic/docs") }},
		{"rebase", func() string { return walk.judgeRebase(root, "rebase", "main", "topic/docs", true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.read()
			if !strings.HasSuffix(got, missingChangeLead+"branch is ready for them to merge.") || strings.Contains(got, "jhon deliver check") || !strings.Contains(got, head[:12]) {
				t.Fatalf("unexpected refusal: %q", got)
			}
		})
	}
}

func TestMergeRefusalKeepsExistingNativeInstructionWhenChangeIsKnown(t *testing.T) {
	for _, path := range []string{"openspec/changes/topic-docs", "ldd/changes/topic-docs", ".git/jhon/changes/topic-docs"} {
		t.Run(path, func(t *testing.T) {
			root, head := mergeMessageRepo(t)
			if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(path)), 0755); err != nil {
				t.Fatal(err)
			}
			want := "this moves the default branch main to " + head[:12] + ", and no ready merge check of that commit is on record: run `jhon deliver check topic-docs --action merge` on its own line, fix what it reports, then merge."
			if got := gateUpdate(root, "main", head, nil); got != want {
				t.Fatalf("want %q, got %q", want, got)
			}
		})
	}
}
