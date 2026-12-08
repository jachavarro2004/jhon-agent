package ldd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// Delivery discipline as notes (T272, odd/tasks/phase2-guards.md S5): a
// commit or a PR that runs with a step of LDD missing gets a note naming
// the step and its command, and the merge to the default branch keeps the
// gate. BranchDue is that step list, read once for both: route-guard says
// each one as a note on the PR, and `jhon deliver check --action merge` is
// not ready while one is due, so the merge gate (MergeChecked) holds them.

// Due is one step a branch's delivery still owes: its rule, the change it
// names ("<change>" when none can be named), and what to do, in words that
// suit both a note and a merge check's reason.
type Due struct {
	Rule   string
	Change string
	Text   string
}

// The rules a Due names, as the audit counts them (noted.jsonl).
const (
	DueSlicesLeft     = "slices-left"
	DueDocs           = "docs-with-code"
	DueRedGreen       = "red-green"
	DueRecord         = "record"
	DueVerify         = "verify"
	DueChecker        = "checker"
	DuePrism          = "prism"
	DueReviewRequired = "review-required"
	DueSliceCommit    = "slice-commit"
	DueMembers        = "members"
	DueMemberBranch   = "member-branch"
)

// KeepTheWork is what a note of a missing RED before GREEN says, so that
// it never reads as an order to undo code written before its test (T211,
// v0-1-release L1663): the step is added, never redone by a revert.
const KeepTheWork = "Keep the work as it is: never undo, restore or stash code to redo a step; if the new test passes at once, tell the owner."

// memberRunHint is how workspace member name records its RED and then its
// GREEN for change: its own run, recorded in the primary's record (T314,
// T328): the one line memberDue, memberRedGreenHint and a run started in
// the member for the primary's change name.
func memberRunHint(change, name string) string {
	return "run " + typed.Code("jhon executions run "+typed.Change(change)+" --repo "+typed.Word(name), change, name) + " while its new test fails (RED), then again once it passes (GREEN)"
}

// MemberRunHint is memberRunHint: what a run started in workspace member
// name for the primary's change says (T328).
func MemberRunHint(change, name string) string { return memberRunHint(change, name) }

