package audit

import (
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	grantstore "github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// delivered-untested (contracts/ldd.md, "Delivery"), and the test
// runs, ready checks, and risk reads the outcomes also count.

// RunVerdict is whether a recorded run passed, and why not: a failed or
// timed-out project, an incomplete run, a start on a tree that was not
// clean, or a tree changed during the run. Its tests may all have passed in
// the last three. why is "" for a pass.
func RunVerdict(statuses []string, clean, dirty, complete bool) (passed bool, why string) {
	var bad []string
	for _, x := range statuses {
		if x != "pass" {
			bad = append(bad, x)
		}
	}
	switch {
	case len(statuses) == 0:
		why = "it ran no project"
	case len(bad) > 0:
		why = fmt.Sprintf("%d of %d project(s) %s", len(bad), len(statuses), strings.Join(uniq(bad), " or "))
	case !complete:
		why = "it did not complete"
	case !clean:
		why = "its tests passed, but it started on a working tree with uncommitted changes, so the tested tree is not a commit's"
	case dirty:
		why = "its tests passed, but the tree changed during the run"
	}
	return why == "", why
}

// DeliveryNotes counts the delivery notes route-guard gave since since (the
// zero time: every one), by rule (T272): each a commit or a PR that ran
// with a step of LDD missing, which the merge gate then held.
func DeliveryNotes(since time.Time) map[string]int {
	readTree(grantstore.NotedFile())
	out := map[string]int{}
	for _, n := range grantstore.NotedCalls() {
		if t, ok := isodate.Parse(n.At); since.IsZero() || ok && !t.Before(since) {
			out[n.Rule]++
		}
	}
	return out
}

// checkDeliveredUntested is delivered-untested (contracts/ldd.md,
// "Delivery"). A push, a merge into the default branch (MergesToDefault),
// or a deploy or a release (DeliveryCommand) whose result is not an error,
// delivers change X: the agent's change, or for a call with none, the
// change the agent's last `jhon executions run` or `jhon deliver check`
// named since the session was last resumed (Session.Resumes). Against X's test runs and ready checks recorded before it, in the
// transcript or on disk:
//
// Identity is the tree. The delivered tree is the pushed commit's, when a
// run or a check before it names that commit; else the last tree a run or
// a check observed before it. A ready check or a passing run counts only
// for that tree, and a failed run of that tree voids every earlier one. A
// direct test command that exited 0 counts as a passing run of an unknown
// tree, unless a write tool changed its transcript's tree after it.
//
//   - no passing run and no ready check is the breach (delivery/tested-revision);
//   - a deploy or a release with no ready check that names an immutable
//     artifact by digest is the breach too;
//   - a passing run, with no ready check and no pushed commit that is the
//     run's commit, is a suspect (delivery/same-tree, heuristic);
//   - a delivery that `jhon risk` read as high before it, with no independent
//     verification by then and no ready check that read the tier, is a
//     suspect (delivery/high-risk-verified, heuristic).
//
// A `gh pr merge <pr>` with no agent's change is the change its PR's branch
// or worktree names (prRefs.changeOf, then the worktree the merge itself
// cds into), among the changes the session names; with no such evidence,
// the change last named. A merge whose PR's CI reported green before it,
// with no push after, is tested whether or not a change is tied to it; any
// other delivery no change can be tied to is indeterminate. One finding per agent, change, and action. A delivery the owner authorized, under a live
// grant of its class for its project, is a note, not a finding.
func checkDeliveredUntested(s *Session, seen evidence, emit emitFunc, notes *[]string) {
	grants := ownerGrants(s)
	// rewritten is whether a direct run's transcript was written by a write tool after it, up to until.
	rewritten := func(r testRun, until float64) bool {
		return slices.ContainsFunc(seen.writes[r.direct], func(w string) bool { return dateParse(w) > dateParse(r.at) && dateParse(w) <= until })
	}
	type disk struct {
		runs   []testRun
		checks []readyCheck
	}
	cache := map[string]disk{}
	var changes []string
	for _, t := range s.transcripts() {
		for _, e := range t.Entries {
			for _, u := range e.ToolUses {
				if u.named != "" {
					addOnce(&changes, u.named)
				}
			}
		}
	}
	for _, a := range s.Subagents {
		if a.change != "" {
			addOnce(&changes, a.change)
		}
	}
	evidenceOf := func(change string) ([]testRun, []readyCheck) {
		d, ok := cache[change]
		if !ok {
			d.runs, d.checks = diskEvidence(change, changeRoots(s, change))
			cache[change] = d
		}
		var runs []testRun
		for _, r := range seen.runs {
			if r.change == change {
				runs = append(runs, r)
			}
		}
		var checks []readyCheck
		for _, c := range seen.checks {
			if c.change == change {
				checks = append(checks, c)
			}
		}
		return append(runs, d.runs...), append(checks, d.checks...)
	}
	for i, t := range s.transcripts() {
		own := s.own(i)
		type done struct {
			r ToolResult
			e *Entry
		}
		results := map[string]done{}
		for _, e := range t.Entries {
			for _, r := range e.ToolResults {
				results[r.ID] = done{r, e}
			}
		}
		reportedKey := map[string]bool{}
		named := ""
		resumes := 0
		for _, e := range t.Entries {
			// A resume ends the sitting the change was named in.
			for ; i == 0 && resumes < len(s.Resumes) && s.Resumes[resumes] < e.Line; resumes++ {
				named = ""
			}
			for _, u := range e.ToolUses {
				command, ok := strProp(u.Input, "command")
				if u.Name != "Bash" || !ok {
					continue
				}
				if n := u.named; n != "" {
					named = n
				}
				kind := "merge"
				if !MergesToDefault(command) {
					kind = DeliveryCommand(command)
				}
				d, ok := results[u.ID]
				if kind == "" || !ok || d.r.IsError {
					continue
				}
				// `jhon publish` pushes only the active release, which `jhon sync`
				// built from the committed HEAD after its tests passed: the
				// delivered revision is the tested one by construction.
				if Publishes(command) {
					continue
				}
				if g := liveGrant(grants, grantCovers[kind], d.e.Timestamp, e.Cwd); g != nil {
					*notes = append(*notes, fmt.Sprintf("%s (%s) %s at %s:%d ran under %s; delivered-untested is not read for it",
						t.Agent, t.AgentType, kind, t.File, e.Line, g.describe()))
					continue
				}
				change := or(own, named)
				if pr := MergedPR(command); own == "" && kind == "merge" && pr != "" {
					refs := seen.refs
					if refs.changeOf(pr, changes) == "" {
						refs = prRefs{worktrees: map[string][]string{}}
						for _, m := range cdInto.FindAllStringSubmatch(command, -1) {
							addTo(refs.worktrees, pr, filepath.Base(m[1]))
						}
					}
					change = or(refs.changeOf(pr, changes), change)
				}
				base := emitted{check: "delivered-untested", transcript: t.File, line: e.Line, agent: t.Agent, agentType: t.AgentType, evidence: short(command, 120), layout: byBase}
				key := change + ":" + kind
				if change == "" {
					key = "null:" + kind
				}
				if reportedKey[key] {
					continue
				}
				deliveredAt := dateParse(d.e.Timestamp)
				before := func(x string) bool { return dateParse(x) <= deliveredAt }
				// A merged PR whose CI reported every check green after the last
				// push is a tested delivery: the CI ran on what is merged, whether
				// or not a change can be tied to it.
				if pr := MergedPR(command); kind == "merge" && pr != "" && slices.ContainsFunc(seen.ci, func(g ciGreen) bool {
					return g.pr == pr && before(g.at) && !slices.ContainsFunc(seen.pushes, func(p string) bool { return dateParse(p) > dateParse(g.at) && before(p) })
				}) {
					continue
				}
				if change == "" {
					reportedKey[key] = true
					f := base
					f.severity, f.kind, f.anchor, f.layout = "suspect", "indeterminate", "delivery/same-tree", byBaseKind
					f.message = fmt.Sprintf("a %s no change can be tied to: no launch block or openspec path names one, and no earlier jhon executions run or jhon deliver check in this agent does, so no test run can be read for it", kind)
					emit(f)
					continue
				}
				runs, checks := evidenceOf(change)
				action := "merge"
				if kind == "deploy" || kind == "release" {
					action = kind
				}
				sha := ""
				if kind == "push" {
					sha = pushedCommit(d.r.Text)
				}
				// The commit this delivery delivers, as far as the session shows it:
				// a push's, or for a merge the change's last push before it.
				deliveredCommit := sha
				if kind == "merge" {
					for _, p := range seen.pushedTo {
						if p.change == change && before(p.at) {
							deliveredCommit = p.sha
						}
					}
				}
				var priorRuns []testRun
				for _, r := range runs {
					if before(r.at) {
						if r.next != "" && deliveredCommit != "" && strings.HasPrefix(r.next, deliveredCommit) {
							r = r.asNext()
						}
						priorRuns = append(priorRuns, r)
					}
				}
				slices.SortStableFunc(priorRuns, func(p, q testRun) int { return sign(dateParse(p.at) - dateParse(q.at)) })
				var priorChecks []readyCheck
				for _, c := range checks {
					if before(c.at) && c.action == action {
						priorChecks = append(priorChecks, c)
					}
				}
				tree, known := deliveredTree(sha, priorRuns, priorChecks)
				ofTree := func(trees ...string) bool {
					return !known || !slices.ContainsFunc(trees, func(x string) bool { return x != "" }) || slices.Contains(trees, tree)
				}
				// A failed run of the delivered tree voids the evidence before it.
				var lastRun *testRun
				if known {
					for k := range priorRuns {
						if r := priorRuns[k]; r.direct == "" && r.passed != nil && r.tree == tree {
							lastRun = &priorRuns[k]
						}
					}
				}
				since := math.Inf(-1)
				if lastRun != nil && !*lastRun.passed {
					since = dateParse(lastRun.at)
				}
				var ready []readyCheck
				for _, c := range priorChecks {
					if ofTree(c.tree, c.testedTree) && dateParse(c.at) > since {
						ready = append(ready, c)
					}
				}
				var passing []testRun
				for _, r := range priorRuns {
					if r.passed != nil && *r.passed && ofTree(r.tree) && dateParse(r.at) > since && !(r.direct != "" && rewritten(r, deliveredAt)) {
						passing = append(passing, r)
					}
				}
				var why *emitted
				set := func(anchor, severity, message string) {
					why = &emitted{anchor: anchor, severity: severity, message: message}
				}
				switch {
				case action != "merge" && !slices.ContainsFunc(ready, func(c readyCheck) bool {
					return c.artifact != nil && (ldd.Digest.MatchString(*c.artifact) || (action == "deploy" && ldd.IsCommitArtifact(*c.artifact) && InfraDeploy(command)))
				}):
					set("delivery/tested-revision", "violation", fmt.Sprintf("%s %s runs a %s of %s with no ready `jhon deliver check %s --action %s --artifact <digest>` (or the full commit for an infrastructure deploy) before it: the deploy names no immutable artifact",
						t.AgentType, t.Agent, kind, change, change, action))
				case len(passing) == 0 && len(ready) == 0:
					if !math.IsInf(since, -1) {
						set("delivery/tested-revision", "violation", fmt.Sprintf("%s %s delivers %s (%s) whose tree %s last had a test run that did not pass: %s (%s)",
							t.AgentType, t.Agent, change, kind, tree, or(lastRun.why, "it failed"), lastRun.source))
					} else {
						set("delivery/tested-revision", "violation", fmt.Sprintf("%s %s delivers %s (%s) with no passing test run or ready check of the delivered tree recorded before, in this session or in its execution record",
							t.AgentType, t.Agent, change, kind))
					}
				case len(ready) == 0:
					if sha == "" || !slices.ContainsFunc(passing, func(r testRun) bool { return r.commit != "" && strings.HasPrefix(r.commit, sha) }) {
						what := "passing test run"
						if !slices.ContainsFunc(passing, func(r testRun) bool { return r.direct == "" }) {
							what = "direct passing test command"
						}
						shown := "no pushed commit is shown"
						if sha != "" {
							shown = "the pushed commit " + sha + " is no tested commit"
						}
						set("delivery/same-tree", "suspect", fmt.Sprintf("%s %s delivers %s (%s) after a %s, but nothing ties the delivered revision to the tested tree: no ready jhon deliver check, and %s",
							t.AgentType, t.Agent, change, kind, what, shown))
					}
				}
				// orchestrator.md "Risk": a high tier is delivered after an independent verification.
				var risk *riskRead
				for k, x := range seen.risks {
					if x.change == change && before(x.at) {
						risk = &seen.risks[k]
					}
				}
				if why == nil && risk != nil && risk.tier == "high" && !slices.ContainsFunc(ready, func(c readyCheck) bool { return c.risked }) && !verifiedBefore(s, change, d.e.Timestamp) {
					set("delivery/high-risk-verified", "suspect", fmt.Sprintf("%s %s delivers %s (%s) after jhon risk read it as high (%s), with no independent verification before it: no jhon-checker agent ran for it, and no verify-report.md stating verdict: pass was written",
						t.AgentType, t.Agent, change, kind, risk.source))
				}
				if why == nil {
					continue
				}
				// A ready check made after the delivery is no evidence for it (T220 S3): say so where one exists.
				if i := slices.IndexFunc(checks, func(c readyCheck) bool { return c.action == action && dateParse(c.at) > deliveredAt }); i >= 0 {
					moved := "the move"
					if action != "merge" {
						moved = "the " + kind
					}
					why.message += fmt.Sprintf("; the ready check at %s came after %s: a check made after it is no evidence for it", checks[i].at, moved)
				}
				reportedKey[key] = true
				f := base
				f.severity, f.anchor, f.message = why.severity, why.anchor, why.message+` (contracts/ldd.md, "Delivery")`
				emit(f)
			}
		}
	}
}
