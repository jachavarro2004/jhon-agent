package ldd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// The one delivery verdict (T154, L1394): a commit that closes a slice
// (SliceCommitRefusal), `jhon deliver check` (checkDelivery) and a PR under
// `delivery: change` (route-guard) ask the same two questions through these
// two functions, so one tree gets one answer, in the same words: is this the
// tree the change's last run tested (TestedTree), and is every slice done
// (SlicesLeft).

// Tested is TestedTree's answer: Why is "" when the tree is the tested one;
// Full is whether only a full run clears it (the last run holds no
// execution); Paths are the paths outside the change's record that changed
// after the run.
type Tested struct {
	Why   string
	Full  bool
	Paths []string
	// Note is what a tested tree is said with: NothingSelected for a run
	// that selected no test (selectedNothing), NoTestableProject for a full
	// run that found no project with tests (noTestable), else "".
	Note string
}

// NothingSelected is the note of a tested tree whose last run selected no
// test (T278 option B): deliver check's, a slice commit's and the merge's.
const NothingSelected = "the last test run (`--affected` from the change's base) ran no test here: the change selects no project's tests, or leaves every selected project's tests to the PR's CI, so the PR's CI tests it"

// TestedTree is whether tree, the tree a delivery carries in root (the
// working tree a commit records, HEAD's tree for deliver check), is the one
// change's last run tested: a run that passed complete and undisturbed, not
// a unit's, its working tree the same at its start and its end, and no path
// outside the change's record changed since (outsideRecord).
func TestedTree(root, change, tree string) Tested {
	run, err := execution.ReadLastRun(root, change)
	if err != nil {
		run = nil
	}
	return testedTree(root, change, run, tree)
}

// WorkingTested is TestedTree of root's working tree, but for change's own
// records, read with a vcs.Reading (T268): it writes nothing into the
// repository, and an untracked tree over the reading's budget is not hashed
// but named, as the reason.
func WorkingTested(root, change string) Tested {
	run, err := execution.ReadLastRun(root, change)
	if err != nil {
		run = nil
	}
	rd, err := vcs.OpenReading(context.Background(), root)
	if err != nil {
		return testedTree(root, change, run, "")
	}
	defer rd.Close()
	tree, err := rd.WorkingTree(execution.ChangeRecordPaths(root, change))
	var large *vcs.LargeError
	if errors.As(err, &large) && run != nil {
		return Tested{Why: large.Error()}
	}
	return testedTreeBy(rd.TreeDiff, root, change, run, tree)
}

// treeDiffer is vcs.TreeDiff, or a Reading's, for the trees it wrote.
type treeDiffer func(a, b string) ([]string, bool)

func testedTree(root, change string, run *execution.LastRun, tree string) Tested {
	return testedTreeBy(func(a, b string) ([]string, bool) { return vcs.TreeDiff(root, a, b) }, root, change, run, tree)
}

func testedTreeBy(diff treeDiffer, root, change string, run *execution.LastRun, tree string) Tested {
	nothing, note := nothingToTest(root, run)
	switch {
	case run == nil:
		return Tested{Why: "the change has no recorded test run"}
	case run.Empty() && !nothing:
		return Tested{Why: "its last test run holds no execution", Full: true}
	case !run.Passed && !nothing || run.Dirty:
		return Tested{Why: "its last test run did not pass complete and undisturbed"}
	case run.Unit:
		return Tested{Why: "its last test run was a unit's (`--affected` with no base), which runs only what changed since the change's last passing run"}
	case !isSha(run.WorkingTree):
		return Tested{Why: "its last test run records no working tree"}
	case run.AfterWorkingTree != run.WorkingTree:
		// Only a run whose working tree read again at its end is the start's
		// tested one tree (T146f): a record an earlier binary wrote has none.
		return Tested{Why: "its last test run recorded no working tree at its end, or another than at its start"}
	case tree == "":
		return Tested{Why: "the working tree cannot be read"}
	}
	paths, ok := outsideRecordBy(diff, root, change, run.WorkingTree, tree)
	if !ok {
		return Tested{Why: "the tree its last test run tested is not in the repository"}
	}
	if len(paths) == 0 {
		if nothing {
			return Tested{Note: note}
		}
		return Tested{}
	}
	return Tested{Why: fmt.Sprintf("%d file(s) changed after its last test run (%s)", len(paths), strings.Join(paths[:min(5, len(paths))], ", ")), Paths: paths}
}

// selectedNothing is whether run is an `--affected <base>` run that selected
// nothing to run here (T278 option B): complete with no execution, given a
// base (affected_from, which only such a run records; its scope is
// `affected`, or `full` when every project was selected and each left to
// the PR's CI), not a unit's, and measured from the change's own base, the
// commit baseOf names in root, so it diffed all the change changes. A run
// that should have selected tests cannot be one: a base that does not
// resolve, a diff git cannot read or a selection that fails writes no
// record; a later base, a run with no base (a full run with nothing to
// run), a unit's run and a record that does not say where it measured
// from (an earlier jhon's) are not one. Nor is any run where baseOf finds
// no default branch whose merge base is not HEAD and answers HEAD itself (a
// default branch named neither main nor master with no origin/HEAD, a
// change committed on the default branch, a branch with no commit of its
// own): a run from HEAD there diffs only what is uncommitted, while the
// change's committed code may be untested. The tree it tested is judged as
// any run's. Nor is a run of a change that edits the LDD config
// (lddConfigChanged).
func selectedNothing(root string, run *execution.LastRun) bool {
	if run == nil || !run.Empty() || run.Unit || !isSha(run.AffectedFrom) {
		return false
	}
	g := gitReads(nil)
	base, label, ok := g.baseOf(root, nil)
	return ok && label != "HEAD" && base == run.AffectedFrom && !lddConfigChanged(g, root, base)
}

