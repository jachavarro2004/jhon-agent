package status

import (
	"regexp"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T288 (L10 A7): in a folder that is no git repository there is no branch
// for a small change to start on: status's start note says a change starts
// as its folder there, and that git needs the owner's consent, never to run
// `git switch -c`; the next step stays start-change. A repository keeps
// T146g's commands (TestStatusOnTheDefaultBranchNamesTheSmallChangeCommands).
func TestStartOutsideGitNamesTheFolderNotABranch(t *testing.T) {
	t.Parallel()
	root := lddtest.Temp(t)
	support.Write(t, root, map[string]string{
		"a/go.mod":             "module example.com/a\n",
		"openspec/config.yaml": "test_command_override:\n  a: \"true\"\n",
	})
	want := "no active change under openspec/changes/ and no git repository here: a change starts as its folder, `openspec/changes/<name>/tasks.md`; a small change on a branch of its own needs git, which is initialised only with the owner's consent"
	s := lddtest.Object(t, lddtest.JhonGit(t, root, "status", "--json").Stdout)
	lddtest.Equal(t, s["next"], "start-change")
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^"+regexp.QuoteMeta(want)+"$"), true, s["notes"])
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "git switch -c"), false, s["notes"])
	h := lddtest.JhonGit(t, root, "status")
	lddtest.Equal(t, h.Code, 0, h.Out())
	lddtest.NoMatch(t, h.Stdout, `git switch -c`)
	lddtest.NoMatch(t, h.Stdout, `(?m)^command `)
}
