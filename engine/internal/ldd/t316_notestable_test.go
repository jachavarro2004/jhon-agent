package ldd

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/execution"
)

// T316 (the owner's rule, L222: "Entregar con una nota"): a complete full
// run whose record says discovery found no project with tests here, and
// that the change's base had none either, is the tested tree, with a note
// that says so and names how to declare a test command. Any other run of
// nothing keeps its refusal; a record that says why it ran nothing gets a
// reason that names what clears it (S11).

// The note's words, exact, for a repository with no project at all: what
// works there is a root package.json whose test script the full run runs
// (test_command_override applies to no project there).
const noTestableNote = "the last test run (the full run) found no project here, nor one with tests at the change's base, so there was nothing to run; Jhon finds a project by its package.json, go.mod, pyproject.toml or Cargo.toml, and test_command_override applies only to a project it finds: to have Jhon run this repository's tests, add a package.json at its root holding `{\"private\": true, \"scripts\": {\"test\": \"<the command that runs them>\"}}`, which the full run runs as `npm test`"

// noTestsBranch is a repository with no project (documents and an active
// change only) on main, on branch feat with a commit of its own; base is
// the change's base, main's commit.
func noTestsBranch(t *testing.T) (root, base string) {
	deliverEnv(t)
	root, _ = filepath.EvalSymlinks(t.TempDir())
	gitT(t, root, "init", "-q")
	write(t, filepath.Join(root, "docs", "index.md"), "# Docs\n")
	write(t, filepath.Join(root, deliverDir, "tasks.md"), "- [x] done\n")
	deliverCommit(t, root)
	base = deliverGit(t, root, "rev-parse", "HEAD")
	gitT(t, root, "checkout", "-q", "-b", "feat")
	write(t, filepath.Join(root, "docs", "more.md"), "# More\n")
	deliverCommit(t, root)
	return root, base
}

func TestT316AFullRunThatFoundNoProjectWithTestsIsTheTestedTree(t *testing.T) {
	root, base := noTestsBranch(t)
	emptyRun(t, root, `"scope": "full", "base": null, "no_testable_project": {"base": "`+base+`"}, `)
	if got := NoTestableProject(root, &execution.NoTestable{Base: base}); got != noTestableNote {
		t.Fatalf("the note:\n%s\nwant\n%s", got, noTestableNote)
	}
	c := deliverRun(t, root)
	if !c.Ready || len(c.Reasons) != 0 {
		t.Errorf("refused: %q", c.Reasons)
	}
	if len(c.Notes) != 1 || c.Notes[0] != noTestableNote {
		t.Errorf("notes: %q", c.Notes)
	}
	if tt := TestedTree(root, deliverChange, deliverGit(t, root, "rev-parse", "HEAD^{tree}")); tt.Why != "" || tt.Note != noTestableNote {
		t.Errorf("tested tree: %+v", tt)
	}
}

// refusedWith is a check of root refused with exactly reason for its last
// run, with no note of a run of nothing, and the tested tree's words as
// before (the full run named).
func refusedWith(t *testing.T, root, reason string) {
	t.Helper()
	c := deliverRun(t, root)
	if c.Ready || !deliverReason(c, `^`+regexp.QuoteMeta(reason)+`$`) {
		t.Errorf("reasons: %q\nwant: %q", c.Reasons, reason)
	}
	for _, n := range c.Notes {
		if n == noTestableNote || n == NothingSelected {
			t.Errorf("taken as a run of nothing: %q", n)
		}
	}
	if tt := TestedTree(root, deliverChange, deliverGit(t, root, "rev-parse", "HEAD^{tree}")); tt.Why != "its last test run holds no execution" || !tt.Full || tt.Note != "" {
		t.Errorf("tested tree: %+v", tt)
	}
}