// BranchDue is what the branch checked out at top still owes before its
// merge, every step: under `delivery: change` a slice not done; docs/ the
// change makes stale (docs_with_code); for a change that alters behaviour
// its record and its RED before GREEN; on the verified route its
// independent verification; and each review review_required or the risk
// asks for. light is the change a standard-route PR names in its advisory
// that no light verify is on record ("" when none is due): an advisory
// since T154, never a step.
func BranchDue(top string, r Route, reviews func() []Review, reads *Reads) (due []Due, light string) {
	active, archived := reads.BranchChanges(top)
	lay := layout.For(top)
	dir := func(c string) string { return layout.At(top, lay.ChangeDir(c)) }
	if DeliveryUnit(top) == "change" {
		// A slice not done, unchecked or outlined (T127), in deliver check's words (T154).
		for _, c := range active {
			if left := SlicesLeft(top, c); len(left) > 0 {
				due = append(due, Due{DueSlicesLeft, c, c + ": " + strings.Join(left, "; ") + "."})
			}
		}
	}
	named := "<change>"
	if len(active) == 1 {
		named = active[0]
	}
	if undocumented := reads.UndocumentedProjects(top); len(undocumented) > 0 {
		due = append(due, Due{DueDocs, named, fmt.Sprintf("docs_with_code: %s change(s) code but not its docs/: update the documentation the change makes stale, or state `No docs change: <why>` in the change's tasks.md.", strings.Join(undocumented, ", "))})
	}
	if r.Behaviour {
		// The branch's changes: active, archived, and the one its name gives
		// when it has no folder (FolderlessChange).
		changes := slices.Clone(active)
		for _, c := range archived {
			changes = append(changes, filepath.Join("archive", c))
		}
		folderless := reads.FolderlessChange(top)
		if folderless != "" {
			changes = append(changes, folderless)
			named = folderless
		}
		n := NeedsOf(top, r)
		documented := slices.ContainsFunc(changes, func(c string) bool { return Recorded(top, c, dir(c), r, n) })
		redGreen := slices.ContainsFunc(changes, func(c string) bool { return execution.RedBeforeGreen(top, c) })
		// A tasks file there that Jhon does not read (a link, a FIFO, one
		// past its limit) is named with its fix (L149 A4).
		unread := ""
		if !documented {
			for _, c := range changes {
				if _, err := ReadTasks(filepath.Join(dir(c), layout.For(top).Tasks())); errors.Is(err, boundedfile.ErrNotRead) {
					unread = " " + err.Error() + "."
					break
				}
			}
		}
		switch {
		case documented || !n.Tasks && !n.Spec:
		case OneLineRecord(r.Tier):
			due = append(due, Due{DueRecord, named, "this change alters behaviour, and the branch carries no change with its record (LDD, contracts/ldd.md): write its tasks.md under openspec/changes/<change>/: at risk " + string(r.Tier) + " an `## Intent` line and a `Delivers:` line are enough, with a spec delta only when a main spec changes or is added." + unread + " Route: " + r.String() + "."})
		default:
			due = append(due, Due{DueRecord, named, "this change alters behaviour, and the branch carries no change with its record (LDD, contracts/ldd.md): write its tasks.md and spec delta under openspec/changes/<change>/, or state `No spec change: <why>` in tasks.md when its behaviour stays." + unread + " Route: " + r.String() + "."})
		}
		if !redGreen {
			hint := RedGreenHint(named)
			if folderless != "" && !n.Tasks {
				// T146h L4: a small change's two runs are the bare one.
				hint = SmallRedGreen
			}
			due = append(due, Due{DueRedGreen, named, "this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always): " + hint + ". " + KeepTheWork + " Route: " + r.String() + "."})
		}
		// On the standard route the light verify at slice close stands in
		// for the verified route's verify-report (T31.5); with none the PR
		// runs with an advisory (T154). A small change (no folder, its
		// record needs no tasks.md) keeps no light verify (T146g G3); a
		// branch that also carries a change with a folder, under any name,
		// is not one (L1289).
		// Said only once the record and the RED before GREEN stand, as before.
		small := folderless != "" && len(active) == 0 && len(archived) == 0 && !n.Tasks
		if (documented || !n.Tasks && !n.Spec) && redGreen && r.Level == RouteStandard && !small && !slices.ContainsFunc(changes, func(c string) bool { return execution.LightVerified(top, c) }) {
			light = named
		}
	}
	verifying := r.Level == RouteVerified && !BranchVerified(top)
	if verifying {
		due = append(due, Due{DueVerify, named, "the route is verified (" + strings.Join(r.Reasons, "; ") + "): verify is due before delivery: launch the `jhon-checker` agent and record its verify-report.md (`verdict: pass`) under openspec/changes/" + named + "/ (contracts/ldd.md, \"Delivery\")."})
	}
	byRisk := "risk " + string(r.Tier)
	for _, v := range reviews() {
		if v.Done {
			continue
		}
		why := strings.Join(v.By, "; ")
		if v.Review == ReviewPrism {
			why = strings.Replace(why, byRisk, fmt.Sprintf("%s reaches the verified tier (%s)", byRisk, r.VerifiedTier), 1)
		}
		switch v.Review {
		case ReviewUnreadable:
			due = append(due, Due{DueReviewRequired, named, v.Line() + "."})
		case ReviewChecker:
			if verifying {
				// The verified route's verify is the same report: said once.
				continue
			}
			due = append(due, Due{DueChecker, named, "checker is due before delivery (" + why + "): launch the `jhon-checker` agent and record its verify-report.md (`verdict: pass`) under openspec/changes/" + named + "/ (contracts/ldd.md, \"Delivery\")."})
		case ReviewPrism:
			if v.Pending != "" {
				due = append(due, Due{DuePrism, named, "Prism review is due before delivery (" + why + "): " + v.Pending + "."})
				continue
			}
			due = append(due, Due{DuePrism, named, "Prism review is due before delivery (" + why + "): run the pertinent facets (" + strings.Join(r.Facets, ", ") + ") with the native review (`jhon_review` in pi, `jhon review run` in Claude Code; the facet agents when it cannot run), only those its diff calls for (contracts/review-prism.md, \"Facets\"), and record openspec/changes/" + named + "/review-prism.md with the facets it ran (`facets: " + strings.Join(r.Facets, ", ") + "`) and `verdict: pass`."})
		}
	}
	return due, light
}

// BranchReviews is the reviews the branch's changes at top, active and
// archived, owe on route r (ReviewsOf).
func BranchReviews(top string, r Route, reads *Reads) []Review {
	active, archived := reads.BranchChanges(top)
	changes := slices.Clone(active)
	for _, c := range archived {
		changes = append(changes, filepath.Join("archive", c))
	}
	return ReviewsOf(top, changes, r)
}

