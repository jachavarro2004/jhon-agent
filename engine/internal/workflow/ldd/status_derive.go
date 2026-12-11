package ldd

import (
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/lddconfig"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/requirements"
)

// derive is the status of change; branch names it when it has no folder.
func (g gitReads) derive(root, change, branch string, tdd lddconfig.StrictTdd, resolved discover.ResolvedProjects, state vcs.Vcs) (Status, error) {
	v := sv()
	lay := layout.For(root)
	rel := filepath.Join(changesOf(root), change)
	dir := filepath.Join(root, rel)
	var readErr error
	read := func(f string) *string {
		p := filepath.Join(dir, f)
		if readErr != nil || !project.Exists(p) {
			return nil
		}
		b, err := boundedfile.ReadFile(p)
		if f == lay.Tasks() {
			// As the route reads it (ReadTasks: 4 MiB, no link followed),
			// so status and deliver check agree (L149 A4).
			b, err = ReadTasks(p)
		}
		if err != nil {
			readErr = err
			return nil
		}
		return new(string(b))
	}
	proposal := read("proposal.md")
	tasksSrc := read(lay.Tasks())
	verifySrc := read("verify-report.md")
	evidenceSrc := read(evidenceFile)
	if readErr != nil {
		return Status{}, readErr
	}
	specFileList, err := specFiles(lay, dir)
	if err != nil {
		return Status{}, err
	}
	specs := make([]string, len(specFileList))
	for i, f := range specFileList {
		specs[i] = f[1]
	}
	exploration, research := read("exploration.md"), read("research.md")
	if readErr != nil {
		return Status{}, readErr
	}
	specsState, err := SpecsState(lay, specs)
	if err != nil {
		return Status{}, err
	}
	design := read("design.md")
	if readErr != nil {
		return Status{}, readErr
	}
	evidenceState := v.done
	if evidenceSrc == nil {
		evidenceState = v.missing
	}
	artifacts := []ArtifactStatus{
		{Artifact: "exploration.md", State: ExplorationState(exploration)},
		{Artifact: "research.md", State: ResearchState(research)},
		{Artifact: "proposal.md", State: ProposalState(proposal)},
		{Artifact: "specs/", State: specsState},
		{Artifact: "design.md", State: DesignState(design)},
		{Artifact: "tasks.md", State: TasksState(lay, tasksSrc)},
		{Artifact: evidenceFile, State: evidenceState},
		{Artifact: "verify-report.md", State: VerifyState(verifySrc)},
	}
	for i := range artifacts {
		artifacts[i].Path = filepath.Join(rel, strings.TrimSuffix(artifacts[i].Artifact, "/"))
	}
	st := func(a string) string {
		return artifacts[slices.IndexFunc(artifacts, func(x ArtifactStatus) bool { return x.Artifact == a })].State
	}
	tasks := ProgressOf(lay, tasksSrc)
	notes := append([]string{}, slices.Concat(vcsNotes(state), resolved.Notes, tdd.Notes, tddNotes(tdd))...)
	directory, shown := &rel, artifacts
	if branch != "" {
		notes = append([]string{folderlessNote(change, branch)}, notes...)
		// No folder holds them: its record is its runs.
		directory, shown = nil, []ArtifactStatus{}
	}

	// A spec at another heading depth reads as partial; the note says why.
	for _, f := range specFileList {
		if m := requirements.HeadingDepthMismatch(f[1]); m != nil {
			notes = append(notes, fmt.Sprintf("%s line %d is a level %d %s: heading; the contract expects level %d, so compose will refuse it",
				filepath.Join(rel, lay.DeltaSpecs(), f[0]), m.Line, m.Found, m.Kind, m.Expected))
		}
	}

	// Out-of-repo edit targets in unchecked tasks: a note; the write guard asks.
	repo := project.Resolve("", root)
	for _, t := range tasks.Unchecked {
		for _, p := range outOfRepo(t, repo) {
			notes = append(notes, fmt.Sprintf("a task edits `%s`, outside the repository: \"%s\"", p, t))
		}
	}

	// What the adaptive flow asks of the intent, the tasks, the tests, and the verification.
	notes = append(notes, ProposalNotes(proposal)...)
	notes = append(notes, TasksNotes(lay, tasksSrc)...)
	if len(specs) > 0 {
		coverage, err := ScenarioCoverage(lay, specs, testFiles(root))
		if err != nil {
			return Status{}, err
		}
		if coverage.Covered < coverage.Total {
			quoted := make([]string, len(coverage.Uncovered))
			for i, n := range coverage.Uncovered {
				quoted[i] = strconv.Quote(n)
			}
			notes = append(notes, fmt.Sprintf("scenarios named by a test: %d/%d; not yet: %s", coverage.Covered, coverage.Total, strings.Join(quoted, ", ")))
			if note := copiesNote(root, specFileList, coverage); note != "" {
				notes = append(notes, note)
			}
		}
	}
	if verifySrc != nil {
		notes = append(notes, VerifyNotes(*verifySrc, recordedRuns(root, change))...)
	}

	// A verification that does not record a pass.
	if verifySrc != nil && st("verify-report.md") == v.partial {
		verdict := ReportVerdict(*verifySrc)
		if verdict == "" {
			verdict = "none"
		}
		notes = append(notes, "verify-report.md does not report a passing verdict (verdict "+verdict+")")
	}

	route := g.routeAt(root)
	// The slice in progress over the advisory size is said, never refused.
	if route != nil {
		size := g.sliceLines(root, change, *route)
		route.Slice = &size
		if size.Over() {
			notes = append(notes, size.Note())
		}
		if n := g.dataReachNote(root, change, false); n != "" {
			notes = append(notes, n)
		}
		route.Reviews = ReviewsOf(root, []string{change}, *route)
	}
	notes = append(notes, RenamedReviews(root)...)
	notes = append(notes, AcceptedNotes(root, change)...)
	var needs *Needs
	if route != nil {
		n := g.needsOf(root, *route)
		needs = &n
	}
	// Without a design on the route, the intent lives in tasks.md.
	if route != nil && !route.Design && tasksSrc != nil && section(*tasksSrc, "Intent") == nil {
		notes = append(notes, "tasks.md has no ## Intent: state why and the acceptance criteria verify checks against")
	}

	// The suggestion: the phase after the furthest one whose output exists.
	// Earlier gaps never hold it back.
	r := v.routed
	propose, spec, designPhase, tasksPhase, apply, verify, archive := r[0], r[1], r[2], r[3], r[4], r[5], r[6]
	// A design is optional: it is suggested only when the route asks for
	// one. A route that asks for none is not suggested a proposal either,
	// unless one exists (the guard refuses neither): they drop out of the
	// order.
	var unrouted []string
	if route == nil || !route.Design {
		unrouted = []string{designPhase}
	}
	if route != nil && !route.Design && (proposal == nil || needs != nil && !needs.Proposal) {
		unrouted = append(unrouted, propose)
	}
	// tasks.md and a spec delta are suggested only when the change needs
	// them (NeedsOf, T31), unless written. A change that needs no tasks.md
	// has applied once its RED before GREEN is on record: TDD always goes.
	tests, err := execution.ReadLastRun(root, change)
	if err != nil {
		return Status{}, err
	}
	// Workspace members' RED before GREEN (repos.<name>) count as the
	// primary's (T223), read per member as a member's merge check reads
	// them (`jhon archive` notes what this lacks, T337) (ChangeRedBeforeGreen, T331, L286, L288): tests
	// says so, a member's run standing in when the primary has none of its
	// own. lacking are the members that owe their own and have none.
	memberRedGreen, lacking, stale := ChangeRedBeforeGreen(root, change)
	if memberRedGreen {
		if tests == nil {
			if member, name := execution.MemberRedBeforeGreen(root, change); member != nil {
				tests = &execution.LastRun{Timestamp: member.Timestamp, Passed: member.Passed, Complete: member.Complete,
					Scope: "repos." + name, Tree: member.WorkingTree, Dirty: member.Dirty(), Clean: !member.Dirty()}
			}
		}
		if tests != nil {
			tests.RedBeforeGreen = true
		}
	}
	redGreen := tests != nil && tests.RedBeforeGreen
	behaviour := route == nil || route.Behaviour
	tddOnly := needs != nil && !needs.Tasks && st("tasks.md") == v.missing
	// A change that alters no behaviour has applied once a file outside its
	// record differs from the base or is new (T96, L537): a record alone
	// (an exploration, a proposal) has applied nothing.
	appliedNothing := route != nil && !behaviour && !g.changedOutsideRecord(root)
	if needs != nil && !needs.Spec && st("specs/") == v.missing {
		unrouted = append(unrouted, spec)
	}
	if tddOnly {
		unrouted = append(unrouted, tasksPhase)
	}
	// Verify is suggested only when it is due: on the verified route, or
	// when review_required names it (ReviewsOf). Without a route, status
	// cannot tell, and suggests it as before.
	verifyDue := route == nil || slices.ContainsFunc(route.Reviews, func(x Review) bool { return x.Review == ReviewChecker })
	if !verifyDue {
		unrouted = append(unrouted, verify)
	}
	produced := map[string]bool{
		propose:     st("proposal.md") == v.done,
		spec:        st("specs/") == v.done,
		designPhase: st("design.md") == v.done,
		tasksPhase:  st("tasks.md") == v.done,
		apply:       st("tasks.md") == v.done && tasks.Finished() || tddOnly && (redGreen || !behaviour && !appliedNothing),
		verify:      st("verify-report.md") == v.done,
		archive:     false,
	}
	furthest := -1
	for i, p := range r {
		if produced[p] {
			furthest = i
		}
	}
	for furthest+1 < len(r)-1 && slices.Contains(unrouted, r[furthest+1]) {
		furthest++
	}
	// A failing report sends the suggestion back to verify; unchecked tasks
	// or an outline slice, to apply.
	next := r[min(furthest+1, len(r)-1)]
	if next == archive && verifyDue && !produced[verify] {
		next = verify
	}
	if (next == verify || next == archive) && st("tasks.md") == v.done && !tasks.Finished() {
		next = apply
	}
	// A delivered slice is followed by tasking the next one, with what it taught.
	if plan := SliceToPlan(tasks); next == apply && plan != nil {
		next = tasksPhase
		notes = append(notes, *plan+" is next: write its spec delta and tasks, and revise the slices after it")
	}
	// The current slice is only an outline: its tasks are written before any
	// builder applies it (S7 R4). A note, as every status note is; route-guard
	// stops only the launch (OutlineSlice).
	if next == tasksPhase {
		if name := currentOutline(tasks); name != "" {
			notes = append(notes, SliceNoun(name)+" has no tasks: write them before apply")
		}
	}
	// Never suggest archive where `jhon archive` refuses (T223): before the
	// change's RED before GREEN, unless it alters no behaviour and its diff
	// against the default branch is not empty (noBehaviourApplied, the
	// route that records no tests by design); an empty diff, after its merge
	// or before anything is applied, earns no exemption. A change with no
	// folder has nothing to archive: only one that alters behaviour waits.
	// An umbrella is split, never applied (T37): it owes no RED before GREEN.
	umbrella := branch == "" && IsUmbrella(root, change)
	owesRedGreen := !redGreen && !umbrella && (behaviour || branch == "" && !g.noBehaviourApplied(root, route))
	if next == archive && owesRedGreen {
		next = apply
	}
	// A small change (T146 FA2): no folder, and its record needs no tasks.md
	// (one component, under the advisory size, not high risk).
	small := branch != "" && needs != nil && !needs.Tasks
	if next == apply && owesRedGreen && (tddOnly || st("tasks.md") == v.done && tasks.Finished()) {
		hint := RedGreenHint(change)
		if small {
			hint = SmallRedGreen
		}
		if len(lacking) > 0 {
			hint = memberRedGreenHint(change, lacking)
		}
		if s := staleWords(root, stale); s != "" {
			hint += ". " + s
		}
		notes = append(notes, "no RED before GREEN on record for "+change+": "+hint)
	}
	if next == apply && appliedNothing {
		notes = append(notes, "nothing applied yet for "+change+": no file outside "+layout.For(root).Dir()+"/ differs from the base or is new; apply the change (one that alters behaviour starts with its failing test)")
	}
	// A light verify at slice close (T31.5): asked on a route that alters
	// behaviour, short of verified, whose RED before GREEN run is newer than
	// its last light verify. A note; next stays as computed.
	// A small change keeps none (T146g G3).
	lightRoute := route != nil && route.Behaviour && route.Level != RouteVerified && !small
	if lightRoute && execution.LightVerifyDue(tests) {
		notes = append(notes, "light verify due for "+change+": its GREEN run is newer than its last light verify; launch the `jhon-checker` agent in light mode (read the diff and the tests, run the focused tests), which records "+typed.Code("jhon executions verify "+typed.Change(change)+" --verdict pass|fail", change))
	}
	// A folder is archived only once a light verify passed the tested tree.
	if next == archive && branch == "" && lightRoute && !execution.LightVerified(root, change) {
		next = verify
	}
	// An umbrella is split into changes, never archived nor applied (T37).
	if umbrella {
		next = v.startChange
		notes = append([]string{change + " is an umbrella (" + v.startChange + "): " + umbrellaHow}, notes...)
	}
	if next == archive && branch != "" {
		next = Merge()
		notes = append(notes, "nothing to archive: "+change+" has no folder; deliver it with a PR or commit whose text says what was asked")
	}

	// A base git cannot name (a shallow repository, T318 B1) is not HEAD:
	// the change cannot be read, so neither applying more of it nor
	// archiving it is next; the check is, once the fix (the first note, the
	// command) has run.
	unreadable := g.baseUnreadable(root)
	if unreadable != "" && (next == archive || next == apply) {
		next = verify
	}

	// The route rises with the diff: a proposal and a design it asks for
	// are due now, not when a later session reads the project's rules.
	if route != nil && route.Design && (st("proposal.md") != v.done || st("design.md") != v.done) {
		notes = append(notes, "the route asks for a proposal and a design now ("+strings.Join(route.Spans, ", ")+"): write them before the next slice")
	}

	// The exact next command, the name filled in (T146, L1211): the run that
	// records RED and GREEN, or the delivery check.
	command := ""
	switch {
	case next == apply && behaviour && !redGreen && small:
		// T146h L4: the small path's run is the bare one, twice.
		command = "jhon executions run"
	case next == apply && owesRedGreen && (tddOnly || st("tasks.md") == v.done && tasks.Finished()):
		base := g.baseName(root)
		command = "jhon executions run " + typed.Change(change)
		if base != "" {
			command += " --affected " + typed.Word(base)
		}
		if _, bad := typed.Unfit(change, base); bad {
			command = ""
		}
	case next == Merge() && branch != "":
		command = "jhon deliver check " + typed.Change(change)
		if !typed.Typable(change) {
			command = ""
			break
		}
		if vcs.CandidateOf(root, execution.ChangeRecordPaths(root, change)).Clean != true {
			command += "  (once the tested tree is committed)"
		}
	}
	if small {
		notes = append(notes, SmallChangeNote(change))
	} else {
		// T146h T1: a change that is not small reads the full context first.
		notes = append([]string{NotSmallNote()}, notes...)
	}
	if unreadable != "" {
		notes = append([]string{unreadable}, notes...)
		command = BaseFix(root)
	}

	return Status{
		Ok: true, Change: &change, Directory: directory, Artifacts: shown, Tasks: tasks, Next: next, Command: command, Notes: notes,
		Tests: tests, StrictTdd: tdd, Projects: resolved.Projects, Vcs: state, Route: route, Needs: needs, Branch: branch,
	}, nil
}

