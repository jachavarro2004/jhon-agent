// T346 (S1, S5, S9; L392): what a slice or a change touched is read from
// where it left the default branch, never against the default branch as it
// stands now. A default branch that moved on, merged into the change's
// branch or not, brings none of its later files into a slice: the data
// layer's real-database run is asked only for the files the change really
// modified.

package deliver

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

const twoSliceTasks = "## Slice 1: a\n\nDelivers: CA-01\n\n- [%s] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"

// movedMainRepo is a project under `delivery: change` whose data layer
// (app/repo/, five files) needs the real-database run, its change c1 on
// branch feat cut from main and planned in two slices. Slice 1 changes
// app/service.py, and app/repo/r1.py too when own is set; its run is
// recorded with no reach (as an earlier jhon wrote it), so the merge check
// asks a run for each data-layer file it says the slice changes. Then main
// changes the five data-layer files, and the branch takes main as mode
// says: "moved" (not at all), "merged" (a merge of main) or "rebased".
// It returns the repository and slice 1's commit.
func movedMainRepo(t *testing.T, mode string, own bool) (root, slice1 string) {
	t.Helper()
	files := map[string]string{
		"app/pyproject.toml":      "[project]\nname = \"app\"\n",
		"app/service.py":          "def svc():\n    return 1\n",
		"app/tests/db/test_db.py": "def test_db():\n    pass\n",
		"openspec/config.yaml":    "delivery: change\nexecutions_data_access: [app/repo/**]\nexecutions_database_tests: [app/tests/db/*.py]\ntest_command_override:\n  app: \"true\"\n",
	}
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		files["app/repo/r"+n+".py"] = "def q():\n    return []\n\n\nX = 0\n"
	}
	root = lddtest.Tree(t, files)
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	lddtest.GitCommit(t, root, "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": strings.Replace(twoSliceTasks, "%s", " ", 1)})
	lddtest.GitCommit(t, root, "plan")

	slice := map[string]string{"app/service.py": "def svc():\n    return 2\n", "openspec/changes/c1/tasks.md": strings.Replace(twoSliceTasks, "%s", "x", 1)}
	if own {
		slice["app/repo/r1.py"] = "def q():\n    return []\n\n\nX = 1\n"
	}
	support.Write(t, root, slice)
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "main")
	lddtest.Equal(t, r.Code, 0, r.Stdout, r.Stderr)
	var rec map[string]any
	if err := json.Unmarshal([]byte(support.Read(t, filepath.Join(root, lddtest.Record))), &rec); err != nil {
		t.Fatal(err)
	}
	delete(rec, "data_reach")
	b, _ := json.Marshal(rec)
	support.Write(t, root, map[string]string{lddtest.Record: string(b) + "\n"})
	slice1 = lddtest.GitCommit(t, root, "slice 1")

	support.Git(t, root, "checkout", "-q", "main")
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		support.Write(t, root, map[string]string{"app/repo/r" + n + ".py": "def q():\n    return [" + n + "]\n\n\nX = 0\n"})
	}
	lddtest.GitCommit(t, root, "main: the data layer moves on")
	support.Git(t, root, "checkout", "-q", "feat")
	switch mode {
	case "merged":
		support.Git(t, root, "merge", "-q", "--no-edit", "main")
	case "rebased":
		support.Git(t, root, "rebase", "-q", "main")
		slice1 = strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	}
	return root, slice1
}