func TestT316ARunOfNothingThatIsNotTakenNamesWhatClearsIt(t *testing.T) {
	const found = "the last test run did not pass: it ran no project and found none with tests here"
	t.Run("the base had a project with tests", func(t *testing.T) {
		root, base := noTestsBranch(t)
		emptyRun(t, root, `"scope": "full", "no_testable_project": {"base": "`+base+`", "at_base": ["a", "web"]}, `)
		refusedWith(t, root, found+", but the change's base has a, web with tests, a code check, or tests with no certain command: the change removes them or what runs them, which no run here tests; restore them and run `jhon executions run v` (the full run), or, if the change means to remove them, tell the owner, who decides")
	})
	t.Run("measured at another base", func(t *testing.T) {
		root, base := noTestsBranch(t)
		other := "0123456789abcdef0123456789abcdef01234567"
		emptyRun(t, root, `"scope": "full", "no_testable_project": {"base": "`+other+`"}, `)
		refusedWith(t, root, found+", measured at the change's base 0123456789ab, and the change's base is now "+base[:12]+": run `jhon executions run v` (the full run) again, then `jhon deliver check`")
	})
	t.Run("the base not read", func(t *testing.T) {
		root, _ := noTestsBranch(t)
		emptyRun(t, root, `"scope": "full", "no_testable_project": {"base_unread": "the tree of 0123456789ab: git cannot list it"}, `)
		refusedWith(t, root, found+", but the change's base was not read the same way (the tree of 0123456789ab: git cannot list it): run `jhon executions run v` (the full run) again; if it is not read again, tell the owner, who decides")
	})
	t.Run("the base is HEAD itself", func(t *testing.T) {
		root, base := noTestsBranch(t)
		// No default branch: main is renamed, and nothing names it.
		gitT(t, root, "branch", "-M", "main", "trunk")
		emptyRun(t, root, `"scope": "full", "no_testable_project": {"base": "`+base+`"}, `)
		refusedWith(t, root, found+", but the change's base is HEAD itself: no default branch (origin/HEAD, origin/main, origin/master, main or master) differs from it, so it cannot show the base had none either: deliver the change from a branch of its own off the default branch, then run `jhon executions run v` (the full run)")
	})
	t.Run("an unknown project", func(t *testing.T) {
		root, _ := noTestsBranch(t)
		emptyRun(t, root, `"scope": "full", "unknown_projects": [".", "svc"], `)
		refusedWith(t, root, "the last test run did not pass: it ran no project, since discovery marks ., svc unknown (tests may exist, but no test command is certain; `jhon status` says why): declare the command under test_command_override in openspec/config.yaml, then run `jhon executions run v` (the full run) and `jhon deliver check`")
	})
}

// The field counts only on a full run: an `--affected` run from another
// base or a unit's run that carries it is refused as before, with the full
// run named; and a full run of nothing whose record has no such field (an
// earlier jhon's) keeps its words (PRESERVE).
func TestT316OnlyAFullRunSaysItFoundNoProjectWithTests(t *testing.T) {
	t.Run("an affected run from another base", func(t *testing.T) {
		root, base := noTestsBranch(t)
		head := deliverGit(t, root, "rev-parse", "HEAD")
		emptyRun(t, root, `"scope": "affected", "base": "HEAD", "affected_from": "`+head+`", "no_testable_project": {"base": "`+base+`"}, `)
		refusedWith(t, root, fullRunReason)
	})
	t.Run("a unit's run", func(t *testing.T) {
		root, base := noTestsBranch(t)
		emptyRun(t, root, `"scope": "full", "unit": true, "no_testable_project": {"base": "`+base+`"}, `)
		refusedWith(t, root, fullRunReason)
	})
	t.Run("a full run of nothing with no such field", func(t *testing.T) {
		root, _ := noTestsBranch(t)
		emptyRun(t, root, `"scope": "full", `)
		refusedWith(t, root, fullRunReason)
	})
}