// sliceMention matches a slice a brief names: `Slice 1`, `Slice-1` and
// `Slice 01` alike, however its heading spells the rest.
var sliceMention = lazyregexp.New(`(?i)\bslice[\s_-]+0*(\d+)\b`)

// OutlineSlice is the slice a jhon-builder may not be launched for (S7 R1,
// L5): the current slice of tasks when it holds no task yet, an outline, and
// the launch is for it. ok is false when the launch is no outline's: the
// current slice holds a task, tasks.md names no slice, or the brief names a
// slice that has tasks and not the outline. The carve-out is the owner's
// (L6): a builder whose brief names a slice that has tasks, a done slice's
// remediation, passes; one whose brief also names the outline slice is a
// launch for the outline (B1). The record is never refused; this stops the
// launch, as LDD asks the tasks be written before applying the slice.
func OutlineSlice(tasks TaskProgress, brief string) (slice string, ok bool) {
	name := currentOutline(tasks)
	if name == "" {
		return "", false
	}
	if number, ok := sliceNumberOf(name); ok && slices.Contains(namedSlices(brief), number) {
		return name, true
	}
	if namedTaskedSlice(brief, tasks) {
		return "", false
	}
	return name, true
}

// SliceNoun is a slice's name as a message says it: its `Slice <n>`, the
// title a heading writes after the colon left out.
func SliceNoun(name string) string {
	noun, _, _ := strings.Cut(name, ":")
	return strings.TrimSpace(noun)
}

