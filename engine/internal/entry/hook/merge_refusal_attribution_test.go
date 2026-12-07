package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

func TestHostMergeKeepsTheOldTextForAnUnconfirmedSource(t *testing.T) {
	root, head := mergeMessageRepo(t)
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
	if out, err := exec.Command("git", "-C", root, "symbolic-ref", "HEAD", "refs/heads/topic/docs").CombinedOutput(); err != nil {
		t.Fatalf("checkout name: %s: %v", out, err)
	}
	got := walk.ghRefusal(ghMerge{pr: "8", args: []string{"8"}}, "host merge", root, "")
	want := "`host merge` merges a pull request into the default branch main on its host, and names no commit a ready merge check covers (`--match-head-commit <sha>`; the API's `sha` field): the merge gate holds the commit it merges to that check. Run, in order:\n1. `jhon deliver check topic-docs --action merge` on its own line, and fix what it reports\n2. `gh pr merge 8 --match-head-commit " + head + "`\n(" + head[:12] + " is this worktree's HEAD on topic/docs: push it first if the pull request's head is not it.)"
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func TestMergeRefusalsKeepOldAdviceWhenTwoBranchesPointToOneCommit(t *testing.T) {
	root, head := mergeMessageRepo(t)
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
	if out, err := exec.Command("git", "-C", root, "update-ref", "refs/heads/another", head).CombinedOutput(); err != nil {
		t.Fatalf("second branch: %s: %v", out, err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".git", "jhon", "changes", "topic-docs"), 0755); err != nil {
		t.Fatal(err)
	}
	why := "no ready merge check of " + head[:12] + " is on record"
	for _, tc := range []struct {
		name   string
		render func() string
	}{
		{"host", func() string {
			return walk.ghRefusal(ghMerge{pr: "8", named: true, sha: head}, "host merge", root, why)
		}},
		{"named host branch with existing change", func() string {
			return walk.ghRefusal(ghMerge{kind: ghMerges, base: "main", named: true, sha: "topic/docs"}, "host branch merge", root, why)
		}},
		{"native", func() string { return gateUpdate(root, "main", head, nil) }},
		{"push by object id", func() string { return walk.judgePushed(root, "push", "main", head) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := tc.render()
			if !strings.Contains(msg, "`jhon deliver check another --action merge`") || strings.Contains(msg, "has no open change on record") {
				t.Fatalf("legacy ambiguity wording lost: %q", msg)
			}
		})
	}
}

func TestMergeAdviceRecognizesTheLinkedCommonRecordAndCommittedSourceFolder(t *testing.T) {
	root, head := mergeMessageRepo(t)
	linked := filepath.Join(t.TempDir(), "docs")
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	git(root, "worktree", "add", "-q", linked, "topic/docs")
	common := filepath.Join(root, ".git", "jhon", "changes", "topic-docs")
	if err := os.MkdirAll(common, 0755); err != nil {
		t.Fatal(err)
	}
	if s := missingBranchChangeAdvice(linked, "topic/docs", false); s != "" {
		t.Fatalf("ignored linked checkout's common record: %s", s)
	}
	if err := os.Remove(common); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(linked, "openspec", "changes", "topic-docs")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tasks.md"), []byte("# Tasks\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(linked, "add", "openspec/changes/topic-docs/tasks.md")
	tree := git(linked, "write-tree")
	commit := git(linked, "commit-tree", tree, "-p", head, "-m", "change metadata")
	git(root, "update-ref", "refs/heads/topic/docs", commit, head)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if s := missingBranchChangeAdvice(root, "topic/docs", true); s != "" {
		t.Fatalf("ignored committed source folder: %s", s)
	}
}

func TestPinnedHostMergeKeepsPlaceholderWhenNoLocalBranchNamesTheCommit(t *testing.T) {
	root, head := mergeMessageRepo(t)
	if out, err := exec.Command("git", "-C", root, "update-ref", "-d", "refs/heads/topic/docs", head).CombinedOutput(); err != nil {
		t.Fatalf("remove fixture ref: %s: %v", out, err)
	}
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
	got := walk.ghRefusal(ghMerge{pr: "8", named: true, sha: head}, "host merge", root, missingHostCheck(head))
	if !strings.Contains(got, "`jhon deliver check <change> --action merge` in the worktree of the branch at "+head) || strings.Contains(got, "has no open change on record") {
		t.Fatalf("placeholder not retained: %q", got)
	}
}

func TestFetchedBranchKeepsCheckAdviceWhenTheChangeLivesAtTheDestination(t *testing.T) {
	root, _ := mergeMessageRepo(t)
	source, head := mergeMessageRepo(t)
	if err := os.MkdirAll(filepath.Join(root, "openspec", "changes", "topic-docs"), 0755); err != nil {
		t.Fatal(err)
	}
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}, fetchHead: map[string]*fetched{}}
	for _, form := range []string{"fetch", "merge FETCH_HEAD"} {
		var got string
		if form == "fetch" {
			got = walk.judge(root, form, "main", "topic/docs", source, moveHeld)
		} else {
			if why := walk.fetch(shellparse.Git{Sub: "fetch", Rest: []string{source, "topic/docs"}}, "fetch", root, false); why != "" {
				t.Fatal(why)
			}
			got = walk.merge(shellparse.Git{Sub: "merge", Rest: []string{"FETCH_HEAD"}}, form, root, false)
		}
		want := "`" + form + "` moves the default branch main to " + head[:12] + ", and no ready merge check of that commit is on record (a check on the same line never counts: the guard reads the line before it runs): run `jhon deliver check topic-docs --action merge` on its own line, fix what it reports, then merge."
		if got != want {
			t.Errorf("want %q, got %q", want, got)
		}
	}
}

