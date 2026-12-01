package ldd

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// T278 (phase2-guards, v0-1-release L1763): a delivery's reasons name the
// run that records its evidence. For a change with a folder on a branch
// with commits of its own, that is the affected run from its base, the one
// `jhon status` names and the check accepts: the bare `jhon executions
// run` they named is the full suite, which the owner's "solo las pruebas
// afectadas" ruled out. With no base of its own, the words stay.
func TestT278DeliverReasonsNameTheAffectedRunFromTheBase(t *testing.T) {
	root := deliverRepo(t)
	gitT(t, root, "checkout", "-q", "-b", "feat")
	// A branch with no commit of its own has no base yet: the words stay.
	if c := deliverRun(t, root); !deliverReason(c, `^no recorded test run: run jhon executions run v \(openspec/changes/v/execution-record\.json\)$`) {
		t.Errorf("no base: %+v", c.Reasons)
	}
	write(t, filepath.Join(root, "a", "b.go"), "package a\n")
	deliverCommit(t, root)
	affected := "`jhon executions run v --affected main`"
	order := "; order: a passing run (" + affected + "), commit the tree it tested, then `jhon deliver check`"

	// No run yet.
	if c := deliverRun(t, root); !deliverReason(c, `^no recorded test run: run jhon executions run v --affected main \(openspec/changes/v/execution-record\.json\)$`) {
		t.Errorf("no run: %+v", c.Reasons)
	}
	// A passing run, then a file changed after it: uncommitted, committed.
	deliverTested(t, root, "pass", "")
	write(t, filepath.Join(root, "a", "a.go"), "package a\n\nvar X = 1\n")
	if c := deliverRun(t, root); !deliverReason(c, `^the working tree is not clean.*`+regexp.QuoteMeta(order)+`$`) {
		t.Errorf("uncommitted: %+v", c.Reasons)
	}
	deliverCommit(t, root)
	c := deliverRun(t, root)
	if !deliverReason(c, `^HEAD's tree is not the tested tree: 1 path\(s\) differ \(a/a\.go\); test this revision`+regexp.QuoteMeta(order)+`$`) {
		t.Errorf("later commit: %+v", c.Reasons)
	}
	for _, r := range c.Reasons {
		if strings.Contains(r, "(`jhon executions run`)") {
			t.Errorf("a reason names the full suite: %s", r)
		}
	}
	// A run of nothing still names the full run, as L1011 decided.
	write(t, filepath.Join(root, deliverDir, "execution-record.json"), `{"complete": true, "executions": []}`)
	deliverCommit(t, root)
	if c := deliverRun(t, root); !deliverReason(c, `^the last test run did not pass: it ran no project; run `+"`jhon executions run v`"+` \(the full run\), then `+"`jhon deliver check`"+`$`) {
		t.Errorf("a run of nothing: %+v", c.Reasons)
	}
}