// sliceNumberOf is the number a slice's name carries: `Slice 3: x` is 3.
func sliceNumberOf(name string) (int, bool) {
	number := sliceNumber.FindStringSubmatch(name)
	if number == nil {
		return 0, false
	}
	n, err := strconv.Atoi(number[1])
	return n, err == nil
}

// namedSlices is the number of every slice brief names.
func namedSlices(brief string) []int {
	var out []int
	for _, m := range sliceMention.FindAllStringSubmatch(brief, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// currentOutline is the name of the current slice of tasks when it holds no
// task yet: an outline; "" otherwise.
func currentOutline(t TaskProgress) string {
	if t.Current == nil {
		return ""
	}
	if i := slices.IndexFunc(t.Slices, func(s SliceProgress) bool { return s.Name == *t.Current }); i >= 0 && t.Slices[i].Outline {
		return t.Slices[i].Name
	}
	return ""
}

// namedTaskedSlice is whether brief names a slice of tasks that holds at
// least one task: the builder is launched for that slice, not for the
// outline's.
func namedTaskedSlice(brief string, tasks TaskProgress) bool {
	named := namedSlices(brief)
	return slices.ContainsFunc(tasks.Slices, func(s SliceProgress) bool {
		n, ok := sliceNumberOf(s.Name)
		return ok && s.Total > 0 && slices.Contains(named, n)
	})
}

// baseName is how a command names the base the change in root is measured
// from: the ref baseOf names it by, else, when the branch has no commit of
// its own yet, the default branch at that commit, else the commit; "" when
// there is none.
func (g gitReads) baseName(root string) string {
	commit, label, ok := g.baseOf(root, nil)
	if !ok {
		return ""
	}
	if label != "HEAD" {
		return label
	}
	for _, ref := range g.defaultBranches(root) {
		if c, ok := g.git(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); ok && jscompat.Trim(c) == commit {
			return ref
		}
	}
	return commit
}
