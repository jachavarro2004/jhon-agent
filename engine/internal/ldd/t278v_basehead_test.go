package ldd

import (
	"path/filepath"
	"regexp"
	"testing"
)

// T278 option B, verifier's probe: a run that selected nothing is the
// tested tree only when it measured from the change's own base. Where no
// default branch differs from HEAD (a default branch named neither main nor
// master with no origin/HEAD, or a change committed on the default branch of
// a repository with no remote), baseOf answers HEAD itself, and an
// `--affected HEAD` (or `--affected <the branch>`) run measures from HEAD:
// it diffs only what is uncommitted and selects nothing while the change's
// committed code is untested. Such a run must still refuse, naming the full run.
func TestT278bARunFromHEADWhenTheBaseIsHEADIsNotTheTestedTree(t *testing.T) {
	const full = "the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`"
	// emptyRunHere records, without committing it, a complete run of HEAD's
	// tree that ran nothing, measured from HEAD (what `--affected HEAD` writes).
	emptyRunHere := func(t *testing.T, root string) {
		t.Helper()
		head, tree := deliverGit(t, root, "rev-parse", "HEAD"), deliverGit(t, root, "rev-parse", "HEAD^{tree}")
		write(t, filepath.Join(root, deliverDir, "execution-record.json"), `{"complete": true, "dirty": false, "working_tree_clean": true, "candidate_commit": "`+head+
			`", "candidate_tree": "`+tree+`", "working_tree": "`+tree+`", "after_working_tree": "`+tree+`", "scope": "affected", "base": "HEAD", "affected_from": "`+head+`", "executions": []}`)
	}
	check := func(t *testing.T, root string) {
		t.Helper()
		c := deliverRun(t, root)
		if !deliverReason(c, `^`+regexp.QuoteMeta(full)+`$`) {
			t.Errorf("untested code accepted: reasons %q, notes %q", c.Reasons, c.Notes)
		}
		if tt := TestedTree(root, deliverChange, deliverGit(t, root, "rev-parse", "HEAD^{tree}")); tt.Why == "" {
			t.Errorf("tested tree: %+v", tt)
		}
	}
	t.Run("default branch trunk, no origin/HEAD", func(t *testing.T) {
		root := deliverRepo(t)
		gitT(t, root, "branch", "-m", "main", "trunk")
		gitT(t, root, "checkout", "-q", "-b", "feat")
		write(t, filepath.Join(root, "a", "a.go"), "package a\n\nvar X = 1\n")
		deliverCommit(t, root)
		emptyRunHere(t, root)
		check(t, root)
	})
	t.Run("committed on main, no remote", func(t *testing.T) {
		root := deliverRepo(t)
		write(t, filepath.Join(root, "a", "a.go"), "package a\n\nvar X = 1\n")
		deliverCommit(t, root)
		emptyRunHere(t, root)
		check(t, root)
	})
}
