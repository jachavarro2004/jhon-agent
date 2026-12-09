package ldd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

// This file is `jhon deliver check` (contracts/ldd.md,
// "Delivery"): an advisory reading an agent or the owner runs before
// delivering. Is the revision about to be delivered the revision that was
// tested? It is ready when the working tree is clean and HEAD's tree is the
// tree of the change's last passing test run (`jhon executions run`): a
// complete run, with at least one execution and every one passing, that was
// not disturbed while it ran. A deploy or a release also names the immutable
// artifact it ships, by digest; a mutable tag is refused, since it can name
// another build tomorrow. An infrastructure deploy (CDK, Terraform) has no
// image to digest: it names the full commit it deploys from, which must be
// the tested HEAD. A change with delta specs is ready only when a test
// names each of their scenarios (ScenarioCoverage, as `jhon status` counts).
//
// Identity is the tree, never the commit: a squash or a rebase that yields
// the same tree is the same revision. The change's own record files
// (verify-report.md, the execution record, a delivery.json an earlier jhon
// wrote there) are written after the run and never count as a difference,
// committed or not; a ready check writes its delivery.json outside the work
// tree (DeliveryRecord), so it leaves the tree clean. Nor does any
// other committed file under the change's own folder (tasks.md, the proposal, the
// design, the spec deltas): the change's record, never project input, as
// `--affected` reads it (T150). Another change's folder still counts.
//
// A high-risk change (risk.go) also carries an independent verification
// (verification.go): a verify-report.md stating `verdict: pass`. A Prism review
// review leaves no record, so it cannot stand in for one.

// actions are the deliver_action values, merge first, on first use.
var actions = sync.OnceValue(func() []string { return contract.MustVocabulary("deliver_action", 3) })

// Actions are the delivery actions: merge, deploy, release.
func Actions() []string { return actions() }

// Merge is the default action, the one that ships no artifact.
func Merge() string { return actions()[0] }

// DeliveryFile is the name of the record a ready check writes (DeliveryRecord).
const DeliveryFile = "delivery.json"

// DeliveryRecord is where a ready check of change records itself: under
// the git common dir of the repository holding root,
// jhon/changes/<change>/delivery.json, outside every work tree, so a check
// leaves the tree as it found it and no commit only records it (T225); the
// merge gate reads it there from any worktree (MergeChecked). Outside git,
// the change's folder (execution.ChangeFile).
func DeliveryRecord(root, change string) string {
	if common, ok := gitOK(root, "rev-parse", "--path-format=absolute", "--git-common-dir"); ok && common != "" {
		return filepath.Join(common, "jhon", "changes", change, DeliveryFile)
	}
	return execution.ChangeFile(root, change, DeliveryFile)
}

// Digest is an immutable artifact reference: an optional name, then a content digest.
var Digest = lazyregexp.New(`^(?:[^\s@]+@)?(?:sha256:[0-9a-f]{64}|sha384:[0-9a-f]{96}|sha512:[0-9a-f]{128})$`)