// dataLayerReasons are the lines of the merge check of c1 that ask the
// real-database reach of a data-layer file.
func dataLayerReasons(t *testing.T, root string) []string {
	t.Helper()
	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, r.Stdout, r.Stderr)
	var out []string
	for _, l := range strings.Split(r.Stdout, "\n") {
		if strings.Contains(l, "under a declared data-access path") {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}

// statusDataNotes are `jhon status c1`'s notes on a data-layer file.
func statusDataNotes(t *testing.T, root string) []string {
	t.Helper()
	r := lddtest.JhonGit(t, root, "status", "c1")
	lddtest.Equal(t, r.Code, 0, r.Stdout, r.Stderr)
	var out []string
	for _, l := range strings.Split(r.Stdout, "\n") {
		if strings.Contains(l, "under a declared data-access path") {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}

// slice1Reach is the merge check's reason for slice 1 when it changes files.
func slice1Reach(slice1, files string) string {
	return "- Slice 1: a of c1, committed at " + slice1[:12] + ", changes " + files + " under a declared data-access path (executions_data_access), and the run that tested its tree records no real-database reach (an earlier jhon ran it). Run the change's tests on that commit, with no history rewritten:"
}

// uncheckedNote is status's note on the slice in progress's data-layer files.
func uncheckedNote(files, is, it string) string {
	return "- " + files + " " + is + " under a declared data-access path (executions_data_access), and whether a test declared as real-database (executions_database_tests) reached " + it + " in the recorded run could not be checked for lack of a pytest-testmon record of its tests; a slice commit is not refused for it"
}

// The report: main moved on with five data-layer files the change never
// touched. Neither the merge check nor status says the slice changed them,
// whether the branch merged main, rebased onto it or neither.
func TestALaterDefaultBranchBringsNoDataLayerFileIntoASlice(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"moved", "merged", "rebased"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			root, _ := movedMainRepo(t, mode, false)
			lddtest.Equal(t, dataLayerReasons(t, root), []string(nil), "the merge check")
			lddtest.Equal(t, statusDataNotes(t, root), []string(nil), "status")
			// Slice 2 in progress, still no data-layer file of its own.
			support.Write(t, root, map[string]string{"app/service.py": "def svc():\n    return 3\n"})
			lddtest.Equal(t, statusDataNotes(t, root), []string(nil), "status, slice 2 in progress")
		})
	}
}

// The requirement stays for the files the change really modified: slice 1's
// app/repo/r1.py at the merge, slice 2's app/repo/r2.py while in progress,
// whatever the default branch did since. A rebased slice 1 is a new tree
// no run tested, which the merge check says first, as before. A file both
// the change and a merged default branch modified (r1.py) changed in the
// slice the merge falls in: it is the change's, and still asked there.
func TestTheDataLayerRunIsStillAskedForTheChangesOwnFiles(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"still", "moved", "merged", "rebased"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			var root, slice1 string
			if mode == "still" {
				root, slice1 = movedMainRepo(t, "moved", true)
				// main back where slice 1 left it: its later commit dropped.
				support.Git(t, root, "branch", "-q", "-f", "main", "feat~2")
			} else {
				root, slice1 = movedMainRepo(t, mode, true)
			}
			want := []string{slice1Reach(slice1, "app/repo/r1.py")}
			if mode == "rebased" {
				want = nil
			}
			lddtest.Equal(t, dataLayerReasons(t, root), want, "the merge check")
			committed, inProgress := []string(nil), []string{uncheckedNote("app/repo/r2.py", "is", "it")}
			if mode == "merged" {
				committed = []string{uncheckedNote("app/repo/r1.py", "is", "it")}
				inProgress = []string{uncheckedNote("app/repo/r1.py, app/repo/r2.py", "are", "them")}
			}
			lddtest.Equal(t, statusDataNotes(t, root), committed, "status, slice 1 committed")
			support.Write(t, root, map[string]string{"app/repo/r2.py": "def q():\n    return []\n\n\nX = 2\n"})
			lddtest.Equal(t, statusDataNotes(t, root), inProgress, "status, slice 2 in progress")
		})
	}
}

// A default branch Jhon cannot name (here `trunk`): the change's base is
// HEAD, as before, so no slice commit is read and nothing is asked.
func TestNoDefaultBranchKeepsTodaysSliceReading(t *testing.T) {
	t.Parallel()
	root, _ := movedMainRepo(t, "merged", true)
	support.Git(t, root, "branch", "-q", "-m", "main", "trunk")
	lddtest.Equal(t, dataLayerReasons(t, root), []string(nil), "the merge check")
	support.Write(t, root, map[string]string{"app/repo/r2.py": "def q():\n    return []\n\n\nX = 2\n"})
	lddtest.Equal(t, statusDataNotes(t, root), []string{uncheckedNote("app/repo/r2.py", "is", "it")}, "status, an uncommitted data-layer file")
}