func TestTrackingMovesKeepTheFetchRemedyEvenWithoutAnOpenChange(t *testing.T) {
	root, localHead := mergeMessageRepo(t)
	source, fetchedHead := mergeMessageRepo(t)
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
	for _, tc := range []struct{ form, dir, head string }{{"update-ref", root, localHead}, {"fetch", source, fetchedHead}} {
		got := walk.trackingMove(root, tc.form, "refs/remotes/origin/main", "topic/docs", tc.dir)
		want := "`" + tc.form + "` moves origin/main, the remote-tracking ref of the default branch main that Jhon reads a change's base from, to " + tc.head[:12] + ", and no ready merge check of that commit is on record (a check on the same line never counts: the guard reads the line before it runs): update it from the remote with `git fetch origin`, or run `jhon deliver check topic-docs --action merge` on its own line, fix what it reports, then merge."
		if got != want {
			t.Errorf("want %q, got %q", want, got)
		}
	}
}

func TestJoinedMemberKeepsNativeAndPinnedPRCheckAdvice(t *testing.T) {
	root, head := mergeMessageRepo(t)
	primary, _ := mergeMessageRepo(t)
	rel, err := filepath.Rel(primary, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(primary, "openspec", "changes", "topic-docs"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primary, "openspec", "config.yaml"), []byte("workspace:\n  lib: "+rel+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := workspace.Join(root, primary); err != nil {
		t.Fatal(err)
	}
	want := "this moves the default branch main to " + head[:12] + ", and no ready merge check of that commit is on record: run `jhon deliver check topic-docs --action merge` on its own line, fix what it reports, then merge."
	if got := gateUpdate(root, "main", head, nil); got != want {
		t.Errorf("want %q, got %q", want, got)
	}
	walk := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
	got := walk.ghRefusal(ghMerge{pr: "8", args: []string{"8"}, named: true, sha: head}, "host merge", root, missingHostCheck(head))
	want = "`host merge` merges a pull request into the default branch main on its host, and no ready merge check of " + head[:12] + " is on record (the merge gate holds the commit it merges to a ready merge check). Run, in order:\n1. `jhon deliver check topic-docs --action merge` in the worktree of topic/docs, on its own line, and fix what it reports\n2. `gh pr merge 8 --match-head-commit " + head + "`"
	if got != want {
		t.Errorf("want %q, got %q", want, got)
	}
}

func TestUnknownRemoteSourceDoesNotTakeItsLocalNamesakesAdvice(t *testing.T) {
	root, _ := mergeMessageRepo(t)
	walk := &mergeWalk{}
	why := "the source was not read"
	got := walk.unknown(root, "remote update", "main", why, "topic/docs")
	want := "`remote update` may move the default branch main, and the guard cannot read to which commit: " + why + ". Name the branch and the commit plainly: run `jhon deliver check topic-docs --action merge` on its own line, fix what it reports, then merge."
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}