// MemberDue is what a joined member of primary's workspace owes before its
// merge (T57 slice 5): its change is the primary's change its branch names
// (the branch's name, a slash a dash), and the primary's record judges it.
// A change that alters behaviour in the member, by the member's route r,
// needs that change's RED before GREEN, and on the verified route its
// independent verification. light is the change a standard-route PR's
// advisory names when no light verify of it is on record.
func MemberDue(member, primary, branch string, r Route) (due []Due, light string) {
	return memberDue(member, workspace.Of(member).Name, primary, strings.ReplaceAll(branch, "/", "-"), r)
}

// memberDue is MemberDue for change, the primary's change by the name its
// record is read under: an archived one's folder under the changes
// directory (archive/<date>-<change>, ArchivedChange), which the words
// name by the change's own name (T331, L273 F7). Its RED before GREEN is
// the one `jhon status` reads, for this member, name:
// the primary's own or the member's own, never a sibling's
// (execution.RedBeforeGreenOnRecord, T331 F6, L286).
func memberDue(member, name, primary, change string, r Route) (due []Due, light string) {
	if !memberOwesRedGreen(r) {
		return nil, ""
	}
	lead := "this change alters behaviour in " + member + ", a member of the workspace of " + primary + ", and "
	route := " Route: " + r.String() + "."
	if change == "" {
		return []Due{{DueMemberBranch, "<change>", lead + "the member is on no branch, so it names no change of the primary: check out the branch named after the primary's change." + route}}, ""
	}
	shown := ownChangeName(change)
	lead += "the primary's change " + shown + ", which the member's branch names, "
	if ok, _ := execution.RedBeforeGreenOnRecord(primary, change, []string{name}, nil); !ok {
		due = append(due, Due{DueRedGreen, shown, lead + "has no RED before GREEN on record (LDD, contracts/ldd.md, TDD always): " + memberRunHint(shown, name) + ", from " + primary + ". " + KeepTheWork + route})
	}
	switch {
	case r.Level == RouteStandard && !execution.LightVerified(primary, change):
		light = shown
	case r.Level == RouteVerified && IndependentVerification(primary, change) == nil:
		due = append(due, Due{DueVerify, shown, lead + "has no independent verification on record: the route is verified (" + strings.Join(r.Reasons, "; ") + "): launch the `jhon-checker` agent and record its verify-report.md (`verdict: pass`) for " + shown + " in " + primary + " (contracts/ldd.md, \"Delivery\")." + route})
	}
	return due, light
}

// memberOwesRedGreen is whether a member on its route r owes a RED before
// GREEN of its own: its diff alters behaviour. The one decision a member's
// merge check (memberDue) and the change's reading as a whole
// (ChangeRedBeforeGreen) share (T331, L288): a member whose diff alters no
// behaviour owes none and holds nothing.
func memberOwesRedGreen(r Route) bool { return r.Behaviour }

// LackingRed is a workspace member that owes its own RED before GREEN and
// has none: its name, and when its change could not be read (it owes one
// then, the safe side) why, said with what clears it (T331, L290 F3).
type LackingRed struct {
	Name string
	// Unread is why its change could not be read, "" when it could.
	Unread string
	// Fact is what it lacked, as a fact with no step to take: what an
	// archived change's note says (T337, L327); "" for its own RED before
	// GREEN (memberRedGreenFact).
	Fact string
}

// ChangeRedBeforeGreen is whether change in root, a workspace's primary or
// any repository, has its RED before GREEN on record as a whole, as `jhon
// status` (tests.red_before_green) reads it and `jhon archive` notes it: the
// primary's own, or each of the change's declared members (ChangeMembers)
// that owes one (memberOwesRedGreen, on the route of the member's branch of
// change, memberRouteOf; one whose change cannot be read owes one) has its
// own, and one does; a member that owes none counts by its own only when no
// member owes one (execution.RedBeforeGreenOnRecord). lacking are the
// members that owe one and have none.
func ChangeRedBeforeGreen(root, change string) (ok bool, lacking []LackingRed, stale []string) {
	var need, may []string
	ws := workspace.Of(root)
	unread, facts := map[string]string{}, map[string]string{}
	listed := map[string]bool{}
	for _, l := range ChangeMembers(root, change, ws) {
		listed[l.Name] = true
		r, has, err := memberRouteOf(l.Path, change)
		switch {
		case !l.Joined:
			unread[l.Name] = notJoinedWords(root, l, ws.Primary, change, err == nil && !r.unread())
			facts[l.Name] = notJoinedFact(l, err == nil && !r.unread())
			if err != nil || !has || r.unread() || memberOwesRedGreen(r) {
				need = append(need, l.Name)
			} else {
				may = append(may, l.Name)
			}
		case err != nil:
			unread[l.Name], facts[l.Name] = unreadWords(l, change, err.Error()), unreadFact(l, err.Error())
			need = append(need, l.Name)
		case !has:
			// No branch of the change: it owes none for it (as on its
			// default branch).
			may = append(may, l.Name)
		case r.unread():
			unread[l.Name], facts[l.Name] = unreadWords(l, change, r.unreadWhy()), unreadFact(l, r.unreadWhy())
			need = append(need, l.Name)
		case memberOwesRedGreen(r):
			need = append(need, l.Name)
		default:
			may = append(may, l.Name)
		}
	}
	ok, names := execution.RedBeforeGreenOnRecord(root, change, need, may)
	for _, n := range names {
		lacking = append(lacking, LackingRed{n, unread[n], facts[n]})
	}
	if !ok {
		for n := range execution.ReposOf(root, change) {
			if !listed[n] {
				stale = append(stale, n)
			}
		}
		slices.Sort(stale)
	}
	return ok, lacking, stale
}

