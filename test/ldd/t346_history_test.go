// T346 verifier probes (P2, P3): the new rule never drops a file the
// change's own commits leave different from the default branch, and keeps
// today's reading when the default branch merely moved.

package ldd

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t346Close closes slice 2 of c1 with files written, its run recorded with
// no reach, and returns its commit.
func t346Close(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	files["openspec/changes/c1/tasks.md"] = strings.Replace(strings.Replace(t346Tasks, "%s", "x", 1), "- [ ] 2.1", "- [x] 2.1", 1)
	support.Write(t, root, files)
	r := jhonGit(t, root, "executions", "run", "c1", "--affected", "main")
	equal(t, r.Code, 0, r.Stdout, r.Stderr)
	var rec map[string]any
	if err := json.Unmarshal([]byte(support.Read(t, filepath.Join(root, record))), &rec); err != nil {
		t.Fatal(err)
	}
	delete(rec, "data_reach")
	b, _ := json.Marshal(rec)
	support.Write(t, root, map[string]string{record: string(b) + "\n"})
	return gitCommit(t, root, "slice 2")
}

func t346Slice2Reach(commit, files string) string {
	return "- Slice 2: b of c1, committed at " + commit[:12] + ", changes " + files + " under a declared data-access path (executions_data_access), and the run that tested its tree records no real-database reach (an earlier jhon ran it). Run the change's tests on that commit, with no history rewritten:"
}

// A default branch that only moved (no merge) drops nothing: slice 2 undoes
// slice 1's edit of r1.py, which main also edited, and still owes its run.
func TestT346AMovedMainDropsNoRevertedFile(t *testing.T) {
	t.Parallel()
	root, slice1 := t346Repo(t, "moved", true)
	slice2 := t346Close(t, root, map[string]string{"app/repo/r1.py": "def q():\n    return []\n\n\nX = 0\n"})
	equal(t, dataLayerReasons(t, root), []string{t346Reach(slice1, "app/repo/r1.py"), t346Slice2Reach(slice2, "app/repo/r1.py")}, "the merge check")
}

// A merge of main whose own commit changes r1.py beyond both parents (an
// evil merge) is the change's work: the slice it falls in owes the run.
func TestT346AnEvilMergeIsTheChanges(t *testing.T) {
	t.Parallel()
	root, _ := t346Repo(t, "moved", false)
	support.Git(t, root, "merge", "-q", "--no-commit", "--no-ff", "main")
	support.Write(t, root, map[string]string{"app/repo/r1.py": "def q():\n    return [1]\n\n\nX = 7\n"})
	gitCommit(t, root, "merge main")
	slice2 := t346Close(t, root, map[string]string{"app/service.py": "def svc():\n    return 3\n"})
	equal(t, dataLayerReasons(t, root), []string{t346Slice2Reach(slice2, "app/repo/r1.py")}, "the merge check")
}
