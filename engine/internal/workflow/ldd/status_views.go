package ldd

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// ── views ───────────────────────────────────────────────────────────────────

// shownArtifacts is what the view lists (L46, L48): an artifact written, or
// one the change owes: what its needs ask for (NeedsOf, T31), tasks.md, a
// spec delta, a proposal and a design; verify-report.md when verify is
// due. Without a route, as before: tasks.md and a spec delta. A change
// that needs none of them owes only its RED and GREEN runs. The JSON keeps
// every artifact.
func shownArtifacts(s Status) []ArtifactStatus {
	r := s.Route
	verifyDue := r == nil || slices.ContainsFunc(r.Reviews, func(x Review) bool { return x.Review == ReviewChecker })
	owed := map[string]bool{"tasks.md": true, "verify-report.md": verifyDue, "specs/": r == nil,
		"proposal.md": r != nil && r.Design, "design.md": r != nil && r.Design}
	if n := s.Needs; n != nil {
		owed["tasks.md"], owed["specs/"], owed["proposal.md"], owed["design.md"] = n.Tasks, n.Spec, n.Proposal, n.Design
	}
	return slices.DeleteFunc(slices.Clone(s.Artifacts), func(a ArtifactStatus) bool { return a.State == "missing" && !owed[a.Artifact] })
}

// prefix16 is s.slice(0, n): the first n UTF-16 code units, a split pair
// written as U+FFFD, as node writes a lone surrogate.
func prefix16(s string, n int) string {
	u := utf16.Encode([]rune(s))
	return string(utf16.Decode(u[:min(n, len(u))]))
}

// testsLine is the last test run in one line.
func testsLine(t *execution.LastRun) string {
	if t == nil {
		return "no recorded run"
	}
	result := "partial"
	if t.Passed {
		result = "pass"
	} else if t.Complete {
		result = "fail"
	}
	tree := prefix16(t.Tree, 12)
	if tree == "" {
		tree = "unknown"
	}
	dirty := ""
	if !t.Clean || t.Dirty {
		dirty = " (dirty)"
	}
	head := fmt.Sprintf("%s  %s  %s  tree %s%s", result, t.Timestamp, t.Scope, tree, dirty)
	if len(t.Failed) > 0 {
		return head + "  failed: " + strings.Join(t.Failed, ", ")
	}
	return head
}

// Human is the full report `jhon status` prints.
//
// Each value a line shows (the change's name, a path, a branch, a test
// command, a task, a note) is typed.Shown: a control or format character
// it holds, a line end too, is escaped, so it draws no line of its own
// (T317).
func Human(s Status) string {
	var out []string
	list := func(items []string) []string {
		l := make([]string, len(items))
		for i, x := range items {
			l[i] = "  - " + typed.Shown(x)
		}
		return l
	}
	tdd := fmt.Sprintf("strict_tdd  %t  (source %s, evidence %s)  %s", s.StrictTdd.Value, s.StrictTdd.Source, s.StrictTdd.Evidence, typed.Shown(s.StrictTdd.Reason))
	w := 4
	for _, p := range s.Projects {
		w = max(w, jscompat.Len(typed.Shown(p.Path)))
	}
	projects := []string{"projects"}
	for _, p := range s.Projects {
		command := ""
		if p.Command != nil && *p.Command != "" {
			source := "null"
			if p.CommandSource != nil {
				source = *p.CommandSource
			}
			command = typed.Shown(*p.Command) + "  (" + source + ")"
		}
		line := "  " + jscompat.PadEnd(typed.Shown(p.Path), w) + "  " + jscompat.PadEnd(p.Testability, 19) + " " + command
		projects = append(projects, strings.TrimRightFunc(line, jscompat.IsSpace))
	}
	vcsLine := fmt.Sprintf("vcs         %s  (%s)", s.Vcs.State, typed.Shown(s.Vcs.Reason))
	if s.Ldd != nil {
		active := "inactive"
		if s.Ldd.Active {
			active = "active"
		}
		vcsLine += fmt.Sprintf("\nldd         %s  (%s; %s)", s.Ldd.State, s.Ldd.Source, active)
	}
	if s.WorktreePerChange {
		vcsLine += "\nworktree    per change  (worktree_per_change: true)"
	}
	if w := workspaceLine(s.Workspace); w != "" {
		vcsLine += "\n" + w
	}
	if s.Change == nil {
		out = append(out, "change      none selected", vcsLine, tdd)
		out = append(out, projects...)
		if len(s.RankedChanges) > 0 {
			out = append(append(out, "active"), list(s.RankedChanges)...)
		} else if active := slices.DeleteFunc(slices.Clone(s.ActiveChanges), func(c string) bool { return slices.Contains(s.Umbrellas, c) }); len(active) > 0 {
			out = append(append(out, "active"), list(active)...)
		}
		for _, u := range umbrellaLines(s.Umbrellas) {
			out = append(out, typed.Shown(u))
		}
		out = append(out, nextLines(s)...)
		if len(s.Notes) > 0 {
			out = append(append(out, "", "notes"), list(s.Notes)...)
		}
		return strings.Join(out, "\n")
	}
	where := "no folder: branch " + typed.Shown(s.Branch) + " names it"
	if s.Directory != nil {
		where = typed.Shown(*s.Directory)
	}
	out = append(out, fmt.Sprintf("change      %s  (%s)", typed.Shown(*s.Change), where), vcsLine, "", "artifacts")
	for _, a := range shownArtifacts(s) {
		out = append(out, "  "+jscompat.PadEnd(a.State, 8)+" "+jscompat.PadEnd(a.Artifact, 18)+" "+typed.Shown(a.Path))
	}
	out = append(out, "", fmt.Sprintf("tasks       %d/%d checked, %d unchecked", s.Tasks.Completed, s.Tasks.Total, s.Tasks.Pending))
	if sl := slicesLine(s.Tasks); sl != "" {
		out = append(out, sl)
	}
	for _, t := range s.Tasks.Unchecked {
		out = append(out, "  - [ ] "+typed.Shown(t))
	}
	if s.Route != nil {
		out = append(out, "route       "+typed.Shown(s.Route.String()))
		if sl := s.Route.Slice; sl != nil {
			out = append(out, fmt.Sprintf("slice       slice %s adds %d lines of code (advisory %d)", sl.Slice, sl.Lines, sl.Advisory))
		}
		for _, v := range s.Route.Reviews {
			// A list of disputed findings is one line each (T350 R5).
			lines := strings.Split(v.Line(), "\n")
			for i, l := range lines {
				lines[i] = typed.Shown(l)
			}
			out = append(out, "review      "+strings.Join(lines, "\n"))
		}
	}
	out = append(out, "", "tests       "+typed.Shown(testsLine(s.Tests)))
	if len(s.Members) > 0 {
		out = append(out, typed.Shown(MembersLine(*s.Change, s.Members)))
	}
	out = append(out, "", tdd, "")
	out = append(append(out, projects...), "", "next        "+s.Next+"  (suggestion)")
	if s.Command != "" {
		out = append(out, "command     "+typed.Shown(s.Command))
	}
	if len(s.Notes) > 0 {
		out = append(append(out, "", "notes"), list(s.Notes)...)
	}
	return strings.Join(out, "\n")
}