// lddConfigChanged is whether root's LDD config (project.LddConfigFile, the
// one file `jhon executions` reads executions_inert, test_command_override
// and its other settings from, which its selection never reads as test
// input) differs from base in the working tree (T278 A8): changed in a
// commit since base, edited and not committed, or new and untracked. A
// change that edits it may have declared its own code inert, so a run of
// nothing is no evidence there. True when git cannot say.
func lddConfigChanged(g gitReads, root, base string) bool {
	rel, err := filepath.Rel(root, project.LddConfigFile(root))
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return true
	}
	spec := ":(literal)" + filepath.ToSlash(rel)
	diff, ok := g.git(root, "diff", "--name-only", base, "--", spec)
	untracked, ok2 := g.git(root, "ls-files", "--others", "--", spec)
	return !ok || !ok2 || strings.TrimSpace(diff) != "" || strings.TrimSpace(untracked) != ""
}

// outsideRecord is the paths that differ between trees a and b in root, but
// for change's record files and the rest of its own folder,
// written after the run (T150), and a tool's own data (a video rendered
// after the run, layout.StudioOutput, T8g; CodeGraph's index a tree an
// earlier jhon recorded holds, layout.ToolData, T268); ok is false when a
// tree does not resolve.
func outsideRecord(root, change, a, b string) ([]string, bool) {
	return outsideRecordBy(func(a, b string) ([]string, bool) { return vcs.TreeDiff(root, a, b) }, root, change, a, b)
}

func outsideRecordBy(treeDiff treeDiffer, root, change, a, b string) ([]string, bool) {
	return outsideOwn(treeDiff, ChangeOwnPaths(root, change), toolDataTest(), a, b)
}

// toolDataTest is layout.ToolDataTest, which a test counts the calls of.
var toolDataTest = layout.ToolDataTest

// outsideOwn is outsideRecordBy with the change's own paths, own, and
// layout.ToolData's test, toolData, given; MergeChecked, which needs only
// whether the list is empty, stops at its first path (onlyOwn).
func outsideOwn(treeDiff treeDiffer, own map[string]bool, toolData func(string) bool, a, b string) ([]string, bool) {
	diff, ok := treeDiff(a, b)
	outside := []string{}
	for _, p := range diff {
		if !owned(own, p) && !toolData(p) {
			outside = append(outside, p)
		}
	}
	return outside, ok
}

// ChangeOwnPaths are what a change's revision identity leaves out, relative
// to the git top level: its record files and, when change is named, its own
// folder, whose every file (tasks.md, the proposal, the design, the spec
// deltas, review-prism.md) is the change's record, never project input
// (T150). The delivery check (outsideRecord) and the Prism review's subject
// (ReviewExempt) leave out the same paths (T340).
func ChangeOwnPaths(root, change string) map[string]bool {
	return changeOwnPathsUnder(vcs.GitTopLevel(root), root, change)
}

// changeOwnPathsUnder is ChangeOwnPaths with root's git top level, top,
// read once by a caller that names many changes (MergeChecked, L23).
func changeOwnPathsUnder(top, root, change string) map[string]bool {
	dir := execution.ChangeDirUnder(top, root, change)
	out := execution.RecordPathsIn(dir)
	if change != "" {
		out[dir] = true
	}
	return out
}

// owned is whether path p is one of own's paths or under one.
func owned(own map[string]bool, p string) bool {
	for q := range own {
		if p == q || strings.HasPrefix(p, q+"/") {
			return true
		}
	}
	return false
}

// SlicesLeft are why change in root is not done under `delivery: change`,
// which merges the change once, after its last slice: its unchecked tasks,
// then its slices outlined with no task yet (T127); none when every slice is
// tasked and done.
func SlicesLeft(root, change string) []string {
	lay := layout.For(root)
	var src *string
	if b, err := ReadTasks(filepath.Join(root, execution.ChangesOf(root), change, lay.Tasks())); err == nil {
		text := string(b)
		src = &text
	}
	t := ProgressOf(lay, src)
	const lead = "delivery: change in openspec/config.yaml merges the change once, after its last slice; "
	const tail = ": commit each slice on the change's branch and merge when every slice is done"
	var out []string
	if t.Pending > 0 {
		out = append(out, fmt.Sprintf(lead+"%d task(s) of tasks.md are unchecked (%s)"+tail, t.Pending, listed(t.Unchecked)))
	}
	if outlined := t.Outlined(); len(outlined) > 0 {
		out = append(out, fmt.Sprintf(lead+"%d slice(s) of tasks.md are outlined with no tasks yet (%s)"+tail, len(outlined), listed(outlined)))
	}
	return out
}
