// T272 (S5, D3): the merge check holds what the commit and the PR only
// note. `jhon deliver check <change> --action merge` is not ready without
// the change's RED before GREEN, and under `delivery: change` without a
// passing run on record of each slice commit's tree, made at any time: a
// slice committed untested is repaired by running the change's tests on that
// commit in a worktree of its own, no history rewritten, and the reason
// names those commands. A slice whose commit holds nothing the default
// branch did not (delivered by another PR) owes no run.

package deliver

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// sliceBranch is a project under `delivery: change` on branch feat, its
// change c1 planned in two slices.
func sliceBranch(t *testing.T) (root, config string) {
	t.Helper()
	root = lddtest.Workspace(t, "a", "true", "b", "true", "c", "true", "d", "true")
	config = filepath.Join(root, "openspec", "config.yaml")
	b := support.Read(t, config)
	support.Write(t, root, map[string]string{"openspec/config.yaml": b + "delivery: change\n",
		"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [ ] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"})
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	return root, config
}

// run records a run of c1 with the test command set to cmd, wanting exit.
func runWith(t *testing.T, root, config, cmd string, want int) {
	t.Helper()
	b := support.Read(t, config)
	if cmd != "true" {
		support.Write(t, root, map[string]string{"openspec/config.yaml": strings.Replace(b, "  a: true\n", "  a: "+cmd+"\n", 1)})
	}
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, want, "jhon executions run c1 with "+cmd)
	if cmd != "true" {
		support.Write(t, root, map[string]string{"openspec/config.yaml": b})
		// The index learns the file is as committed again.
		support.Git(t, root, "update-index", "-q", "--refresh")
	}
}

func TestMergeCheckHoldsEachSliceCommitsTree(t *testing.T) {
	t.Parallel()
	root, config := sliceBranch(t)
	base := strings.TrimSpace(support.Git(t, root, "rev-parse", "main"))
	// Slice 1 committed with no run of its tree, as a note now lets it.
	support.Write(t, root, map[string]string{"a/one.go": "package a\n", "a/one_test.go": "package a\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"})
	slice1 := lddtest.GitCommit(t, root, "slice 1")
	// Slice 2 with its RED before GREEN, the record committed with it.
	support.Write(t, root, map[string]string{"a/two.go": "package a\n", "a/two_test.go": "package a\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [x] 2.1 b\n"})
	runWith(t, root, config, `"false"`, 1)
	runWith(t, root, config, `true`, 0)
	lddtest.GitCommit(t, root, "slice 2")

	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "slice 1's tree was never tested")
	wt := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-worktrees", "c1-"+slice1[:7])
	want := "Slice 1: a of c1, committed at " + slice1[:12] + ", has no passing run of its tree on record (a run that passed, complete and undisturbed, not a unit's, on that tree: its record committed then or later, or kept in a worktree of it). Run the change's tests on that commit, with no history rewritten:\n" +
		"  git worktree add --detach " + wt + " " + slice1 + "\n" +
		"  cd " + wt + " && jhon executions run c1 --affected " + base + "\n" +
		"Keep that worktree until `jhon deliver check c1 --action merge` is ready, then remove it: `git worktree remove " + wt + "`. If those tests fail on that tree, the slice is the owner's to decide: tell the owner, and never rewrite the branch for it."
	if !strings.Contains(r.Stdout, want) {
		t.Errorf("the reason names the repair:\n got %s\nwant %s", r.Stdout, want)
	}
	lddtest.NoMatch(t, r.Stdout, `Slice 2: b of c1, committed`, "slice 2's tree is tested")

	// The repair: the change's tests on that commit, in a worktree of its own.
	support.Git(t, root, "worktree", "add", "-q", "--detach", wt, slice1)
	lddtest.Equal(t, lddtest.JhonGit(t, wt, "executions", "run", "c1", "--affected", base).Code, 0, "the repair run")
	r = lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 0, "every slice commit's tree tested: "+r.Stdout)
	// The branch kept its commits: nothing was rewritten.
	lddtest.Equal(t, strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD~1")), slice1, "no history rewritten")
}

// The record committed after the commit it tests counts, and a slice whose
// commit holds, but for the change's folder, the default branch's tree owes
// no run (condition 6).
func TestMergeCheckSliceRecordLaterAndSliceDeliveredElsewhere(t *testing.T) {
	t.Parallel()
	root, config := sliceBranch(t)
	// Slice 1 was delivered by another PR: only its box is checked here.
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"})
	lddtest.GitCommit(t, root, "slice 1 delivered in another PR")
	runWith(t, root, config, `"false"`, 1)
	// Slice 2 committed first, its passing run and record committed after.
	support.Write(t, root, map[string]string{"a/two.go": "package a\n", "a/two_test.go": "package a\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [x] 2.1 b\n"})
	lddtest.GitCommit(t, root, "slice 2")
	runWith(t, root, config, `true`, 0)
	lddtest.GitCommit(t, root, "slice 2's record")
	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 0, "a record committed later, and a slice delivered elsewhere: "+r.Stdout)
}

// The merge check holds the RED before GREEN a PR only notes.
func TestMergeCheckHoldsRedBeforeGreen(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "true", "b", "true", "c", "true", "d", "true")
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	lddtest.GitCommit(t, root, "base")
	support.Git(t, root, "checkout", "-q", "-b", "c1")
	support.Write(t, root, map[string]string{"a/one.go": "package a\n", "a/one_test.go": "package a\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, 0, "a GREEN with no RED")
	lddtest.GitCommit(t, root, "c1")
	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "no RED before GREEN")
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta("this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always)"), "the reason")
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta("Keep the work as it is: never undo, restore or stash code to redo a step"), "the reason keeps the work")
	if _, err := os.Stat(filepath.Join(root, ".git", "jhon", "changes", "c1", "delivery.json")); err == nil {
		t.Errorf("a check that is not ready records nothing")
	}
}
