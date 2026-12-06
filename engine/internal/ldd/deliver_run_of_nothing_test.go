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

func TestARunThatSelectedNothingFromTheBaseIsTheTestedTree(t *testing.T) {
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

func TestAnyOtherRunOfNothingStillRefusesWithTheFullRun(t *testing.T) {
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

// T278 A8 (the second look): a run that selected nothing is no tested tree
// when the change edits the LDD config the run read its settings from
// (executions_inert, test_command_override): the selection never reads that
// file as test input, so a change that declares its own code inert would
// select nothing. Changed from the change's base, committed or only in the
// working tree, or added by the change: the full run is named, as before
// option B.

const fullRunReason = "the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`"

// configBranch is deliverRepo with an LDD config on main, on branch feat
// with a commit of its own; base is main's commit.
func configBranch(t *testing.T) (root, base string) {
	root = deliverRepo(t)
	write(t, filepath.Join(root, "openspec", "config.yaml"), "test_command_override:\n  a: \"true\"\n")
	deliverCommit(t, root)
	base = deliverGit(t, root, "rev-parse", "HEAD")
	gitT(t, root, "checkout", "-q", "-b", "feat")
	write(t, filepath.Join(root, "docs", "notes.md"), "# Notes\n")
	deliverCommit(t, root)
	return root, base
}

func refusedWithTheFullRun(t *testing.T, root string) {
	t.Helper()
	c := deliverRun(t, root)
	if !deliverReason(c, `^`+regexp.QuoteMeta(fullRunReason)+`$`) {
		t.Errorf("reasons: %q", c.Reasons)
	}
	for _, n := range c.Notes {
		if n == NothingSelected {
			t.Error("taken as a run that selected nothing")
		}
	}
	if tt := TestedTree(root, deliverChange, deliverGit(t, root, "rev-parse", "HEAD^{tree}")); tt.Why != "its last test run holds no execution" || !tt.Full {
		t.Errorf("tested tree: %+v", tt)
	}
}

func TestARunOfNothingOnAnEditedLddConfigIsNoTestedTree(t *testing.T) {
	inert := "test_command_override:\n  a: \"true\"\nexecutions_inert: [a/]\n"
	t.Run("committed", func(t *testing.T) {
		root, base := configBranch(t)
		write(t, filepath.Join(root, "openspec", "config.yaml"), inert)
		write(t, filepath.Join(root, "a", "b.go"), "package a\n\nvar B = 1\n")
		deliverCommit(t, root)
		emptyRun(t, root, `"scope": "affected", "base": "main", "affected_from": "`+base+`", `)
		refusedWithTheFullRun(t, root)
	})
	t.Run("in the working tree only", func(t *testing.T) {
		root, base := configBranch(t)
		emptyRun(t, root, `"scope": "affected", "base": "main", "affected_from": "`+base+`", `)
		write(t, filepath.Join(root, "openspec", "config.yaml"), inert)
		refusedWithTheFullRun(t, root)
	})
	t.Run("added by the change", func(t *testing.T) {
		root := deliverRepo(t)
		base := deliverGit(t, root, "rev-parse", "HEAD")
		gitT(t, root, "checkout", "-q", "-b", "feat")
		write(t, filepath.Join(root, "openspec", "config.yaml"), inert)
		deliverCommit(t, root)
		emptyRun(t, root, `"scope": "affected", "base": "main", "affected_from": "`+base+`", `)
		refusedWithTheFullRun(t, root)
	})
	t.Run("added untracked", func(t *testing.T) {
		root := deliverRepo(t)
		base := deliverGit(t, root, "rev-parse", "HEAD")
		gitT(t, root, "checkout", "-q", "-b", "feat")
		write(t, filepath.Join(root, "docs", "notes.md"), "# Notes\n")
		deliverCommit(t, root)
		emptyRun(t, root, `"scope": "affected", "base": "main", "affected_from": "`+base+`", `)
		write(t, filepath.Join(root, "openspec", "config.yaml"), inert)
		refusedWithTheFullRun(t, root)
	})
}

// As before: a change of documents only, with the config on main left as
// it is, is still taken with the note.
func TestARunOfNothingWithTheConfigUntouchedIsStillTheTestedTree(t *testing.T) {
	root, base := configBranch(t)
	emptyRun(t, root, `"scope": "affected", "base": "main", "affected_from": "`+base+`", `)
	c := deliverRun(t, root)
	if r := testsReason(c); r != "" {
		t.Errorf("refused: %s", r)
	}
	if len(c.Notes) != 1 || c.Notes[0] != NothingSelected {
		t.Errorf("notes: %q", c.Notes)
	}
	if tt := TestedTree(root, deliverChange, deliverGit(t, root, "rev-parse", "HEAD^{tree}")); tt.Why != "" || tt.Note != NothingSelected {
		t.Errorf("tested tree: %+v", tt)
	}
}

// T278 option B, verifier's probe: a run that selected nothing is the
// tested tree only when it measured from the change's own base. Where no
// default branch differs from HEAD (a default branch named neither main nor
// master with no origin/HEAD, or a change committed on the default branch of
// a repository with no remote), baseOf answers HEAD itself, and an
// `--affected HEAD` (or `--affected <the branch>`) run measures from HEAD:
// it diffs only what is uncommitted and selects nothing while the change's
// committed code is untested. Such a run must still refuse, naming the full run.
func TestARunFromHEADWhenTheBaseIsHEADIsNotTheTestedTree(t *testing.T) {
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
