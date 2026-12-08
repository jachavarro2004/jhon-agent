package status

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T146g (L1273, L1274): the F5 bench measured small tasks at 20-28 turns
// against 5-8 without Jhon. G1: on the default branch with no change, status
// and a bare `jhon executions run` name the exact commands a small change
// starts with, never `start-change`, which is no command. G2: a small change
// is delivered as GREEN run, commit, `jhon deliver check`; a check before the
// commit says so, never to run the tests again. G3: a small change keeps no
// tasks.md, archive, light verify or todo list.

// smallStart is the command line status prints on the default branch.
const smallStart = "git switch -c <name>, then jhon executions run"

// smallStartNote is the start of the note that says it.
const smallStartNote = "no active change under openspec/changes/: a small change (one component, under the advisory size, not high risk) starts on a branch of its own: `git switch -c <name>`, then `jhon executions run` while its new test fails (RED) and again once it passes (GREEN); a change that is not small (several components, over the advisory size, or high risk): before you finish, start one (tasks.md) and record a run (`jhon executions run`)"

// onMain is lddtest.SmallRepo back on main: no change is selected.
func onMain(t *testing.T) string {
	t.Helper()
	root := lddtest.SmallRepo(t)
	support.Git(t, root, "checkout", "-q", "main")
	return root
}

func TestStatusOnTheDefaultBranchNamesTheSmallChangeCommands(t *testing.T) {
	t.Parallel()
	root := onMain(t)
	h := lddtest.JhonGit(t, root, "status")
	lddtest.Equal(t, h.Code, 0, h.Stderr)
	lddtest.Match(t, h.Stdout, `(?m)^command     `+regexp.QuoteMeta(smallStart)+`$`)
	lddtest.Match(t, h.Stdout, `(?m)^  - `+regexp.QuoteMeta(smallStartNote)+`$`)
	lddtest.NoMatch(t, h.Stdout, `start-change`)
	b := lddtest.JhonGit(t, root, "status", "--brief")
	lddtest.Equal(t, b.Code, 0, b.Stderr)
	lddtest.Match(t, b.Stdout, `(?m)^command     `+regexp.QuoteMeta(smallStart)+`$`)
	lddtest.NoMatch(t, b.Stdout, `start-change`)
	// The JSON keeps its vocabulary's next action; its note names the commands.
	s := lddtest.Object(t, lddtest.JhonGit(t, root, "status", "--json").Stdout)
	lddtest.Equal(t, s["next"], "start-change")
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^"+regexp.QuoteMeta(smallStartNote)+"$"), true, s["notes"])
}

func TestExecutionsRunOnTheDefaultBranchNamesTheSmallChangeCommands(t *testing.T) {
	t.Parallel()
	root := onMain(t)
	r := lddtest.JhonGit(t, root, "executions", "run")
	lddtest.Equal(t, r.Code, 2, r.Out())
	lddtest.Equal(t, r.Stdout, "")
	lddtest.Equal(t, r.Stderr, "jhon executions: no change named, and jhon status selects none on this branch: "+smallStartNote+"\n")
}

func TestHelpNamesNoStartChange(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"--help"}, {"status", "--help"}} {
		r := lddtest.JhonGit(t, t.TempDir(), args...)
		lddtest.Equal(t, r.Code, 0, args, r.Out())
		lddtest.Match(t, r.Stdout, `jhon status`, args)
		lddtest.NoMatch(t, r.Stdout, `start-change`, args)
	}
}

// commitThenCheck is the reason a check before the commit gives when the
// last GREEN run tested the working tree as it is.
const commitThenCheck = "the working tree is not clean, and the last test run passed on it as it is: commit it, then `jhon deliver check feat-small-fix`, with no re-run"

func TestDeliverCheckBeforeTheCommitSaysCommitThenCheck(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	redThenGreen(t, root)
	d := lddtest.JhonGit(t, root, "deliver", "check", lddtest.SmallChange, "--json")
	lddtest.Equal(t, d.Code, 1, d.Out())
	c := lddtest.Object(t, d.Stdout)
	lddtest.Equal(t, c["reasons"], []any{commitThenCheck})
	h := lddtest.JhonGit(t, root, "deliver", "check", lddtest.SmallChange)
	lddtest.NoMatch(t, h.Stdout+h.Stderr, "jhon executions run", "no re-run asked")
	lddtest.Commit(t, root, "small fix")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "deliver", "check", lddtest.SmallChange).Code, 0, "ready once committed")

	// Edited after its GREEN run: the run did not test this tree.
	edited := lddtest.SmallRepo(t)
	redThenGreen(t, edited)
	support.Write(t, edited, map[string]string{"a/b.go": "package a\n\nvar B = 2\n"})
	e := lddtest.Object(t, lddtest.JhonGit(t, edited, "deliver", "check", lddtest.SmallChange, "--json").Stdout)
	lddtest.Equal(t, lddtest.AnyMatch(e["reasons"], "^"+regexp.QuoteMeta(commitThenCheck)), false, e["reasons"])
	lddtest.Equal(t, lddtest.AnyMatch(e["reasons"], `order: a passing run \(`+"`jhon executions run`"+`\), commit the tree it tested, then `+"`jhon deliver check`"), true, e["reasons"])
	for _, r := range e["reasons"].([]any) {
		if strings.Contains(r.(string), "on the clean tree") {
			t.Errorf("a reason asks for a run after the commit: %s", r)
		}
	}
}

// smallKeepsNo is the words every text that exempts a small change shares.
const smallKeepsNo = "keeps no tasks.md, archive, light verify or todo list"

func TestSmallChangeKeepsNoLightVerify(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	lddtest.RedGreenRuns(t, root, lddtest.SmallChange)
	s := lddtest.StatusJSON(t, root, lddtest.SmallChange)
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], `^light verify due`), false, s["notes"])
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], `^small change .*`+regexp.QuoteMeta(smallKeepsNo)), true, s["notes"])
}
