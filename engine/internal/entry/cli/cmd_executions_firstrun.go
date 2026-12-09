package cli

import (
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"math"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// needsFirstRun is whether a record in state cannot narrow a run until the
// whole suite has run once under pytest-testmon.
func needsFirstRun(state string) bool {
	return state == execution.RecordNone || state == execution.RecordUnusable
}

// firstEnd is how a first run ended (firstRunEnd). why is why it built no
// record that later runs should not try again here: "" when it built one or
// kept a cut one, and when it was stopped or failed before pytest's end,
// which the next run tries again. refused is why the record it wrote is not
// kept, its failures being the test environment's
// (execution.Watch.Refusal): the next run tries again too. cut is a run its
// deadline or a signal cut whose record was kept, and kept what it holds
// (T299).
type firstEnd struct {
	why, refused string
	cut          bool
	kept         execution.Counts
}

// firstRunEnd ends the first run of the record at data, which ended as r
// under a deadline of minutes and whose output w watched: the record when
// pytest ran to its end (execution.FinishBuild), and when it was cut, what
// pytest-testmon holds of it, when worth keeping (execution.CutBuild).
func firstRunEnd(data string, r execution.Outcome, minutes float64, w *execution.Watch) (end firstEnd) {
	if r.StartError != "" {
		execution.FinishBuild(data, nil, nil)
		return end
	}
	if r.Interrupted != nil || r.Code == nil {
		end.kept, end.cut, end.refused = execution.CutBuild(data, w)
		if r.Interrupted == nil && !end.cut && end.refused == "" {
			end.why = "hit its " + jscompat.NumberString(minutes) + " min deadline"
			execution.MarkFirstRunCut(data, end.why)
		}
		return end
	}
	kept, refused := execution.FinishBuild(data, r.Code, w)
	if refused != "" {
		end.refused = refused
		return end
	}
	if !kept && (*r.Code == 0 || *r.Code == 1) {
		end.why = "ran to its end and left no record that narrows"
		execution.MarkFirstRunCut(data, end.why)
	}
	return end
}

// timeoutMinutes is --timeout's minutes, the default when arg is nil; ok is
// false, with the reason and usage printed, when it is no positive number.
func timeoutMinutes(arg *string, usage string) (minutes float64, ok bool) {
	minutes = float64(execution.DefaultTimeoutMinutes)
	if arg != nil {
		minutes = jscompat.Number(*arg)
	}
	if math.IsNaN(minutes) || math.IsInf(minutes, 0) || minutes <= 0 {
		shown := "undefined"
		if arg != nil {
			shown = *arg
		}
		fmt.Fprintf(wordsErr, "jhon executions: --timeout takes a positive number of minutes, not '%s'\n%s\n", shown, usage)
		return 0, false
	}
	return minutes, true
}

// exclusiveGroups is executions_exclusive: for each project of all, the
// named groups of projects that share state (a test database) and so never
// run at the same time, and a note for each name that is no project.
func exclusiveGroups(configSrc string, all []string) (groups map[string][]string, notes []string) {
	groups = map[string][]string{}
	names, members := contract.Map(configSrc, "executions_exclusive")
	for _, g := range names {
		for _, p := range contract.InlineList(members[g]) {
			if !slices.Contains(all, p) {
				notes = append(notes, fmt.Sprintf("executions_exclusive.%s names %s, which is not a project", g, p))
				continue
			}
			groups[p] = append(groups[p], g)
		}
	}
	return groups, notes
}

// measured is what a unit's run measures from (unitSince).
type measured struct {
	files, outside []string
	// since is the record's `since`, shown how a message names it, and commit
	// the change's base commit.
	since, shown, commit string
	errMsg               string
}

// unitSince is what a unit's run of change (`--affected` with no base) in
// root measures from, and the note that says which: the working tree of the
// change's last passing run, compared with workingTree, else, when no run
// passed or git no longer holds that tree, the commit the slice in progress
// started from (ldd.SliceBase, T253), which before the change's first
// closed slice is the change's base (ldd.ChangeBase).
func unitSince(root, top, change, workingTree string) (m measured, note string) {
	const unit = "a unit's run (--affected with no base): "
	// A base the reader cannot name (a shallow repository, T318 B3) is said
	// as every reader says it, and nothing is selected.
	if why := ldd.BaseUnreadable(top); why != "" {
		m.errMsg = why
		return m, unit + why
	}
	commit, label, ok := ldd.ChangeBase(top)
	if !ok {
		commit, label = "HEAD", "HEAD"
	}
	m.commit = commit
	why := "no passing run of this change is on record"
	if last := execution.LastPassOf(root, change); last != nil {
		if files, outside, ok := execution.ChangedBetween(root, last.WorkingTree, workingTree); ok {
			m.files, m.outside, m.since, m.shown = files, outside, last.WorkingTree, "the change's last passing run"
			// A pass older than the slice's start selects what earlier
			// slices changed too: said, with the narrower base (L1728).
			past := ""
			if start, ok := ldd.SliceBase(root, change); ok && reachesPast(root, files, start) {
				short := start[:min(12, len(start))]
				past = ", which reaches back past the commit the slice in progress started from (" + short + "): `--affected " + short + "` selects only what this slice changed"
			}
			return m, unit + "what changed since the change's last passing run (" + last.Timestamp + ") is selected" + past + "; a slice's close takes `--affected <base>`"
		}
		why = "the tree of the change's last passing run is no longer in git"
	}
	from := "the change's base (" + label + ")"
	m.since, m.shown = label, "the change's base, "+label
	if start, ok := ldd.SliceBase(root, change); ok && start != commit {
		short := start[:min(12, len(start))]
		commit, m.commit = start, start
		m.since, m.shown = start, "the commit the slice in progress started from, "+short
		from = "the commit the slice in progress started from (" + short + ", the last that closed a slice of the change)"
	}
	m.files, m.outside, m.errMsg = execution.ChangedSince(root, commit)
	return m, unit + why + ", so what changed since " + from + " is selected; a slice's close takes `--affected <base>`"
}

// spanMin is how many projects a changed one must bring into a selection as
// its dependents for the run to say so (dependentSpans).
const spanMin = 2

// span is a changed project and the selected projects that depend on it.
type span struct {
	project    string
	dependents []string
}

// dependentSpans are the projects of an affected run's selection that bring
// in at least spanMin others as their dependents, directly or through
// another dependent (a reason `depends on <project>`), in selection order:
// a change to a shared project selects every project depending on it,
// which may be most of a monorepo (T253, L1721).
func dependentSpans(selected []execution.Selected) []span {
	why := map[string]string{}
	for _, s := range selected {
		why[s.Project] = s.Reason
	}
	// rootOf is the project p is selected through: the first of its chain
	// of `depends on` reasons that is not itself a dependent.
	rootOf := func(p string) string {
		for seen := map[string]bool{}; !seen[p]; {
			seen[p] = true
			d, ok := strings.CutPrefix(why[p], "depends on ")
			if !ok {
				return p
			}
			p = d
		}
		return ""
	}
	var order []string
	by := map[string][]string{}
	for _, s := range selected {
		if !strings.HasPrefix(s.Reason, "depends on ") {
			continue
		}
		r := rootOf(s.Project)
		if r == "" {
			continue
		}
		if _, ok := by[r]; !ok {
			order = append(order, r)
		}
		by[r] = append(by[r], s.Project)
	}
	var out []span
	for _, r := range order {
		if len(by[r]) >= spanMin {
			out = append(out, span{r, by[r]})
		}
	}
	return out
}

// reachesPast is whether files, what changed since a passing run, hold a
// project file that did not change since the commit start: the run would
// select more than what changed since start. The change's own record is
// left out (layout.Ignored).
func reachesPast(root string, files []string, start string) bool {
	since, _, msg := execution.ChangedSince(root, start)
	if msg != "" {
		return false
	}
	return slices.ContainsFunc(files, func(f string) bool {
		return !layout.For(root).Ignored(f) && !slices.Contains(since, f)
	})
}

// isAncestor is whether the commit a is b or an ancestor of it in the
// repository at top: measuring from a selects at least what b does.
func isAncestor(top, a, b string) bool {
	return project.ReadGitCmd(top, "merge-base", "--is-ancestor", a, b).Run() == nil
}

// revParse is the commit ref names in the repository at top, or ref itself
// when git cannot say.
func revParse(top, ref string) string {
	out, err := project.ReadGitCmd(top, "rev-parse", "--verify", "--quiet", ref+"^{commit}").Output()
	if err != nil {
		return ref
	}
	return strings.TrimSpace(string(out))
}
