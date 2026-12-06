package ldd

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// T343 (L371, L372): MergeChecked compared the merged commit with every
// merge record on disk, one `git diff` each, until one covered it, so its
// cost grew with the number of records until the hook's watchdog refused
// every merge. A record whose head is the merged commit is now looked for
// first, with no git run; the comparison runs only when none is. The
// verdict is the same for every input.

// mergeCheckRepo is a repository with LDD's layout and two commits: base, and
// merged, which changes a file of the project's code.
func mergeCheckRepo(t *testing.T) (root, base, merged string) {
	t.Helper()
	jhonRoot(t)
	root, _ = filepath.EvalSymlinks(t.TempDir())
	gitT(t, root, "init", "-q")
	write(t, filepath.Join(root, "openspec", "config.yaml"), "schema: spec-driven\n")
	write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [ ] a\n")
	write(t, filepath.Join(root, "src", "a.py"), "X = 1\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "base")
	base = revOf(t, root, "HEAD")
	write(t, filepath.Join(root, "src", "a.py"), "X = 2\n")
	gitT(t, root, "commit", "-q", "-am", "merged")
	return root, base, revOf(t, root, "HEAD")
}

func revOf(t *testing.T, root, rev string) string {
	t.Helper()
	out, ok := gitOK(root, "rev-parse", "--verify", rev)
	if !ok {
		t.Fatalf("rev-parse %s in %s", rev, root)
	}
	return strings.TrimSpace(out)
}

// writeMergeRecord writes change's ready merge check of head where every ready
// check writes its own: under the git common dir.
func writeMergeRecord(t *testing.T, root, change, head string) {
	t.Helper()
	write(t, filepath.Join(root, ".git", "jhon", "changes", change, DeliveryFile), fmt.Sprintf(`{"action":%q,"head_commit":%q}`, Merge(), head))
}

// gitDiffCount is how many `git diff` the log holds.
func gitDiffCount(t *testing.T, log string) int {
	t.Helper()
	n := 0
	for _, c := range gitCalls(t, log) {
		if strings.Contains(" "+c+" ", " diff ") {
			n++
		}
	}
	return n
}

// The cost: 150 records of another commit, and the merged commit's own
// record last in the order the records are read: covered, with no diff.
func TestAMergeOfTheCheckedCommitRunsNoDiff(t *testing.T) {
	root, base, merged := mergeCheckRepo(t)
	for i := range 150 {
		writeMergeRecord(t, root, fmt.Sprintf("c%03d", i), base)
	}
	writeMergeRecord(t, root, "zz-checked", merged)
	if got := mergeRecords(root); len(got) != 151 || got[len(got)-1].head != merged {
		t.Fatalf("records: %d, the last %+v; want 151, the merged commit's last", len(got), got[len(got)-1])
	}
	log := countGit(t)
	if !MergeChecked(root, merged) {
		t.Fatal("MergeChecked = false; want true: a ready check of the merged commit is on record")
	}
	if n := gitDiffCount(t, log); n != 0 {
		t.Errorf("%d git diff run; want none: the merged commit's own record covers it", n)
	}
}

// PRESERVE: the verdict is today's for each case the comparison exists for.
func TestMergeCheckedVerdictsAreUnchanged(t *testing.T) {
	t.Run("no record", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		if MergeChecked(root, merged) {
			t.Error("covered with no record")
		}
	})
	t.Run("a record of another commit with another tree", func(t *testing.T) {
		root, base, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", base)
		if MergeChecked(root, merged) {
			t.Error("covered by a check of a commit whose code differs")
		}
	})
	t.Run("a record of a commit whose tree differs only in the change's folder", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", merged)
		write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [x] a\n")
		gitT(t, root, "commit", "-q", "-am", "tick the task")
		after := revOf(t, root, "HEAD")
		if !MergeChecked(root, after) {
			t.Error("not covered: the commit after the check touched only the change's own folder")
		}
	})
	t.Run("a record whose head is not a sha", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", "HEAD")
		if MergeChecked(root, merged) {
			t.Error("covered by a record naming no commit")
		}
	})
	t.Run("the exact record wins at any position", func(t *testing.T) {
		for _, name := range []string{"a-first", "c005", "zz-last"} {
			root, base, merged := mergeCheckRepo(t)
			for i := range 10 {
				writeMergeRecord(t, root, fmt.Sprintf("c%03d", i), base)
			}
			writeMergeRecord(t, root, name, merged)
			if !MergeChecked(root, merged) {
				t.Errorf("%s: not covered", name)
			}
		}
	})
	t.Run("a record whose head only shares the merged commit's first characters", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		// A well-formed sha no commit has: the merged one's first 7, then others.
		other := merged[:7] + strings.Map(func(r rune) rune {
			if r == 'f' {
				return '0'
			}
			return 'f'
		}, merged[7:])
		writeMergeRecord(t, root, "c", other)
		if MergeChecked(root, merged) {
			t.Error("covered by a record of another commit that starts the same")
		}
	})
	t.Run("not a full sha", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", merged)
		if MergeChecked(root, merged[:12]) {
			t.Error("covered for an abbreviated commit")
		}
	})
}
