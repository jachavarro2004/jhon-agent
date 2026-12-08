package ldd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

// T272 (D3, data reach (c)): the run records its real-database reach, and
// the merge check judges a data-access slice from the record of the run that
// tested its tree, as the commit-time check judged it from pytest-testmon's
// file: whatever the commit's check refused, the merge check refuses for
// that slice; a record with no reach is repaired by a run on that commit; a
// run that could not read the reach (no pytest-testmon record) is not
// refused for it, as the commit was not.
func TestMergeCheckJudgesASlicesDataReachFromItsRecord(t *testing.T) {
	committed := func(t *testing.T, reach string) (root, commit string) {
		t.Helper()
		root = dataReachRepo(t, dataReachDeclared)
		write(t, filepath.Join(root, "app/repo/query.py"), "def page(): return [(1, 2, 3, 4)]\n")
		write(t, filepath.Join(root, "openspec/changes/c1/tasks.md"), scenarioFirst)
		ranOnTree(t, root, testmonRun)
		if reach != "" {
			rec := execution.RecordFile(root, "c1")
			bb, err := os.ReadFile(rec)
			if err != nil {
				t.Fatal(err)
			}
			b := string(bb)
			write(t, rec, strings.TrimSuffix(strings.TrimSpace(b), "}")+`, "data_reach": `+reach+"}\n")
		}
		gitT(t, root, "add", "-A")
		gitT(t, root, "commit", "-q", "-m", "slice 1")
		head, _ := riskGit(root, "rev-parse", "HEAD")
		return root, strings.TrimSpace(head)
	}
	// The commit-time reading stored: a real-database test reached the query.
	root := dataReachRepo(t, dataReachDeclared)
	testmonOf(t, root, map[string][]string{
		"app/tests/unit/test_query.py::test_compiled_sql": {"app/repo/query.py"},
		"app/tests/db/test_export.py::test_export":        {"app/repo/query.py"},
	})
	closeDataSlice(t, root, testmonRun)
	if got := DataReachOf(root, "c1"); got == nil || !got.Checked || strings.Join(got.Reached, ",") != "app/repo/query.py" {
		t.Errorf("the run's reach: %+v", got)
	}
	testmonOf(t, root, map[string][]string{"app/tests/unit/test_query.py::test_compiled_sql": {"app/repo/query.py"}})
	if got := DataReachOf(root, "c1"); got == nil || !got.Checked || len(got.Reached) != 0 {
		t.Errorf("no real-database test reached it: %+v", got)
	}

	root, _ = committed(t, `{"checked": true, "reached": ["app/repo/query.py"]}`)
	if got := UntestedSlices(root, "c1"); len(got) != 0 {
		t.Errorf("reached on record: %q", got)
	}
	root, _ = committed(t, `{"checked": false, "reached": []}`)
	if got := UntestedSlices(root, "c1"); len(got) != 0 {
		t.Errorf("as at the commit, a reach that could not be read is not refused: %q", got)
	}
	root, slice := committed(t, `{"checked": true, "reached": []}`)
	want := "Slice 1: a of c1, committed at " + slice[:12] + ", changes app/repo/query.py under a declared data-access path (executions_data_access), and no test declared as real-database (executions_database_tests) reached it in the run that tested its tree: a run of that tree cannot reach it without a new test, so it is the owner's to decide: the owner accepts it with `jhon accept data-access " + slice[:12] + " --change c1 --reason \"<why>\"` (an agent cannot), or a new test declared as real-database reaches it; never rewrite the branch for it."
	if got := UntestedSlices(root, "c1"); len(got) != 1 || got[0] != want {
		t.Errorf("not reached:\n got %q\nwant %q", got, want)
	}
	root, slice = committed(t, "")
	got := UntestedSlices(root, "c1")
	if len(got) != 1 || !strings.HasPrefix(got[0], "Slice 1: a of c1, committed at "+slice[:12]+", changes app/repo/query.py under a declared data-access path (executions_data_access), and the run that tested its tree records no real-database reach (an earlier jhon ran it). Run the change's tests on that commit, with no history rewritten:\n  git worktree add --detach ") {
		t.Errorf("no reach on record names the repair: %q", got)
	}
}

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
