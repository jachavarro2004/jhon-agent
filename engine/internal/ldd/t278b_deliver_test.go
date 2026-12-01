package ldd

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// T278 option B (the owner, "B: aceptar esa corrida (recomendado)"): an
// `--affected <base>` run that selected nothing is the tested tree, with a
// note, when it measured from the change's own base (affected_from, the
// merge base it diffed from), was the wide kind (not a unit's), complete
// and undisturbed, and tested this tree. Any other record with no
// execution still refuses and names the full run, as L1011 decided.

// emptyRun records, and commits, a complete run of HEAD's tree that ran
// nothing: fields are its own JSON members, written after the rest (a
// member named twice takes the later value).
func emptyRun(t *testing.T, root, fields string) {
	t.Helper()
	tree := deliverGit(t, root, "rev-parse", "HEAD^{tree}")
	rec := `{"complete": true, "dirty": false, "working_tree_clean": true, "candidate_commit": "` + deliverGit(t, root, "rev-parse", "HEAD") +
		`", "candidate_tree": "` + tree + `", "working_tree": "` + tree + `", "after_working_tree": "` + tree + `", ` + fields + `"executions": []}`
	write(t, filepath.Join(root, deliverDir, "execution-record.json"), rec)
	deliverCommit(t, root)
}

// featBranch is deliverRepo on branch feat with a commit of its own; base
// is the change's base, main's commit.
func featBranch(t *testing.T) (root, base string) {
	root = deliverRepo(t)
	base = deliverGit(t, root, "rev-parse", "HEAD")
	gitT(t, root, "checkout", "-q", "-b", "feat")
	write(t, filepath.Join(root, "docs", "notes.md"), "# Notes\n")
	deliverCommit(t, root)
	return root, base
}

// testsReason is a deliver check's reason about the last run's tests.
func testsReason(c DeliverCheck) string {
	for _, r := range c.Reasons {
		if strings.Contains(r, "test run") || strings.Contains(r, "tested tree") {
			return r
		}
	}
	return ""
}

func TestT278bARunThatSelectedNothingFromTheBaseIsTheTestedTree(t *testing.T) {
	root, base := featBranch(t)
	emptyRun(t, root, `"scope": "affected", "base": "main", "affected_from": "`+base+`", `)
	c := deliverRun(t, root)
	if r := testsReason(c); r != "" {
		t.Errorf("refused: %s", r)
	}
	if len(c.Notes) != 1 || c.Notes[0] != NothingSelected {
		t.Errorf("notes: %q, want only %q", c.Notes, NothingSelected)
	}
	tt := TestedTree(root, deliverChange, deliverGit(t, root, "rev-parse", "HEAD^{tree}"))
	if tt.Why != "" || tt.Note != NothingSelected {
		t.Errorf("tested tree: %+v", tt)
	}
}

func TestT278bAnyOtherRunOfNothingStillRefusesWithTheFullRun(t *testing.T) {
	const full = "the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`"
	for name, fields := range map[string]func(base, head string) string{
		// A base that is not the change's: measured from a later commit, it saw less.
		"a later base": func(_, head string) string {
			return `"scope": "affected", "base": "HEAD", "affected_from": "` + head + `", `
		},
		// An earlier jhon's record says nothing of where it measured from.
		"no base on record": func(string, string) string { return `"scope": "affected", "base": "main", ` },
		"a full run":        func(string, string) string { return `"scope": "full", "base": null, ` },
		"a unit's run": func(base, _ string) string {
			return `"scope": "affected", "unit": true, "affected_from": "` + base + `", `
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, base := featBranch(t)
			emptyRun(t, root, fields(base, deliverGit(t, root, "rev-parse", "HEAD")))
			c := deliverRun(t, root)
			if !deliverReason(c, `^`+regexp.QuoteMeta(full)+`$`) {
				t.Errorf("reasons: %q", c.Reasons)
			}
			for _, n := range c.Notes {
				if n == NothingSelected {
					t.Errorf("noted as selecting nothing")
				}
			}
			tt := TestedTree(root, deliverChange, deliverGit(t, root, "rev-parse", "HEAD^{tree}"))
			if tt.Why != "its last test run holds no execution" || !tt.Full || tt.Note != "" {
				t.Errorf("tested tree: %+v", tt)
			}
		})
	}
	// A run that selected nothing, but of another tree: what changed since is named.
	root, base := featBranch(t)
	emptyRun(t, root, `"scope": "affected", "base": "main", "affected_from": "`+base+`", `)
	write(t, filepath.Join(root, "a", "a.go"), "package a\n\nvar X = 1\n")
	deliverCommit(t, root)
	c := deliverRun(t, root)
	if !deliverReason(c, `^HEAD's tree is not the tested tree: 1 path\(s\) differ \(a/a\.go\)`) {
		t.Errorf("another tree: %q", c.Reasons)
	}
	if tt := TestedTree(root, deliverChange, deliverGit(t, root, "rev-parse", "HEAD^{tree}")); !strings.HasPrefix(tt.Why, "1 file(s) changed after its last test run (a/a.go)") {
		t.Errorf("another tree: %+v", tt)
	}
	// Disturbed: its tree changed while it ran.
	root, base = featBranch(t)
	emptyRun(t, root, `"scope": "affected", "base": "main", "affected_from": "`+base+`", "dirty": true, `)
	if c := deliverRun(t, root); !deliverReason(c, `changed during the last test run`) {
		t.Errorf("disturbed: %q", c.Reasons)
	}
}