// `jhon risk --base main` (and a review's `--base`) measures from where the
// change left main, as `jhon risk` does: main's later data-layer files are
// not the change's. A base the change descends from reads as before.
func TestRiskAgainstAMovedBaseReadsOnlyTheChange(t *testing.T) {
	t.Parallel()
	root, slice1 := movedMainRepo(t, "moved", false)
	want := "risk: high (base main)\n  high    app/service.py: code changed and no test touched (add the test; keep the code)\n  passive openspec/changes/c1/execution-record.json: change record\n  passive openspec/changes/c1/tasks.md: change record\n"
	for _, args := range [][]string{{"risk"}, {"risk", "--base", "main"}} {
		r := lddtest.JhonGit(t, root, args...)
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		lddtest.Equal(t, r.Stdout, want, args)
	}
	r := lddtest.JhonGit(t, root, "risk", "--base", slice1)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, r.Stdout, "risk: passive (base "+slice1+")\n  passive no change\n", "a base HEAD descends from")
}

// T346 verifier probes (P2, P3): the new rule never drops a file the
// change's own commits leave different from the default branch, and keeps
// today's reading when the default branch merely moved.

// closeSlice2 closes slice 2 of c1 with files written, its run recorded with
// no reach, and returns its commit.
func closeSlice2(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	files["openspec/changes/c1/tasks.md"] = strings.Replace(strings.Replace(twoSliceTasks, "%s", "x", 1), "- [ ] 2.1", "- [x] 2.1", 1)
	support.Write(t, root, files)
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "main")
	lddtest.Equal(t, r.Code, 0, r.Stdout, r.Stderr)
	var rec map[string]any
	if err := json.Unmarshal([]byte(support.Read(t, filepath.Join(root, lddtest.Record))), &rec); err != nil {
		t.Fatal(err)
	}
	delete(rec, "data_reach")
	b, _ := json.Marshal(rec)
	support.Write(t, root, map[string]string{lddtest.Record: string(b) + "\n"})
	return lddtest.GitCommit(t, root, "slice 2")
}

func slice2Reach(commit, files string) string {
	return "- Slice 2: b of c1, committed at " + commit[:12] + ", changes " + files + " under a declared data-access path (executions_data_access), and the run that tested its tree records no real-database reach (an earlier jhon ran it). Run the change's tests on that commit, with no history rewritten:"
}

// A default branch that only moved (no merge) drops nothing: slice 2 undoes
// slice 1's edit of r1.py, which main also edited, and still owes its run.
func TestAMovedMainDropsNoRevertedFile(t *testing.T) {
	t.Parallel()
	root, slice1 := movedMainRepo(t, "moved", true)
	slice2 := closeSlice2(t, root, map[string]string{"app/repo/r1.py": "def q():\n    return []\n\n\nX = 0\n"})
	lddtest.Equal(t, dataLayerReasons(t, root), []string{slice1Reach(slice1, "app/repo/r1.py"), slice2Reach(slice2, "app/repo/r1.py")}, "the merge check")
}

// A merge of main whose own commit changes r1.py beyond both parents (an
// evil merge) is the change's work: the slice it falls in owes the run.
func TestAnEvilMergeIsTheChanges(t *testing.T) {
	t.Parallel()
	root, _ := movedMainRepo(t, "moved", false)
	support.Git(t, root, "merge", "-q", "--no-commit", "--no-ff", "main")
	support.Write(t, root, map[string]string{"app/repo/r1.py": "def q():\n    return [1]\n\n\nX = 7\n"})
	lddtest.GitCommit(t, root, "merge main")
	slice2 := closeSlice2(t, root, map[string]string{"app/service.py": "def svc():\n    return 3\n"})
	lddtest.Equal(t, dataLayerReasons(t, root), []string{slice2Reach(slice2, "app/repo/r1.py")}, "the merge check")
}