// notJoinedWords is what is said of l, a member of primary's workspace that
// has not joined and owes a RED before GREEN for change (T331, L293): a
// folder that is gone is said as such, with what brings it back (the
// owner's join would not: it joins a folder that is there); else what
// `jhon executions run --repo` answers there (NotJoined), then, for one
// whose change can be read, its run once it has joined.
func notJoinedWords(root string, l workspace.Listed, primary, change string, readable bool) string {
	if _, err := os.Lstat(l.Path); errors.Is(err, os.ErrNotExist) {
		return "workspace member " + typed.Shown(l.Name) + " is listed at " + typed.Shown(l.Path) + ", and nothing is there: move its folder back to that path, or write the path where it is now as " +
			typed.Shown(l.Name) + "'s under `workspace:` in " + typed.Shown(layout.For(root).Config()) + "; then its change can be read, and until then it owes a RED before GREEN of its own"
	}
	if !readable {
		return l.NotJoined(primary) + "; until then its change cannot be read, and it owes a RED before GREEN of its own"
	}
	return l.NotJoined(primary) + "; it alters behaviour and has no RED before GREEN of its own: once it has joined, " + memberRunHint(change, l.Name)
}

// notJoinedFact is notJoinedWords as a fact with no step to take (T337,
// L327): l had not joined, or was not at its listed path.
func notJoinedFact(l workspace.Listed, readable bool) string {
	if _, err := os.Lstat(l.Path); errors.Is(err, os.ErrNotExist) {
		return "workspace member " + typed.Shown(l.Name) + " was listed at " + typed.Shown(l.Path) + ", and nothing was there, so its change could not be read"
	}
	lead := "workspace member " + typed.Shown(l.Name) + " (" + typed.Shown(l.Path) + ") had not joined"
	if !readable {
		return lead + ", and its change could not be read"
	}
	return lead + "; it altered behaviour and had no RED before GREEN of its own"
}

// staleFact is staleWords as a fact with no step to take (T337, L327).
func staleFact(stale []string) string {
	names, entries := make([]string, len(stale)), make([]string, len(stale))
	for i, n := range stale {
		names[i], entries[i] = typed.Shown(n), "repos."+typed.Shown(n)
	}
	if len(stale) == 1 {
		return "the record held the runs of " + names[0] + " (" + entries[0] + "), which no workspace here lists"
	}
	return "the record held the runs of " + strings.Join(names, ", ") + " (" + strings.Join(entries, ", ") + "), which no workspace here lists"
}

// staleWords is the sentence a refusal of change in root adds for stale,
// the record's repos.<name> entries that name no member of the change's
// workspace (T331, L293): they count again once the workspace lists them.
func staleWords(root string, stale []string) string {
	if len(stale) == 0 {
		return ""
	}
	names, entries := make([]string, len(stale)), make([]string, len(stale))
	for i, n := range stale {
		names[i], entries[i] = typed.Shown(n), "repos."+typed.Shown(n)
	}
	config := typed.Shown(layout.For(root).Config())
	if len(stale) == 1 {
		return "The record also holds the runs of " + names[0] + " (" + entries[0] + "), which no workspace here lists now: once " + config + " lists " + names[0] + " under `workspace:` again, its own runs count."
	}
	return "The record also holds the runs of " + strings.Join(names, ", ") + " (" + strings.Join(entries, ", ") + "), which no workspace here lists now: once " + config + " lists them under `workspace:` again, their own runs count."
}