// workspaceLine is the human line of a workspace: a primary's members and
// whether each joined, or the member's name and its primary; "" outside one.
func workspaceLine(w *workspace.Info) string {
	switch {
	case w == nil:
		return ""
	case w.Role == workspace.Member:
		return "workspace   member " + typed.Shown(w.Name) + "  (primary " + typed.Shown(w.Primary) + ")"
	}
	parts := make([]string, len(w.Members))
	for i, m := range w.Members {
		parts[i] = typed.Shown(m.Name) + " not joined"
		if m.Joined {
			parts[i] = typed.Shown(m.Name) + " joined"
		}
	}
	return "workspace   primary  (" + strings.Join(parts, ", ") + ")"
}

// nextLines is the suggestion and its command; with no change selected, a
// command stands alone: start-change is no command (T146g G1).
func nextLines(s Status) []string {
	if s.Change == nil && s.Command != "" {
		return []string{"command     " + typed.Shown(s.Command)}
	}
	out := []string{"next        " + s.Next + "  (suggestion)"}
	if s.Command != "" {
		out = append(out, "command     "+typed.Shown(s.Command))
	}
	return out
}

// Brief is the short view: the change, its risk tier, the suggestion,
// tasks, the last test run, strict_tdd, and the tested tree.
func Brief(s Status) string {
	change := "none selected"
	if s.Change != nil {
		change = typed.Shown(*s.Change)
	}
	out := []string{"change      " + change}
	if r := briefRisk(s); r != "" {
		out = append(out, "risk        "+r)
	}
	out = append(out, nextLines(s)...)
	out = append(out, fmt.Sprintf("tasks       %d/%d checked", s.Tasks.Completed, s.Tasks.Total))
	if sl := slicesLine(s.Tasks); sl != "" {
		out = append(out, sl)
	}
	if s.Route != nil {
		out = append(out, "route       "+typed.Shown(s.Route.String()))
	}
	tree := "none"
	if s.Tests != nil && s.Tests.Tree != "" {
		tree = s.Tests.Tree
	}
	out = append(out, "tests       "+typed.Shown(testsLine(s.Tests)), fmt.Sprintf("strict_tdd  %t", s.StrictTdd.Value), "tree        "+tree)
	return strings.Join(out, "\n")
}

// briefRisk is --brief's risk line (T277 C1): the tier status read for the
// selected change and whether it is small, so one call answers "is this
// small and low-risk"; with no change selected, it says so. "" for a
// selected change whose route status did not read (the full status and
// `jhon risk` then say it).
func briefRisk(s Status) string {
	switch {
	case s.Change == nil:
		return "none: no change selected"
	case s.Route == nil:
		return ""
	case s.Small():
		return string(s.Route.Tier) + ", small change"
	}
	return string(s.Route.Tier) + ", not small"
}

// RedGreenHint is how change's RED before GREEN is recorded, as docs/ldd.md
// says in "Test runs: the inner loop": the slice base for the RED record and
// the slice's close, a unit's run between, a full run when there is no base.
// The status note, the route guard's refusal, and a light verify's say it.
func RedGreenHint(change string) string {
	return "run " + typed.Code("jhon executions run "+typed.Change(change)+" --affected <base>", change) + " while its new test fails (RED), a unit's run (`--affected`) between, and `--affected <base>` again once it passes (GREEN), where <base> is the commit the slice started from (with none, a full " + typed.Code("jhon executions run "+typed.Change(change), change) + ")"
}