// commitArtifact is an infrastructure deploy's artifact: an optional name,
// then a full commit sha (SHA-1 or SHA-256), never a tag or a short sha.
var commitArtifact = lazyregexp.New(`^(?:[^\s@]+@)?(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// IsCommitArtifact is whether s names a full commit, as an infrastructure deploy's artifact.
func IsCommitArtifact(s string) bool { return commitArtifact.MatchString(s) }

// artifactCommit is the commit sha a commit artifact names.
func artifactCommit(s string) string { return s[strings.LastIndex(s, "@")+1:] }

// gitOK is whether git, run in root with args, exits 0.
func gitOK(root string, args ...string) (string, bool) {
	c := project.BoundedGitCmd(project.GitReadEnv(), root, args...)
	out, err := c.Output()
	return strings.TrimSpace(string(out)), err == nil
}

// DeliverRisk is the part of a change's Risk a check reports.
type DeliverRisk struct {
	Tier Level  `json:"tier"`
	Base string `json:"base"`
}

// DeliverCheck is what a check saw, and why it is not ready. The pointers are
// JSON null when absent: no artifact, no tested run, no independent
// verification (or a tier below high).
type DeliverCheck struct {
	Ready        bool        `json:"ready"`
	Action       string      `json:"action"`
	Artifact     *string     `json:"artifact"`
	HeadCommit   string      `json:"head_commit"`
	HeadTree     string      `json:"head_tree"`
	TestedTree   *string     `json:"tested_tree"`
	TestedCommit *string     `json:"tested_commit"`
	Risk         DeliverRisk `json:"risk"`
	VerifiedBy   *string     `json:"verified_by"`
	Reasons      []string    `json:"reasons"`
	Notes        []string    `json:"notes"`
	// Members are a workspace primary's change's members' deliveries
	// (WithMembers); absent for a change with none.
	Members []MemberDelivery `json:"members,omitempty"`
	// accepted are the acceptances the check relied on, which its record names.
	accepted []AcceptedRef
}

// listed is the first five paths, and how many more there are.
func listed(paths []string) string {
	head := paths
	if len(head) > 5 {
		head = head[:5]
	}
	s := strings.Join(head, ", ")
	if len(paths) > 5 {
		s += fmt.Sprintf(", and %d more", len(paths)-5)
	}
	return s
}

var sha = lazyregexp.New(`^[0-9a-f]{40,64}$`)

func isSha(s string) bool { return sha.MatchString(s) }

// orNull is s, or nil for "": an empty value prints as null.
func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// deliverOrder names the steps a delivery takes, for the reasons a step was
// skipped: a passing run, the commit of the tree it tested, the check, with
// no run after the commit (T146g G2).
const deliverOrder = "; order: a passing run (`jhon executions run`), commit the tree it tested, then `jhon deliver check`"

// evidenceRun is the run a reason names to record the delivery's evidence
// (T278): for a change with a folder on a branch with commits of its own,
// the affected run from its base, as `jhon status` names it, since the bare
// run is the whole suite; for a workspace member, its own run, `--repo
// <name>`, the only one that writes its entry and always whole (T314); ""
// for a change with no folder (a small change's run is the bare one,
// T146h) and a branch with no base of its own, whose reasons keep their
// words.
func (t deliverTarget) evidenceRun() string {
	if t.member {
		return t.rerun
	}
	if st, err := os.Stat(filepath.Join(t.home, execution.ChangesOf(t.home), t.change)); err != nil || !st.IsDir() {
		return ""
	}
	_, label, ok := gitReads(nil).baseOf(t.root, nil)
	if !ok || label == "HEAD" {
		return ""
	}
	return "jhon executions run " + typed.Change(t.change) + " --affected " + typed.Word(label)
}

// CheckDelivery is whether the revision at HEAD in root is the change's last
// tested revision, and why not. artifact is nil when none is named. The
// error is a record or a risk config that cannot be read.
func CheckDelivery(root, change, action string, artifact *string) (DeliverCheck, error) {
	run, err := execution.ReadLastRun(root, change)
	if err != nil {
		return DeliverCheck{}, err
	}
	return checkDelivery(deliverTarget{root: root, home: root, change: change, run: run,
		rerun: "jhon executions run " + typed.Change(change), shown: execution.RecordShown(root, change)}, action, artifact)
}

// CheckMemberDelivery is CheckDelivery in root, workspace member name of
// primary (T57 slice 6): the run it reads is the member's entry in the
// primary's record of change (execution.RepoRunOf), with the same
// tested-tree rules: passed, complete, its working tree unchanged to its
// end, and that tree HEAD's, the tree clean. The change's verification is
// read from the primary; its scenarios and its delivery unit are the
// primary's check's.
func CheckMemberDelivery(root, primary, name, change, action string, artifact *string) (DeliverCheck, error) {
	return checkMemberDelivery(context.Background(), root, primary, name, change, action, artifact)
}

// checkMemberDelivery is CheckMemberDelivery, its working tree read within
// ctx: once ctx ends, the check's answer is not one (ctx.Err() says so).
func checkMemberDelivery(ctx context.Context, root, primary, name, change, action string, artifact *string) (DeliverCheck, error) {
	var run *execution.LastRun
	if r, ok := execution.RepoRunOf(primary, change, name); ok {
		failed := []string{}
		for _, e := range r.Executions {
			if e.Status != execution.Pass {
				failed = append(failed, strings.TrimSuffix(e.Project+" ("+e.Kind+")", " ()"))
			}
		}
		run = &execution.LastRun{Passed: r.Complete && len(r.Executions) > 0 && len(failed) == 0, Failed: failed,
			Scope: execution.Full, Complete: r.Complete, Dirty: r.Dirty(), Tree: r.WorkingTree,
			WorkingTree: r.WorkingTree, AfterWorkingTree: r.AfterWorkingTree}
	}
	return checkDelivery(deliverTarget{ctx: ctx, root: root, home: primary, change: change, run: run, member: true, name: name,
		rerun: "jhon executions run " + typed.Change(change) + " --repo " + name, shown: execution.RecordFile(primary, change) + ", repos." + name}, action, artifact)
}

// deliverTarget is what a check reads: root, the repository delivered;
// home, the one holding the change's folder (root, but for a member);
// the run; the command that runs it again and the record as a message
// names it; whether root is a workspace member, and its name there; and
// the context its working tree is read within (none: no end).
type deliverTarget struct {
	ctx                context.Context
	root, home, change string
	run                *execution.LastRun
	rerun, shown       string
	member             bool
	name               string
}

func checkDelivery(t deliverTarget, action string, artifact *string) (DeliverCheck, error) {
	root, change, run := t.root, t.change, t.run
	exempt := execution.ChangeRecordPaths(root, change)
	// The working tree is read with a vcs.Reading (T268): the check writes
	// nothing into the repository, and leaves a tool's own data out.
	ctx := t.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	diff := func(a, b string) ([]string, bool) { return vcs.TreeDiff(root, a, b) }
	working := func(map[string]bool) (string, error) { return vcs.WorkingTree(root, exempt), nil }
	var now vcs.Candidate
	if rd, err := vcs.OpenReading(ctx, root); err == nil {
		defer rd.Close()
		now, diff, working = rd.Candidate(exempt), rd.TreeDiff, rd.WorkingTree
	} else {
		now = vcs.CandidateOf(root, exempt)
	}
	reasons, notes := []string{}, []string{}
	var refs []AcceptedRef
	// The run a reason names, read once and only when one does (T278).
	var evidence *string
	evidenceRun := func() string {
		if evidence == nil {
			s := t.evidenceRun()
			evidence = &s
		}
		return *evidence
	}
	order := func() string {
		if r := evidenceRun(); r != "" {
			return "; order: a passing run (" + typed.Code(r, t.change) + "), commit the tree it tested, then `jhon deliver check`"
		}
		return deliverOrder
	}
	// The last run passed on the working tree as it is now, uncommitted, but
	// for the change's record: its commit is what is left, with no re-run
	// (T146g G2), as the commit that closes a slice judges it (TestedTree).
	// An untracked tree over the reading's budget is not hashed: the reason
	// names what to ignore.
	var here Tested
	var large *vcs.LargeError
	if run != nil && now.Clean != true {
		tree, err := working(exempt)
		if !errors.As(err, &large) {
			here = testedTreeBy(diff, root, change, run, tree)
		}
	}
	testedHere := run != nil && now.Clean != true && here.Why == "" && large == nil
	// A run that selected nothing from the change's base is the tested tree,
	// with a note (T278 option B), as is a full run that found no project
	// with tests here nor at the base (T316); any other run of nothing is
	// refused below.
	nothing, nothingNote := nothingToTest(root, run)
	// A base git cannot name (a shallow repository, unrelated histories)
	// is not HEAD: the change is not empty, it is unjudged (T318 B1).
	if why := BaseUnreadable(root); why != "" {
		reasons = append(reasons, why)
	}
	if now.Tree == vcs.CandidateUnknown() {
		reasons = append(reasons, "HEAD's tree cannot be read: delivery needs a git repository with a commit")
	} else if large != nil {
		reasons = append(reasons, "the working tree is not clean (commit or remove the uncommitted changes), and "+large.Error()+order())
	} else if testedHere {
		reasons = append(reasons, fmt.Sprintf("the working tree is not clean, and the last test run passed on it as it is: commit it, then %s, with no re-run", typed.Code("jhon deliver check "+typed.Change(change), change)))
	} else if now.Clean != true && len(here.Paths) > 0 {
		reasons = append(reasons, "the working tree is not clean (commit or remove the uncommitted changes), and "+here.Why+order())
	} else if now.Clean != true {
		reasons = append(reasons, "the working tree is not clean (commit or remove the uncommitted changes)"+order())
	}
	if run == nil {
		first := t.rerun
		if r := evidenceRun(); r != "" {
			first = r
		}
		reasons = append(reasons, fmt.Sprintf("no recorded test run: run %s (%s)", typed.Line(first, t.change), t.shown))
	} else {
		before := len(reasons)
		if !run.Complete {
			reasons = append(reasons, "the last test run did not finish: its record is partial")
		} else if !run.Passed && !nothing {
			// Any other run of nothing (a unit's, a full one, one from
			// another base, an earlier jhon's): the full run clears it.
			why := fmt.Sprintf(": it ran no project; run %s (the full run), then `jhon deliver check`", typed.Code(t.rerun, t.change))
			if len(run.Failed) > 0 {
				why = ": " + strings.Join(run.Failed, ", ")
			} else if _, said := noTestable(root, run, typed.Code(t.rerun, t.change)); said != "" {
				// A full run whose record says why it ran nothing (T316):
				// the reason names what clears it.
				why = said
			}
			reasons = append(reasons, "the last test run did not pass"+why)
		}
		if run.Dirty {
			reasons = append(reasons, "the candidate changed during the last test run: what was tested is not one revision; run the tests again")
		}
		// A run on uncommitted work tested the working tree it recorded: once
		// that tree is committed, HEAD is the tested revision, and the run
		// that recorded GREEN is the delivery evidence, with no re-run (T146).
		// Only a run that passed, finished, and saw its working tree unchanged
		// to its end (not Dirty, and after_working_tree equal to
		// working_tree) is that evidence (T146d, T146e): a record an earlier
		// binary wrote has no after_working_tree and is refused.
		// The run of the whole change a reason names: the affected run from
		// the base. Neither reason that names it is said for a workspace
		// member: its run is never a unit's, and one whose tree at its end
		// is not the tree it started on is Dirty (T328).
		wholeRun := typed.Code("jhon executions run "+typed.Change(change)+" --affected <base>", change)
		committed := false
		evidence := (run.Passed || nothing) && run.Complete && !run.Clean && !run.Dirty && isSha(run.WorkingTree)
		if evidence && !isSha(run.AfterWorkingTree) {
			reasons = append(reasons, fmt.Sprintf("the last test run recorded no working tree at its end (an earlier jhon wrote its record), so it cannot show the tree it tested unchanged: run the tests again, %s, then `jhon deliver check`", wholeRun))
		}
		if evidence && now.Clean == true && isSha(now.Tree) && testedTreeBy(diff, root, change, run, now.Tree).Why == "" {
			committed = true
			run.Tree = run.WorkingTree
		}
		// A member's run is of its working tree always: the tree comparison
		// below says what differs.
		if !run.Clean && !committed && !testedHere && !t.member {
			reasons = append(reasons, "the last test run started on a working tree that was not clean"+order())
		}
		if committed || testedHere {
		} else if isSha(run.Tree) && isSha(now.Tree) && run.Tree != now.Tree {
			outside, ok := outsideRecordBy(diff, root, change, run.Tree, now.Tree)
			if !ok {
				reasons = append(reasons, fmt.Sprintf("the tested tree %s does not resolve in this repository", run.Tree))
			} else if len(outside) > 0 && !(action == Merge() && unreadProse(vcs.GitTopLevel(root), outside)) {
				// Documentation no test names is what a run would test
				// nothing for: a merge of a tree that differs only in it is
				// of a tested tree. A deploy or release ships HEAD itself,
				// which application code may read, so it stays exact.
				reasons = append(reasons, fmt.Sprintf("HEAD's tree is not the tested tree: %d path(s) differ (%s); test this revision", len(outside), listed(outside))+order())
			}
		} else if !isSha(run.Tree) {
			reasons = append(reasons, "the last test run recorded no tree: it ran outside a git repository")
		}
		// A unit's run tested what changed since the last passing run, not the
		// change. One of nothing has the full run named above, not this.
		if run.Unit && !run.Empty() {
			reasons = append(reasons, fmt.Sprintf("the last test run was a unit's (`--affected` with no base), which runs only what changed since the change's last passing run: run %s for the whole change, then `jhon deliver check`", wholeRun))
		}
		// The note is for a run delivery accepts: none refused it (T146e).
		if committed && len(reasons) == before && !t.member {
			notes = append(notes, "the last test run tested this tree before its commit: its run is the delivery evidence, with no re-run")
		}
		if nothing {
			notes = append(notes, nothingNote)
		} else if run.Scope != execution.Full {
			notes = append(notes, fmt.Sprintf("the last test run had scope %s: only the affected projects ran", run.Scope))
		}
	}
	// A deploy naming a commit deploys from that commit: it is the tested HEAD.
	if action != Merge() && artifact != nil && IsCommitArtifact(*artifact) {
		c := artifactCommit(*artifact)
		if _, ok := gitOK(root, "cat-file", "-e", c+"^{commit}"); !ok {
			reasons = append(reasons, fmt.Sprintf("the artifact commit %s does not exist in this repository", c))
		} else if c != now.Commit {
			reasons = append(reasons, fmt.Sprintf("the artifact commit %s is not HEAD (%s): deploy from the tested HEAD and name it", c, now.Commit))
		} else if out, ok := gitOK(root, "branch", "-r", "--contains", c); ok && out == "" {
			notes = append(notes, fmt.Sprintf("the artifact commit %s is on no remote-tracking branch: push it so the deploy can be traced", c))
		}
	}
	risk, err := RiskOf(root, nil)
	if err != nil {
		return DeliverCheck{}, err
	}
	// The tier only rises across the change's slices: a slice whose own diff
	// reads lower keeps the highest tier an earlier delivery recorded.
	earlier := deliveredTier(root, change)
	if rank(earlier) > rank(risk.Tier) {
		notes = append(notes, fmt.Sprintf("jhon risk reads %s on this slice's diff, but an earlier delivery of this change was %s: the tier only rises, so this delivery keeps %s's process", risk.Tier, earlier, earlier))
		risk.Tier = earlier
		risk.Reasons = append(risk.Reasons, Reason{earlier, "", "an earlier delivery of this change was " + string(earlier)})
	}
	var verified *string
	if risk.Tier == High {
		if v := IndependentVerification(t.home, change); v != nil {
			verified = orNull(v.By)
		}
		var high []string
		for _, r := range risk.Reasons {
			if r.Level != High {
				continue
			}
			if r.File != "" {
				high = append(high, r.File+": "+r.Why)
			} else {
				high = append(high, r.Why)
			}
		}
		folder := filepath.Join(execution.ChangesOf(t.home), change)
		if st, err := os.Stat(filepath.Join(t.home, folder)); verified == nil && (err != nil || !st.IsDir()) {
			// A change with no folder: risk high needs tasks.md, and so one.
			reasons = append(reasons, fmt.Sprintf("the change is high risk (%s) and has no folder: risk high needs its tasks.md, so write it under %s/ and record there a verify-report.md stating verdict: pass (the jhon-checker agent)",
				listed(high), folder))
		} else if verified != nil {
			notes = append(notes, "high risk, independently verified by "+*verified)
		} else {
			reasons = append(reasons, fmt.Sprintf("the change is high risk (%s) and has no independent verification: a verify-report.md stating verdict: pass (the jhon-checker agent)",
				listed(high)))
		}
	}
	// Each scenario of the change's delta specs is named by a test, as status counts them.
	lay := layout.For(root)
	specFileList, err := specFiles(lay, filepath.Join(root, execution.ChangesOf(root), change))
	if err != nil {
		return DeliverCheck{}, err
	}
	if len(specFileList) > 0 && !t.member {
		specs := make([]string, len(specFileList))
		for i, f := range specFileList {
			specs[i] = f[1]
		}
		coverage, err := ScenarioCoverage(lay, specs, testFiles(root))
		if err != nil {
			return DeliverCheck{}, err
		}
		if coverage.Covered < coverage.Total {
			quoted := make([]string, len(coverage.Uncovered))
			for i, n := range coverage.Uncovered {
				quoted[i] = strconv.Quote(n)
			}
			reasons = append(reasons, fmt.Sprintf("scenarios named by a test: %d/%d; not yet: %s: a test names the scenario it proves (its test name, or a `scenario: <name>` comment)", coverage.Covered, coverage.Total, strings.Join(quoted, ", ")))
		}
	}
	// delivery: change delivers the change in one merge, after its last
	// slice, as a PR waits for it (SlicesLeft).
	if action == Merge() && DeliveryUnit(root) == "change" && !t.member {
		if left := SlicesLeft(root, change); len(left) > 0 {
			reasons = append(reasons, left...)
		} else {
			// The merge on the host names the commit this check saw (T272).
			notes = append(notes, "delivery: change: merge with rebase (gh pr merge <n> --rebase --delete-branch --match-head-commit "+now.Commit+"), so each slice stays its own commit on the default branch")
		}
	}
	// The merge holds every step a commit or a PR runs without (T272, S5).
	if action == Merge() {
		due, accepted, relied := mergeDue(t, risk.Tier)
		reasons, notes, refs = append(reasons, due...), append(notes, accepted...), relied
	}
	var testedTree, testedCommit *string
	if run != nil {
		testedTree, testedCommit = orNull(run.Tree), orNull(run.Commit)
	}
	return DeliverCheck{
		Ready: len(reasons) == 0, Action: action, Artifact: artifact,
		HeadCommit: now.Commit, HeadTree: now.Tree,
		TestedTree: testedTree, TestedCommit: testedCommit,
		Risk: DeliverRisk{risk.Tier, risk.Base}, VerifiedBy: verified,
		Reasons: reasons, Notes: notes, accepted: refs,
	}, nil
}

// mergeDue are the steps the merge of t's change waits on that the commit
// and the PR only noted (T272): in a project, the branch's (BranchDue) but
// what the check above already judges (the slices left, and verify at risk
// high), and each slice commit's tested tree (UntestedSlices); in a joined
// member, its primary change's (MemberDue). accepted are the notes of the
// slice commits the owner accepted (SliceChecks).
func mergeDue(t deliverTarget, tier Level) (out, accepted []string, refs []AcceptedRef) {
	r, err := RouteOf(t.root)
	if err != nil {
		return []string{"the route cannot be read: " + err.Error()}, nil, nil
	}
	var due []Due
	if t.member {
		// The change the check names, which the member's PR named by its
		// branch; an archived one by its folder, whose record it reads.
		due, _ = memberDue(t.root, t.name, t.home, t.change, r)
	} else {
		reads := NewReads()
		due, _ = BranchDue(t.root, r, func() []Review { return BranchReviews(t.root, r, reads) }, reads)
	}
	for _, d := range due {
		if d.Rule == DueSlicesLeft || d.Rule == DueVerify && tier == High && !t.member {
			continue
		}
		out = append(out, d.Text)
	}
	if !t.member {
		held, notes, _, applied := SliceChecks(t.root, t.change)
		out, accepted = append(out, held...), notes
		for _, a := range applied {
			refs = append(refs, AcceptedRef{a.Kind, a.Change, a.Subject})
		}
		// The Prism review's: a round it ran on, findings the owner decided (T350 R5).
		for _, a := range PrismAcceptances(t.root, t.change) {
			refs, accepted = append(refs, AcceptedRef{a.Kind, a.Change, a.Subject}), append(accepted, acceptedNote(t.change, a))
		}
	}
	return out, accepted, refs
}

// Delivery is the record a ready check leaves in delivery.json (DeliveryRecord).
type Delivery struct {
	Timestamp    string  `json:"timestamp"`
	Action       string  `json:"action"`
	Artifact     *string `json:"artifact"`
	HeadCommit   string  `json:"head_commit"`
	TestedTree   *string `json:"tested_tree"`
	TestedCommit *string `json:"tested_commit"`
	Risk         Level   `json:"risk"`
	VerifiedBy   *string `json:"verified_by"`
	// Accepted are the owner's acceptances the check relied on (T350 B2):
	// the merge hook holds the record only while each is in its own state.
	Accepted []AcceptedRef `json:"accepted,omitempty"`
}

// AcceptedRef names an acceptance (`jhon accept`) a ready check relied on.
type AcceptedRef struct {
	Kind    string `json:"kind"`
	Change  string `json:"change"`
	Subject string `json:"subject"`
}

// DeliveryOf is the record of a ready check c, made at timestamp.
func DeliveryOf(c DeliverCheck, timestamp string) Delivery {
	return Delivery{timestamp, c.Action, c.Artifact, c.HeadCommit, c.TestedTree, c.TestedCommit, c.Risk.Tier, c.VerifiedBy, c.accepted}
}

// WriteDelivery writes d to the change's delivery.json (DeliveryRecord),
// replacing the previous one atomically: a reader sees the previous record
// or this one. A delivery.json an earlier jhon wrote in the change's folder,
// tracked or not, is left as it is.
func WriteDelivery(root, change string, d Delivery) error {
	s, err := jscompat.Stringify(d)
	if err != nil {
		return err
	}
	abs := DeliveryRecord(root, change)
	if err := os.MkdirAll(filepath.Dir(abs), 0o777); err != nil {
		return err
	}
	// Created new, never written through a link planted at its name
	// (T301, L149 A1).
	tmp := fmt.Sprintf("%s.tmp-%d", abs, os.Getpid())
	if err := boundedfile.WriteNew(tmp, []byte(s+"\n"), 0o666); err != nil {
		return err
	}
	return os.Rename(tmp, abs)
}

// DeliveryUnit is what one delivery of a change carries, from `delivery:` in
// the project's openspec/config.yaml: "change" for the whole change in one
// merge, after its last slice; "slice" (the default) for each slice merged
// on its own.
func DeliveryUnit(root string) string {
	b, err := project.ReadLddConfig(root)
	if err == nil && contract.Scalar(b, "delivery") == "change" {
		return "change"
	}
	return "slice"
}

// rank is a tier's place in Levels, -1 for anything else.
func rank(l Level) int { return slices.Index(Levels, l) }

// deliveredTier is the highest tier the change's ready deliveries recorded,
// "" when it has none: delivery.json keeps the highest tier delivered so
// far. Its record (DeliveryRecord) is read, and the one an earlier jhon
// wrote in the change's folder (T225 S3: no migration).
func deliveredTier(root, change string) Level {
	var tier Level
	for _, f := range []string{DeliveryRecord(root, change), execution.ChangeFile(root, change, DeliveryFile)} {
		b, err := boundedfile.ReadFile(f)
		if err != nil {
			continue
		}
		var d struct {
			Risk Level `json:"risk"`
		}
		if json.Unmarshal(b, &d) == nil && rank(d.Risk) > rank(tier) {
			tier = d.Risk
		}
	}
	return tier
}
