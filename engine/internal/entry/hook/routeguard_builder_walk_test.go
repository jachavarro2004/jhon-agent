package hook

import (
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// P45 S5 (R3-walking-wiring): builderSlice names the worktree it reads, for
// the watchdog's refusal, only while it reads it: no worktree while the
// session root's status runs, each worktree on a branch while its status
// runs, none once builderSlice returns. A detached worktree is not read.
func TestBuilderSliceNamesTheWorktreeOnlyWhileItReadsIt(t *testing.T) {
	top := gitRepo(t, true)
	scratch, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lane, run := filepath.Join(scratch, "c1"), filepath.Join(scratch, "c1-abc")
	for _, args := range [][]string{{"worktree", "add", "-q", "-b", "feat/c1", lane}, {"worktree", "add", "-q", "--detach", run, "HEAD"}} {
		if out, err := exec.Command("git", append([]string{"-C", top}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	saved := outlineAt
	judgeWorktree("")
	t.Cleanup(func() { outlineAt = saved; judgeWorktree("") })
	type read struct{ root, marker string }
	var reads []read
	outlineAt = func(root, _ string) (string, string, bool) {
		w, _ := walking.Load().(string)
		reads = append(reads, read{root, w})
		return "", "", false
	}
	builderSlice(top, "Apply Slice 1 of c1.")
	if want := []read{{top, ""}, {lane, lane}}; !slices.Equal(reads, want) {
		t.Errorf("statuses read (root, worktree named): %v; want %v", reads, want)
	}
	if w, _ := walking.Load().(string); w != "" {
		t.Errorf("after builderSlice the worktree named is %q; want none", w)
	}
}
