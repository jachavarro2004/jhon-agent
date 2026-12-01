package ldd

import (
	"path/filepath"
	"regexp"
	"testing"
)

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

func TestT278cARunOfNothingOnAnEditedLddConfigIsNoTestedTree(t *testing.T) {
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
func TestT278cARunOfNothingWithTheConfigUntouchedIsStillTheTestedTree(t *testing.T) {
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
