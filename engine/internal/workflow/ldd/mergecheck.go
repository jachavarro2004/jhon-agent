package ldd

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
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

// An archive's branch (P43): once a change's code is merged, the branch
// that archives it (`jhon archive`) carries no code, and the agent merges
// it by a slice's path. Its `jhon deliver check <change> --action merge`
// is CheckArchive, whose ready record covers its head (MergeChecked).

// CheckArchive is `jhon deliver check <change> --action merge` at root on
// a branch that archives change (archiveOf at HEAD): ready while the
// working tree is clean, HEAD's diff against the default branch is only
// the move of the change's folder, unchanged, into the archive and the
// main specs its delta specs name, and its RED before GREEN is on record
// in the folder it moved to. ok is false when HEAD archives no change of
// that name. The error is a risk config that cannot be read.
func CheckArchive(root, change string) (c DeliverCheck, ok bool, err error) {
	if !changeName.MatchString(change) || change == "archive" {
		return c, false, nil
	}
	folder, moved, outside, ok := archiveOf(root, "HEAD", change)
	if !ok {
		return c, false, nil
	}
	id := ArchivedChange(root, folder)
	shown := filepath.ToSlash(filepath.Join(execution.ChangesOf(root), id)) + "/"
	now := vcs.CandidateOf(root, nil)
	reasons := []string{}
	if now.Clean != true {
		reasons = append(reasons, "the working tree is not clean (commit or remove the uncommitted changes)")
	}
	if !moved {
		reasons = append(reasons, shown+" is not the change's folder as the default branch holds it, moved unchanged: an archive branch carries only what `jhon archive` moved")
	}
	if len(outside) > 0 {
		reasons = append(reasons, fmt.Sprintf("HEAD's diff against the default branch is not only the archive of %s: %d path(s) besides its folder's move to %s and the main specs its delta specs name (%s); deliver them with a change of their own", change, len(outside), shown, listed(outside)))
	}
	if !execution.RedBeforeGreen(root, id) {
		reasons = append(reasons, change+" has no RED before GREEN on record in "+shown+", and an archived change records nothing more: its archive is merged by this check only with one on record; tell the owner the branch is ready for them to merge")
	}
	risk, err := RiskOf(root, nil)
	if err != nil {
		return c, true, err
	}
	return DeliverCheck{
		Ready: len(reasons) == 0, Action: Merge(), HeadCommit: now.Commit, HeadTree: now.Tree,
		Risk: DeliverRisk{risk.Tier, risk.Base}, Reasons: reasons,
		Notes: []string{"an archive of " + change + ": the move of its folder to " + shown + ", no test run of its own"},
	}, true, nil
}

// ArchiveBranch is the change branch, a branch of the repository holding
// root, archives and nothing else, as CheckArchive reads its diff; "" for
// any other branch.
func ArchiveBranch(root, branch string) string {
	folder, moved, outside, ok := archiveOf(root, "refs/heads/"+branch, "")
	if !ok || !moved || len(outside) > 0 {
		return ""
	}
	return archivedFolder.FindStringSubmatch(folder)[1]
}

// archiveOf reads what tip (HEAD, or a branch's full ref) in the repository
// holding root changes from its base on the default branch as the archive
// of change ("" for the one change it archives): folder, the change's dated
// folder in the archive (<date>-<change>); moved, whether that folder is the
// change's folder as the base holds it, which tip no longer has (`jhon
// archive` moves it unchanged); outside, every other path but a main spec
// (a spec.md) whose delta spec the archived folder holds. ok is false when tip archives
// no such change, or more than one folder.
func archiveOf(root, tip, change string) (folder string, moved bool, outside []string, ok bool) {
	top := vcs.GitTopLevel(root)
	if top == "" {
		return "", false, nil, false
	}
	g := gitReads(nil)
	base, _, why := g.baseReadAt(top, tip, nil, false)
	head, _ := g.git(top, "rev-parse", "--verify", "--quiet", tip+"^{commit}")
	head = jscompat.Trim(head)
	if why != "" || head == "" {
		return "", false, nil, false
	}
	paths, read := vcs.TreeDiff(top, base, head)
	if !read {
		return "", false, nil, false
	}
	lay := layout.For(root)
	archive := execution.ChangeDirUnder(top, root, ArchivedChange(root, ""))
	changes := execution.ChangeDirUnder(top, root, "")
	specs := path.Join(strings.TrimSuffix(changes, lay.ChangesDir()), lay.SpecsDir())
	folders := map[string]bool{}
	for _, p := range paths {
		rest, under := strings.CutPrefix(p, archive+"/")
		f, _, _ := strings.Cut(rest, "/")
		if m := archivedFolder.FindStringSubmatch(f); under && m != nil && (change == "" || m[1] == change) {
			folders[f] = true
		}
	}
	if len(folders) != 1 {
		return "", false, nil, false
	}
	for f := range folders {
		folder = f
	}
	archived := execution.ChangeDirUnder(top, root, ArchivedChange(root, folder))
	old := execution.ChangeDirUnder(top, root, archivedFolder.FindStringSubmatch(folder)[1])
	object := func(rev string) string {
		if id, ok := g.git(top, "rev-parse", "--verify", "--quiet", rev); ok {
			return jscompat.Trim(id)
		}
		return ""
	}
	gone := object(head+":"+old) == ""
	from := object(base + ":" + old)
	moved = gone && from != "" && from == object(head+":"+archived)
	for _, p := range paths {
		switch spec, isSpec := strings.CutPrefix(p, specs+"/"); {
		case p == archived || strings.HasPrefix(p, archived+"/"):
		case gone && strings.HasPrefix(p, old+"/"):
		case isSpec && path.Base(spec) == "spec.md" && object(head+":"+path.Join(archived, lay.DeltaSpecs(), spec)) != "":
		default:
			outside = append(outside, p)
		}
	}
	return folder, moved, outside, true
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