// memberRouteOf is the route member path's change, change, is judged on
// (T331, L290 F2): its branch of change, a branch whose name names it
// (execution.ChangeOfBranch, as its merge check maps it). When that branch
// is checked out, RouteOf, its uncommitted work included, as before; when
// another is, that branch's committed tree against its own base
// (branchRisk: read-only git, nothing checked out); has is false when the
// member has no branch of change (merged and deleted, or never made), which
// owes none for it. A repository Jhon cannot read is read by RouteOf, whose
// risk says why.
func memberRouteOf(path, change string) (r Route, has bool, err error) {
	g := gitReads(nil)
	top, _ := g.git(path, "rev-parse", "--show-toplevel")
	current, _ := g.git(path, "branch", "--show-current")
	if jscompat.Trim(top) == "" || execution.ChangeOfBranch(jscompat.Trim(current)) == change {
		r, err := RouteOf(path)
		return r, true, err
	}
	refs, _ := g.git(path, "for-each-ref", "--format=%(refname:strip=2)", "refs/heads/")
	for _, branch := range nonEmpty(refs) {
		if execution.ChangeOfBranch(branch) != change {
			continue
		}
		risk, err := g.branchRisk(path, branch)
		if err != nil {
			return Route{}, true, err
		}
		b := Route{Behaviour: behaviourOf(jscompat.Trim(top), risk.Reasons), risk: risk.Reasons}
		// Of several branches naming change, one that owes, or cannot be
		// read, decides.
		if !has || b.unread() || memberOwesRedGreen(b) {
			r = b
		}
		has = true
	}
	return r, has, nil
}

// unreadWords is why member l's change, change, could not be read (why, as
// its route gives it), with what clears it: the fetch that brings a base a
// shallow clone hides (noMergeBase's own words); else that its change must
// be readable first, then its own run.
func unreadWords(l workspace.Listed, change, why string) string {
	words := "member " + typed.Shown(l.Name) + " owes a RED before GREEN of its own, and its change could not be read in " + typed.Shown(l.Path) + ": " + why
	if strings.HasPrefix(why, baseUnnamed) {
		return words
	}
	return words + ": make it readable first, then " + memberRunHint(change, l.Name)
}

// unreadFact is unreadWords as a fact with no step to take (T337, L327):
// a shallow base is said by its cause, not by the fetch that clears it.
func unreadFact(l workspace.Listed, why string) string {
	if strings.HasPrefix(why, baseUnnamed) {
		why = baseUnnamed + ": " + shallow
	}
	return "member " + typed.Shown(l.Name) + "'s change could not be read in " + typed.Shown(l.Path) + ": " + why
}

// unread is whether r's change could not be read: its diff (a folder that
// is gone, not a repository, a base it cannot name).
func (r Route) unread() bool { return r.unreadWhy() != "" }

// unreadWhy is why r's change could not be read, "" when it could.
func (r Route) unreadWhy() string {
	for _, x := range r.risk {
		if why, ok := strings.CutPrefix(x.Why, diffUnread+": "); ok {
			return why
		}
	}
	return ""
}

// memberRedGreenHint is how members, which owe a RED before GREEN of their
// own and have none, record it for change: each one's own run, or for one
// whose change could not be read, why and what clears it.
func memberRedGreenHint(change string, members []LackingRed) string {
	var out []string
	for _, m := range members {
		if m.Unread != "" {
			out = append(out, m.Unread)
			continue
		}
		out = append(out, "member "+m.Name+" alters behaviour and has no RED before GREEN of its own: "+memberRunHint(change, m.Name))
	}
	return strings.Join(out, "; ")
}

// memberRedGreenFact is memberRedGreenHint as facts with no step to take,
// what an archived change's note says of members (T337, L327).
func memberRedGreenFact(members []LackingRed) []string {
	var out []string
	for _, m := range members {
		if m.Fact != "" {
			out = append(out, m.Fact)
			continue
		}
		out = append(out, "member "+m.Name+" altered behaviour and had no RED before GREEN of its own")
	}
	return out
}

// archivedFolder is an archived change's folder under the changes
// directory, <...>/<date>-<change>.
var archivedFolder = lazyregexp.New(`(?:^|/)\d{4}-\d{2}-\d{2}-([^/]+)$`)

// ownChangeName is the change's own name: change itself, or for an archived
// change's folder (ArchivedChange) the name after its date.
func ownChangeName(change string) string {
	if !strings.ContainsAny(change, `/\`) {
		return change
	}
	if m := archivedFolder.FindStringSubmatch(filepath.ToSlash(change)); m != nil {
		return m[1]
	}
	return change
}
