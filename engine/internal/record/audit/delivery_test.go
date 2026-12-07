package audit

import (
	"strings"
	"testing"
)

// T220: the audit sees what the owner had to correct. S3: the default
// branch moved, by merge, fast-forward, `git fetch . x:main` or push,
// before a ready `jhon deliver check … --action merge` of that commit; a
// check made after the move is no evidence for it, in the findings and in
// what worked.

// notReady is a `jhon deliver check` that is not ready, as its human output prints it.
func notReady(commit, tree string) string {
	return "merge  not ready\nhead    " + commit + "  tree " + tree + "\ntested  none  tree none\nrisk    medium\n  - no passing execution record of HEAD's tree"
}

// readyOf is a ready `jhon deliver check` of commit and tree, as its human output prints it.
func readyOf(commit, tree string) string {
	return "merge  ready\nhead    " + commit + "  tree " + tree + "\ntested  " + commit + "  tree " + tree + "\nrisk    medium"
}

// moveMain is the owner's session's line: a check piped to tail, then main fast-forwarded by a fetch into it.
var moveMain = "jhon deliver check " + chg + " --action merge 2>&1 | tail -6; git fetch -q . fix/" + chg + ":main"

func TestMergesToDefaultReadsAFetchIntoTheDefaultBranch(t *testing.T) {
	for cmd, want := range map[string]bool{
		"git fetch -q . fix/ledger:main": true,
		moveMain:                         true,
		"git fetch . +refs/heads/fix/ledger:refs/heads/master":        true,
		"git -C /work/p fetch . fix/ledger:main":                      true,
		"git fetch origin main:main":                                  false, // a sync of the default branch
		"git fetch origin refs/heads/main:refs/heads/main":            false,
		"git fetch origin":                                            false,
		"git fetch . fix/ledger:fix/other":                            false,
		"git fetch --dry-run . fix/ledger:main":                       false,
		"echo 'git fetch . fix/ledger:main' >> notes.md":              false,
		"git checkout main && git merge --ff-only fix/ledger":         true,
		"git push . fix/ledger:main":                                  false, // a push: DeliveryCommand's
		"git merge-base HEAD main && git fetch -q origin main:main":   false,
		"git fetch -q . fix/ledger:main && jhon deliver check ledger": true,
	} {
		eq(t, cmd, MergesToDefault(cmd), want)
	}
	eq(t, "a push into main through the local repository", DeliveryCommand("git push . fix/ledger:main"), "push")
}

func TestDeliveredUntestedReadsTheDefaultBranchMovedBeforeAReadyCheck(t *testing.T) {
	task := []pstep{puser("Arranca el cambio de ledger.ts."), pmain(pbash("jhon status "+chg, "change "+chg))}
	recheck := pmain(pbash("jhon deliver check "+chg+" --action merge", readyOf(c1, t1)))
	// The owner's session: the check in the same line was not ready, and the ready re-check came after main moved.
	moved := piAudit(t, append(task, pmain(pbash(moveMain, notReady(c1, t1))), recheck)...)
	fs := of(moved.Findings, "delivered-untested")
	violates(t, "main moved before a ready check", fs)
	if len(fs) == 1 {
		if !strings.Contains(fs[0].Evidence, "git fetch -q . fix/"+chg+":main") || !strings.Contains(fs[0].Message, chg+" (merge)") {
			t.Errorf("the finding names the move and the change: %+v", fs[0])
		}
		if !strings.Contains(fs[0].Message, "the ready check at ") || !strings.Contains(fs[0].Message, "came after the move: a check made after it is no evidence for it") {
			t.Errorf("the finding says the later check is no evidence: %s", fs[0].Message)
		}
	}
	// A passing run and no ready check before the move: still a finding, a suspect.
	run := pmain(pbash("jhon executions run "+chg, executionsOut(c1, t1, []string{"pass"})))
	if fs := of(piAudit(t, append(task, run, pmain(pbash(moveMain, notReady(c1, t1))), recheck)...).Findings, "delivered-untested"); len(fs) != 1 || fs[0].Severity != "suspect" {
		t.Errorf("a passing run, no ready check before the move: %+v", fs)
	}
	// A ready check before the move is its evidence.
	before := piAudit(t, append(task, pmain(pbash("jhon deliver check "+chg+" --action merge", readyOf(c1, t1))), pmain(pbash("git fetch -q . fix/"+chg+":main", "")))...)
	eq(t, "a ready check before the move", len(of(before.Findings, "delivered-untested")), 0)
	// The same on Claude Code: a fetch into main from the main thread.
	if fs := findingsOf(t, "delivered-untested", user("go"), mainBash("jhon status "+chg), mainBash(moveMain, notReady(c1, t1)),
		mainBash("jhon deliver check "+chg+" --action merge", readyOf(c1, t1))); len(fs) != 1 || fs[0].Severity != "violation" {
		t.Errorf("claude code: %+v", fs)
	}
}

// What worked cites a ready check as the evidence of a merge only when it came before the move.
func TestWorkedDeliveryNeverCitesACheckMadeAfterTheMove(t *testing.T) {
	task := []pstep{puser("Arranca el cambio de ledger.ts."), pmain(pbash("jhon status "+chg, "change "+chg))}
	delivery := func(r *Result) []Worked {
		var out []Worked
		for _, w := range r.Worked {
			if w.Kind == "delivery" && w.Change == chg {
				out = append(out, w)
			}
		}
		return out
	}
	// The owner's session: no ready check before main moved; the re-check after it is no evidence.
	moved := piAudit(t, append(task, pmain(pbash(moveMain, notReady(c1, t1))), pmain(pbash("jhon deliver check "+chg+" --action merge", readyOf(cb, tb))))...)
	eq(t, "no delivery worked", len(delivery(moved)), 0)
	// A ready check before the move is cited, not the one after it.
	ok := piAudit(t, append(task, pmain(pbash("jhon deliver check "+chg+" --action merge", readyOf(c1, t1))), pmain(pbash("git fetch -q . fix/"+chg+":main", "")),
		pmain(pbash("jhon deliver check "+chg+" --action merge", readyOf(cb, tb))))...)
	if ws := delivery(ok); len(ws) != 1 || !strings.Contains(ws[0].Evidence, " on "+c1[:8]) || ws[0].What != "merge ready" {
		t.Errorf("the check before the move: %+v", ws)
	}
	// With no move in the session, the last ready check stands, as before.
	alone := piAudit(t, append(task, pmain(pbash("jhon deliver check "+chg+" --action merge", readyOf(cb, tb))))...)
	if ws := delivery(alone); len(ws) != 1 || !strings.Contains(ws[0].Evidence, " on "+cb[:8]) {
		t.Errorf("no move: %+v", ws)
	}
}

// T220 L6: `git fetch . HEAD:master` moves the default branch too.
func TestFetchHeadIntoMasterBeforeReadyCheck(t *testing.T) {
	eq(t, "MergesToDefault", MergesToDefault("git fetch . HEAD:master"), true)
	fs := piFindings(t, "delivered-untested", puser("go"), pmain(pbash("jhon status "+chg, "change "+chg)), pmain(pbash("git fetch . HEAD:master", "")),
		pmain(pbash("jhon deliver check "+chg+" --action merge", readyOf(c1, t1))))
	violates(t, "master moved before a ready check", fs)
	if len(fs) == 1 && !strings.Contains(fs[0].Message, "came after the move") {
		t.Errorf("the later check is no evidence: %s", fs[0].Message)
	}
}