// A4 of the second look: the override line the note names for an exempt
// project parses, with the LDD config's own reader, to the key it means,
// for every path: a quote of each kind, a backslash, a colon, `#`, a
// leading `-`, `*`, `&`, `!`, `?`, `{`, `[`, a space at either end,
// non-ASCII, a YAML word. A path no form of that reader takes as written,
// or one typed refuses (a control character), gets no line.
func TestT316TheOverrideLineParsesToItsPath(t *testing.T) {
	for _, p := range []string{".", "web", "a/b", "py:x", "a b", "a #b", "it's", `say "hi"`, `a\b`, "-x", "*x", "&x", "!x", "?x", "{x}", "[x]", " x", "x ", "módulo", "日本", "true", "No", "1", "a: b"} {
		key, ok := overrideKey(p)
		if !ok {
			t.Errorf("%q: no line", p)
			continue
		}
		line := "  " + key + ": \"" + commandPlaceholder + "\""
		m := discover.ConfigMap("test_command_override:\n"+line+"\n", "test_command_override")
		if m == nil || len(m.Keys) != 1 || m.Keys[0] != p {
			t.Errorf("%q: the line %q reads as %v", p, line, m)
		}
		if v, _ := m.Get(p); v != commandPlaceholder {
			t.Errorf("%q: the value reads as %q", p, v)
		}
	}
	for _, p := range []string{`it's "x"`, `it's\x`, "a\x1b[31mb", "a\u202eb", "a\tb", ""} {
		if key, ok := overrideKey(p); ok {
			t.Errorf("%q: a line %q, which the reader cannot take as written", p, key)
		}
	}
}

// A5 of the second look: no control or format character of a path reaches
// the terminal from the notes and reasons T316 adds: the exempt list, a
// project's prefix, the base's and the unknown projects.
func TestT316APathsControlCharactersAreEscapedInTheNotes(t *testing.T) {
	root, base := noTestsBranch(t)
	bad := "a\x1b]0;owned\x07b"
	texts := []string{
		NoTestableProject(root, &execution.NoTestable{Base: base, Exempt: []string{bad}}),
		NoTestableProject(root, &execution.NoTestable{Base: base, Exempt: []string{bad, "web"}}),
		NoTestableSaid(root, &execution.NoTestable{Base: base, AtBase: []string{bad}}),
		NoTestableSaid(root, &execution.NoTestable{BaseUnread: bad}),
	}
	_, why := noTestable(root, &execution.LastRun{Complete: true, Scope: execution.Full, Unknown: []string{bad}}, "`jhon executions run v`")
	_, why2 := noTestable(root, &execution.LastRun{Complete: true, Scope: execution.Full, NoTestable: &execution.NoTestable{Base: base, AtBase: []string{bad}}}, "`jhon executions run v`")
	for _, s := range append(texts, why, why2) {
		if strings.ContainsAny(s, "\x1b\x07") || !strings.Contains(s, `a\x1b]0;owned\ab`) {
			t.Errorf("a path's control characters reach the terminal, or it is not named: %q", s)
		}
	}
}

// The third look's A1 (b): a base unread because of a link fails the same
// way at every run, so its refusal never says to run again: it names the
// link and the two ways out that work, declaring the tests (the lines the
// note gives for this repository) or replacing the link in the default
// branch; the owner only last.
func TestT316ABaseUnreadForALinkNamesTheWaysOut(t *testing.T) {
	root, _ := noTestsBranch(t)
	emptyRun(t, root, `"scope": "full", "no_testable_project": {"base_unread": "the tree of 0123456789ab: it holds \"docs/guide/tests\" as a link, under \"tests\", a name discovery reads, counts or walks: a link is never followed", "base_link": "docs/guide/tests"}, `)
	why := "the last test run did not pass: it ran no project and found none with tests here, but the change's base holds the link docs/guide/tests, which Jhon never follows and whose presence could change what discovery finds there, so no reading shows the base had no tests either, the same at every run: " +
		"Jhon finds a project by its package.json, go.mod, pyproject.toml or Cargo.toml, and test_command_override applies only to a project it finds: to have Jhon run this repository's tests, add a package.json at its root holding `{\"private\": true, \"scripts\": {\"test\": \"<the command that runs them>\"}}`, which the full run runs as `npm test`" +
		"; or replace the link in the default branch with the file or folder it names, then run `jhon executions run v` (the full run); if neither fits, tell the owner, who decides"
	refusedWith(t, root, why)
	n := &execution.NoTestable{BaseUnread: "x", BaseLink: "docs/guide/tests"}
	if said := NoTestableSaid(root, n); strings.Contains(said, "again") || !strings.Contains(said, "docs/guide/tests") || !strings.Contains(said, "replace the link in the default branch") {
		t.Errorf("the run's note: %s", said)
	}
}
