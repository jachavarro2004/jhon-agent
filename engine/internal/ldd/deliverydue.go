package ldd

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/ldd/layout"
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
	if !r.Behaviour {
		return nil, ""
	}
	change := strings.ReplaceAll(branch, "/", "-")
	lead := "this change alters behaviour in " + member + ", a member of the workspace of " + primary + ", and "
	route := " Route: " + r.String() + "."
	if change == "" {
		return []Due{{DueMemberBranch, "<change>", lead + "the member is on no branch, so it names no change of the primary: check out the branch named after the primary's change." + route}}, ""
	}
	lead += "the primary's change " + change + ", which the member's branch names, "
	if !execution.RedBeforeGreen(primary, change) {
		due = append(due, Due{DueRedGreen, change, lead + "has no RED before GREEN on record (LDD, contracts/ldd.md, TDD always): " + RedGreenHint(change) + " in " + primary + ". " + KeepTheWork + route})
	}
	switch {
	case r.Level == RouteStandard && !execution.LightVerified(primary, change):
		light = change
	case r.Level == RouteVerified && IndependentVerification(primary, change) == nil:
		due = append(due, Due{DueVerify, change, lead + "has no independent verification on record: the route is verified (" + strings.Join(r.Reasons, "; ") + "): launch the `jhon-checker` agent and record its verify-report.md (`verdict: pass`) for " + change + " in " + primary + " (contracts/ldd.md, \"Delivery\")." + route})
	}
	return due, light
}
