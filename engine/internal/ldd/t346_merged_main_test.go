package ldd

import (
	"path/filepath"
	"testing"
)

// T346 (L392): a merge of the default branch into the change's branch
// brings none of the default branch's later files into a slice. The slice
// commit before the merge is read from where the change left the default
// branch, and the slice after it from what the change itself changes.

// mergedMain is scenarioRepo whose slice 1 commit changes slice (a path
// and its content; none when empty) and checks its box, after which main
// adds b/later.go (ten lines) and the feature branch merges main.
func mergedMain(t *testing.T, slice ...string) string {
	t.Helper()
	root := scenarioRepo(t)
	if len(slice) == 2 {
		write(t, filepath.Join(root, slice[0]), slice[1])
	}
	write(t, filepath.Join(root, "openspec/changes/c1/tasks.md"), scenarioFirst)
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "slice 1")
	gitT(t, root, "checkout", "-q", "main")
	write(t, filepath.Join(root, "b/later.go"), "package b\n\nvar (\n\tA = 1\n\tB = 2\n\tC = 3\n\tD = 4\n\tE = 5\n)\n\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "main moves on")
	gitT(t, root, "checkout", "-q", "feature")
	gitT(t, root, "merge", "-q", "--no-edit", "main")
	return root
}

// A slice another PR delivered, its box checked before the merge, holds
// nothing the default branch did not where the change left it: it owes no
// run, the merge after it notwithstanding.
func TestASliceBeforeAMergedMainOwesNoRunForMainsFiles(t *testing.T) {
	jhonRoot(t)
	if got := UntestedSlices(mergedMain(t), "c1"); len(got) != 0 {
		t.Errorf("main's later file made the slice owe a run: %q", got)
	}
	// A slice with code of its own still owes its run (PRESERVE).
	if got := UntestedSlices(mergedMain(t, "a/one.go", "package a\n\nvar One = 1\n"), "c1"); len(got) != 1 {
		t.Errorf("a slice with code of its own: %q", got)
	}
}

// The slice in progress after a merge of main counts only its own lines of
// code: main's ten are not its.
func TestTheSliceAfterAMergedMainCountsOnlyItsOwnLines(t *testing.T) {
	jhonRoot(t)
	root := mergedMain(t, "a/one.go", "package a\n\nvar One = 1\n")
	write(t, filepath.Join(root, "a/two.go"), "package a\n\nvar Two = 2\n")
	if s := sliceStatus(t, root).Route.Slice; s.Slice != "2" || s.Lines != 3 {
		t.Errorf("slice 2 after the merge: %+v, want 3 lines", s)
	}
}
