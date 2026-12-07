package ldd

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

// A command that moves the default branch to another commit is a merge, and
// route-guard runs it only when a ready merge check covers that commit
// (T219). A check that is not ready writes nothing, so the newest record of
// a change is its newest ready check.

// DefaultBranches are the names the default branch of the repository holding
// root goes by: origin/HEAD's branch, main, and master.
func DefaultBranches(root string) []string { return gitReads(nil).defaultBranches(root) }

// MergeChecked is whether a ready `jhon deliver check <change> --action
// merge` on record in the repository holding root covers commit, a full
// sha: the record names commit, or a commit whose tree differs from it only
// in that change's record (outsideRecord, deliver check's identity: the
// tree, never the commit). The records read are those under the git common
// dir, where every ready check writes its own (DeliveryRecord, T225), and
// each worktree's changes, active and archived, where an earlier jhon wrote
// them; never one a commit carries. A record of commit itself is looked for
// first, with no git run: one diff per record before it made a merge's cost
// grow with the records on disk until the watchdog refused it (T343, L371).
// A record that names acceptances (`jhon accept`) holds only while each is
// in the owner's state as this process reads it, one file read each (T350
// B2): one an agent's check read from a state its line named does not.
// Each worktree's tree carries the records its branch was cut with, so one
// (change, head) is compared once, with the top level and the tool data's
// folders read once for all, and each record still holds to its own
// acceptances.
func MergeChecked(root, commit string) bool {
	if !isSha(commit) {
		return false
	}
	records, main, top := mergeRecordsIn(root)
	owned := func(r mergeRecord) bool {
		return !slices.ContainsFunc(r.accepted, func(a AcceptedRef) bool { return !grant.AcceptanceHeld(main, a.Change, a.Kind, a.Subject) })
	}
	for _, r := range records {
		if r.head == commit && owned(r) {
			return true
		}
	}
	toolData := toolDataTest()
	covers := map[[2]string]bool{}
	for _, r := range records {
		pair := [2]string{r.change, r.head}
		covered, judged := covers[pair]
		if !judged {
			covered = onlyOwn(root, changeOwnPathsUnder(top, root, r.change), toolData, r.head, commit)
			covers[pair] = covered
		}
		if covered && owned(r) {
			return true
		}
	}
	return false
}

// onlyOwn is whether trees a and b in root differ only in own's paths and a
// tool's own data: outsideOwn's list is empty. The first other path already
// answers no, so the diff is read no further; a yes reads it whole.
func onlyOwn(root string, own map[string]bool, toolData func(string) bool, a, b string) bool {
	outside := false
	ok := vcs.TreeDiffEach(root, a, b, func(p string) bool {
		outside = !owned(own, p) && !toolData(p)
		return !outside
	})
	return ok && !outside
}

// mergeRecord is a ready merge check on record: its change, the commit it
// saw, and the acceptances it relied on.
type mergeRecord struct {
	change, head string
	accepted     []AcceptedRef
}

func mergeRecords(root string) []mergeRecord {
	out, _, _ := mergeRecordsIn(root)
	return out
}

// mergeRecordsIn are the ready merge checks on record, the main worktree of
// root's repository (grant.Root's, from the common dir it reads), and its
// git top level (vcs.GitTopLevel's).
func mergeRecordsIn(root string) ([]mergeRecord, string, string) {
	var out []mergeRecord
	add := func(change string, b []byte) {
		var d Delivery
		if json.Unmarshal(b, &d) != nil || d.Action != Merge() || !isSha(d.HeadCommit) {
			return
		}
		out = append(out, mergeRecord{change, d.HeadCommit, d.Accepted})
	}
	// glob reads every <changes>/<change>/delivery.json under dir, active and archived.
	glob := func(dir string) {
		for _, pattern := range []string{"*", filepath.Join("archive", "*")} {
			files, _ := filepath.Glob(filepath.Join(dir, pattern, DeliveryFile))
			for _, f := range files {
				change, err := filepath.Rel(dir, filepath.Dir(f))
				if b, rerr := boundedfile.ReadFile(f); err == nil && rerr == nil {
					add(filepath.ToSlash(change), b)
				}
			}
		}
	}
	changes := execution.ChangesOf(root)
	// The project's folder in each worktree, as root is in its own.
	prefix := ""
	top := vcs.GitTopLevel(root)
	if top != "" {
		if rel, err := filepath.Rel(top, root); err == nil && rel != "." {
			prefix = rel
		}
	}
	trees := []string{root}
	if list, ok := gitOK(root, "worktree", "list", "--porcelain"); ok {
		for _, l := range strings.Split(list, "\n") {
			if wt, ok := strings.CutPrefix(l, "worktree "); ok {
				trees = append(trees, filepath.Join(wt, prefix))
			}
		}
	}
	seen := map[string]bool{}
	for _, t := range trees {
		if !seen[t] {
			seen[t] = true
			glob(filepath.Join(t, changes))
		}
	}
	main := ""
	if common, ok := gitOK(root, "rev-parse", "--path-format=absolute", "--git-common-dir"); ok {
		glob(filepath.Join(common, "jhon", "changes"))
		if filepath.Base(common) == ".git" {
			main = project.Realish(filepath.Dir(common))
		}
	}
	// A record a commit carries is not read: a commit can carry a forged one
	// (T219 L5); a record committed after its check is still on disk.
	return out, main, top
}
