package ldd

import (
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/lddconfig"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// changesOf is root's changes directory, relative to it.
func changesOf(root string) string { return filepath.FromSlash(layout.For(root).ChangesDir()) }

// evidenceFile is the change's optional TDD witness record
// (contracts/tdd.md): reported present or missing, never parsed.
const evidenceFile = "tdd-evidence.md"

func activeChanges(root string) ([]string, error) {
	dir := filepath.Join(root, changesOf(root))
	out := []string{}
	if !project.Exists(dir) {
		return out, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Name() == "archive" {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			out = append(out, e.Name())
		}
	}
	slices.SortFunc(out, jscompat.Compare)
	return out, nil
}

// vcsNotes is a VCS state below ready, as a note: git is never a gate here.
func vcsNotes(v vcs.Vcs) []string {
	if v.State == vcs.Ready() {
		return nil
	}
	return []string{vcs.Note(v)}
}

// tddNotes is a Strict TDD preference the project cannot back, as a note.
func tddNotes(t lddconfig.StrictTdd) []string {
	if t.Value && t.Evidence == sv().invalidEvidence {
		return []string{fmt.Sprintf("strict_tdd is true but its evidence is %s (%s); correct openspec/config.yaml or re-run /jhon-ldd init", t.Evidence, t.Reason)}
	}
	return nil
}

// changeSet is the active changes as status reports them when it selects
// none: all of them by name, the candidates ranked, and the umbrellas.
type changeSet struct{ active, ranked, umbrellas []string }

func idle(ok bool, next, note string, set changeSet, tdd lddconfig.StrictTdd, resolved discover.ResolvedProjects, v vcs.Vcs) Status {
	notes := slices.Concat([]string{note}, vcsNotes(v), resolved.Notes, tdd.Notes, tddNotes(tdd))
	return Status{
		Ok: ok, ActiveChanges: set.active, RankedChanges: set.ranked, Umbrellas: set.umbrellas, Artifacts: []ArtifactStatus{}, Vcs: v,
		Tasks: noTasks(), Next: next, Notes: notes, StrictTdd: tdd, Projects: resolved.Projects,
	}
}

// StatusOf is the status of a change under root, selected per "Change
// selection": the change named (name nil: none named), else the umbrella
// the branch names; else the only active one that is no umbrella, unless
// the branch carries a small change of its own and that one is unrelated
// (not named by the branch, not edited, not touched by its commits; T288);
// then, among several, the one the branch names, the edited one, the lane's,
// and the branch's own small change. Several left undecided are ranked
// (RankChanges) and none is selected: a hook acts on the selected change,
// so a guess would act on the wrong one. The error is a file that exists
// and cannot be read.
func StatusOf(root string, name *string) (Status, error) {
	s, err := selectStatus(root, name)
	if err != nil {
		return s, err
	}
	// The project's worktree_per_change (T85a): reported only when true, an
	// invalid value noted.
	on, note := lddconfig.WorktreePerChangeOf(root)
	s.WorktreePerChange = on
	if note != "" {
		s.Notes = append(s.Notes, note)
	}
	// What archived changes leave behind (T80b, T347): named; a main
	// session's start removes it (CleanArchived), never status.
	if s.Vcs.State == vcs.Ready() {
		g := gitReads{}
		if s.Change != nil && s.Branch == "" {
			if s.Archived = archivedHere(g, root, *s.Change); s.Archived != "" {
				s.Notes = append(s.Notes, "change "+typed.Shown(*s.Change)+" is archived on the default branch ("+s.Archived+"): this checkout still has it active, but nothing of it is open")
			}
		}
		s.Cleanup = planCleanup(g, root, nil)
		for _, c := range s.Cleanup {
			s.Notes = append(s.Notes, c.Note())
		}
	}
	return s, nil
}

func selectStatus(root string, name *string) (Status, error) {
	v, err := statusVocab()
	if err != nil {
		return Status{}, err
	}
	active, err := activeChanges(root)
	if err != nil {
		return Status{}, err
	}
	tdd, err := lddconfig.StrictTddFor(root)
	if err != nil {
		return Status{}, err
	}
	resolved, err := discover.ProjectsFor(root)
	if err != nil {
		return Status{}, err
	}
	state := vcs.State(root)
	// One reading: the change's selection, its route, and its slice share the diff.
	g := gitReads{}
	candidates, umbrellas := splitUmbrellas(root, active)
	set := changeSet{active: active, ranked: []string{}, umbrellas: umbrellas}
	derive := func(change, branch string) (Status, error) {
		st, err := g.derive(root, change, branch, tdd, resolved, state)
		st.Umbrellas = umbrellas
		return st, err
	}
	branchNamed := ""
	if name == nil && len(umbrellas) > 0 {
		branchNamed = BranchChange(root, active)
	}
	switch {
	case name != nil:
		if !slices.Contains(active, *name) {
			// The change the branch names when it has no folder.
			if fl, branch := g.folderless(root); fl == *name {
				return derive(*name, branch)
			}
			return idle(false, v.selectChange, filepath.Join(changesOf(root), *name)+"/ does not exist or is not an active change", set, tdd, resolved, state), nil
		}
	case slices.Contains(umbrellas, branchNamed):
		// An umbrella is selected only when named: by the caller, or by the branch.
		name = &branchNamed
	case len(candidates) == 1:
		// The only active change, unless the branch carries a small change of
		// its own and this one is unrelated to it: not named by the branch,
		// not edited, not touched by the branch's commits (T288, S4).
		if fl, branch := g.folderless(root); fl != "" && BranchChange(root, candidates) == "" && EditedChange(root, candidates) == "" && g.laneChange(root, candidates) == "" {
			return derive(fl, branch)
		}
		name = &candidates[0]
	case BranchChange(root, candidates) != "":
		// Several are active and the branch names one: the session's change,
		// the one the jhon shell, the dashboard, and an agent all mean.
		name = new(BranchChange(root, candidates))
	case EditedChange(root, candidates) != "":
		// A branch or worktree that names none, editing one: the change just
		// planned or checked off there, before any commit says so.
		name = new(EditedChange(root, candidates))
	case g.laneChange(root, candidates) != "":
		// A lane worktree (chore/tst-common working on
		// test-suite-tidyup-common): the branch names none, its own commits do.
		name = new(g.laneChange(root, candidates))
	case len(candidates) > 1:
		// Several are active and none is the branch's, edited, or the lane's:
		// a branch with code changes and no folder names a small change of
		// its own, as `jhon status <change>` selects it (T288).
		if fl, branch := g.folderless(root); fl != "" {
			return derive(fl, branch)
		}
		set.ranked = RankChanges(root, candidates)
		return idle(false, v.selectChange, fmt.Sprintf("%d active changes; name one: %s", len(candidates), strings.Join(set.ranked, ", ")), set, tdd, resolved, state), nil
	default:
		// No folder, on a branch with code changes: the branch names a small change.
		if fl, branch := g.folderless(root); fl != "" {
			return derive(fl, branch)
		}
		if len(umbrellas) > 0 {
			return idle(true, v.startChange, "no change in progress; umbrella: "+strings.Join(umbrellas, ", ")+" ("+v.startChange+": "+umbrellaHow+")", set, tdd, resolved, state), nil
		}
		// The branch would name a change with no file of its own yet (T84).
		if note := FolderlessPendingNote(root); note != "" {
			s := idle(true, v.startChange, "no active change under "+changesOf(root)+"/; before you finish, start one (tasks.md) and record a run (`jhon executions run`)", set, tdd, resolved, state)
			s.Notes = append(s.Notes, note)
			return s, nil
		}
		// Outside git no branch can carry a small change: it starts as its
		// folder, and git waits for the owner's consent (T288, L10 A7).
		if state.State == vcs.None() {
			return idle(true, v.startChange, NoGitStartNote(changesOf(root)), set, tdd, resolved, state), nil
		}
		// In a workspace member, a change is the primary's, and its runs
		// are recorded from the primary (T328).
		if ws := workspace.Of(root); ws.Role == workspace.Member && ws.Name != "" {
			// On the branch of an active change of the primary's, that
			// change's own run, not the branch to make.
			if b, _ := g.git(root, "branch", "--show-current"); jscompat.Trim(b) != "" {
				c := execution.ChangeOfBranch(jscompat.Trim(b))
				if st, err := os.Stat(filepath.Join(ws.Primary, execution.ChangesOf(ws.Primary), c)); c != "archive" && !strings.HasPrefix(c, ".") && err == nil && st.IsDir() {
					run := "jhon executions run " + typed.Change(c) + " --repo " + typed.Word(ws.Name)
					s := idle(true, v.startChange, "on branch "+jscompat.Trim(b)+" here, named after the primary's change "+c+" (its folder is in "+ws.Primary+"): its runs are recorded from the primary: "+typed.Code(run, c, ws.Name)+" while its new test fails (RED), then again once it passes (GREEN)", set, tdd, resolved, state)
					s.Command = "from the primary " + run
					return s, nil
				}
			}
			s := idle(true, v.startChange, MemberStartNote(ws.Primary, ws.Name), set, tdd, resolved, state)
			s.Command = MemberStart(ws.Name)
			return s, nil
		}
		// On the default branch, the exact commands a small change starts
		// with; start-change is no command (T146g G1).
		s := idle(true, v.startChange, StartNote(changesOf(root)), set, tdd, resolved, state)
		s.Command = SmallStart
		return s, nil
	}
	return derive(*name, "")
}

// BranchChange is the active change the checked-out branch names, the
// longest when several do (feat/abc-process-exercises names
// abc-process-exercises over abc-process), or "" when none does or there is
// no branch. A slash names a dash: fix/tenant-caches names fix-tenant-caches.
func BranchChange(root string, active []string) string {
	out, err := project.ReadGitCmd(root, "branch", "--show-current").Output()
	branch := strings.TrimSpace(string(out))
	if err != nil || branch == "" {
		return ""
	}
	return branchNames(branch, active)
}

// branchNames is the change of changes branch names, by BranchChange's
// rule, or "".
func branchNames(branch string, changes []string) string {
	dashed := strings.ReplaceAll(branch, "/", "-")
	best := ""
	for _, c := range changes {
		if (strings.Contains(branch, c) || strings.Contains(dashed, c)) && len(c) > len(best) {
			best = c
		}
	}
	return best
}

// EditedChange is the one active change with uncommitted files (modified,
// deleted, or untracked under its directory), or "" when none or several
// have them, or git cannot say.
func EditedChange(root string, active []string) string {
	out, ok := riskGit(root, "ls-files", "--modified", "--others", "--exclude-standard", "--", changesOf(root))
	if !ok {
		return ""
	}
	edited := ""
	for _, f := range nonEmpty(out) {
		parts := strings.Split(strings.TrimPrefix(f, changesOf(root)+"/"), "/")
		if len(parts) < 2 || !slices.Contains(active, parts[0]) || parts[0] == edited {
			continue
		}
		if edited != "" {
			return ""
		}
		edited = parts[0]
	}
	return edited
}

// laneChange is the active change the branch's own commits touched last,
// the commits since it left the default branch, or "" on the default branch
// itself or when they touched none.
func (g gitReads) laneChange(root string, active []string) string {
	top, _ := g.git(root, "rev-parse", "--show-toplevel")
	base, label, ok := g.baseOf(jscompat.Trim(top), nil)
	if !ok || label == "HEAD" {
		return ""
	}
	out, _ := g.git(root, "log", "--format=", "--name-only", base+"..HEAD", "--", changesOf(root))
	for _, f := range nonEmpty(out) {
		if parts := strings.Split(strings.TrimPrefix(f, changesOf(root)+"/"), "/"); len(parts) > 1 && slices.Contains(active, parts[0]) {
			return parts[0]
		}
	}
	return ""
}
