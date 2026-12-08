package deliver

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T278 option B: a run with the change's base whose every selected project's
// tests are left to the PR's CI (lib changed, no test module of it did, and
// its pytest-testmon record is missing since its first run was cut) runs
// nothing and is the tested tree, with the note; its record says where it
// measured from.
func TestARunThatLeftEveryProjectToTheCIIsTheTestedTree(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	p.Sliced(t)
	lddtest.Equal(t, p.Cut(t).Code, 1, "the first run, cut: lib has no record")
	// The change's base is the slice's start: main moves there, and the change
	// goes on, on a branch of its own, with one file that is no test module.
	support.Git(t, p.Root, "branch", "-f", "main", "slice")
	support.Git(t, p.Root, "checkout", "-q", "-b", "feat2")
	support.Write(t, p.Root, map[string]string{"lib/other.py": "Y = 2\n"})
	support.Git(t, p.Root, "commit", "-qam", "lib only")
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "main", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	notes := strings.Join(lddtest.NotesOf(t, r.Stdout), "\n")
	lddtest.Match(t, notes, `no test module of it changed, so none runs here, and the rest is left to the PR's CI`)
	lddtest.Match(t, notes, `(?m)^no project selected; the record holds no execution$`)
	rec := lddtest.ReadRecord(t, p.Root)
	lddtest.Equal(t, len(rec["executions"].([]any)), 0)
	lddtest.Equal(t, rec["scope"], "full", "lib, the one project, was selected, and left to the CI")
	lddtest.Equal(t, rec["affected_from"], strings.TrimSpace(support.Git(t, p.Root, "rev-parse", "main")))
	support.Git(t, p.Root, "add", "-A")
	support.Git(t, p.Root, "commit", "-qm", "record")

	d := p.Jhon(t, nil, "deliver", "check", "c1", "--json")
	c := lddtest.Object(t, d.Stdout)
	for _, reason := range c["reasons"].([]any) {
		if s := reason.(string); strings.Contains(s, "test run") || strings.Contains(s, "tested tree") {
			t.Errorf("refused: %s", s)
		}
	}
	lddtest.Equal(t, slices.Contains(c["notes"].([]any), any("the last test run (`--affected` from the change's base) ran no test here: the change selects no project's tests, or leaves every selected project's tests to the PR's CI, so the PR's CI tests it")), true, c["notes"])
}

// T314: in a workspace member, the reasons of its delivery check name the
// run that writes its entry, `jhon executions run <change> --repo <name>`,
// never the plain run, which in a member writes a record of its own.
func TestAMembersReasonsNameItsOwnRun(t *testing.T) {
	t.Parallel()
	f := lddtest.WorkspaceFixture(t)
	const order = "; order: a passing run (`jhon executions run c --repo lib`), commit the tree it tested, then `jhon deliver check`"
	check := func() []any {
		t.Helper()
		r := f.Run(t, f.Lib, "deliver", "check", "c", "--json")
		lddtest.Equal(t, r.Code, 1, r.Out())
		return lddtest.Object(t, r.Stdout)["reasons"].([]any)
	}
	lddtest.Equal(t, f.Run(t, f.Lib, "executions", "run", "c", "--repo", "lib").Code, 0)

	// Edited after the run, uncommitted.
	support.Write(t, f.Lib, map[string]string{"a/b.go": "package a\n"})
	reasons := check()
	lddtest.Equal(t, lddtest.AnyMatch(reasons, `^the working tree is not clean \(commit or remove the uncommitted changes\), and 1 file\(s\) changed after its last test run \(a/b\.go\)`+regexp.QuoteMeta(order)+`$`), true, reasons)
	// Committed after the run.
	lddtest.Commit(t, f.Lib, "more")
	reasons = check()
	lddtest.Equal(t, lddtest.AnyMatch(reasons, `^HEAD's tree is not the tested tree: 1 path\(s\) differ \(a/b\.go\); test this revision`+regexp.QuoteMeta(order)+`$`), true, reasons)
	lddtest.Equal(t, lddtest.AnyMatch(reasons, "`jhon executions run`"), false, reasons)
	// With no run yet, as before: its own run, named.
	support.Write(t, f.App, map[string]string{"ldd/changes/c/execution-record.json": "{}\n"})
	lddtest.Equal(t, check(), []any{"no recorded test run: run jhon executions run c --repo lib (" + filepath.Join(f.App, "ldd", "changes", "c", "execution-record.json") + ", repos.lib)"})
}

// T278 B1 (the adversarial round, S5): where no default branch differs from
// HEAD, the change's base is HEAD itself, and a run from HEAD of committed
// code selects nothing. Here the default branch is trunk, with
// origin/trunk and no origin/HEAD (made with update-ref): that run is no
// tested tree, the merge check names the full run, and route-guard refuses
// `gh pr merge` for the commit.
func TestARunFromHEADIsNoTestedTreeWhenTheBaseIsHEAD(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	support.Git(t, root, "branch", "-M", "trunk")
	support.Git(t, root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"a/a.go": "package a\n\nvar X = 1\n"})
	lddtest.Commit(t, root, "the change")
	r := lddtest.JhonGit(t, root, "executions", "run", lddtest.DeliverChange, "--affected", "HEAD", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), `(?m)^no project selected; the record holds no execution$`)
	head := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	lddtest.Equal(t, lddtest.Object(t, support.Read(t, filepath.Join(root, lddtest.DeliverDir, "execution-record.json")))["affected_from"], head)
	// The record is left uncommitted, as the check allows: HEAD stays the base.

	c := lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, c.Code, 1, c.Out())
	lddtest.Equal(t, slices.Contains(c.JSON["reasons"].([]any), any("the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`")), true, c.JSON["reasons"])
	lddtest.Equal(t, lddtest.AnyMatch(c.JSON["notes"], "ran no test here"), false, c.JSON["notes"])

	sha := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	payload := `{"tool_name": "Bash", "cwd": "` + root + `", "permission_mode": "default", "tool_input": {"command": "gh pr merge 1 --squash --match-head-commit ` + sha + `"}}`
	g := support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "route-guard"}, Env: support.Env(), Stdin: payload})
	lddtest.Equal(t, g.Code, 2, "gh pr merge of an untested commit", g.Out())
}

// T278 A8 (the second look): a change that, after its RED and GREEN,
// declares its own code inert in the LDD config and adds more code selects
// nothing with `--affected main`; that run is no tested tree, so the merge
// check names the full run. Option B takes no run of nothing where the
// change edits the config the run read its settings from.
func TestARunOfNothingAfterTheConfigDeclaresTheCodeInertIsRefused(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "test ! -f red")
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"a/a.go": "package a\n\nvar X = 1\n", "a/a_test.go": "package a\n", "a/red": ""})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", lddtest.DeliverChange, "--affected", "main").Code, 1, "RED")
	if err := os.Remove(filepath.Join(root, "a", "red")); err != nil {
		t.Fatal(err)
	}
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", lddtest.DeliverChange, "--affected", "main").Code, 0, "GREEN")
	lddtest.Commit(t, root, "the change, green")
	config := support.Read(t, filepath.Join(root, "openspec", "config.yaml"))
	support.Write(t, root, map[string]string{"openspec/config.yaml": config + "executions_inert: [a/]\n", "a/b.go": "package a\n\nvar B = 1\n"})
	lddtest.Commit(t, root, "inert, and more code")
	r := lddtest.JhonGit(t, root, "executions", "run", lddtest.DeliverChange, "--affected", "main", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), `(?m)^no project selected; the record holds no execution$`)
	lddtest.Commit(t, root, "record")

	c := lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, c.Code, 1, c.Out())
	lddtest.Equal(t, slices.Contains(c.JSON["reasons"].([]any), any("the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`")), true, c.JSON["reasons"])
	lddtest.Equal(t, lddtest.AnyMatch(c.JSON["notes"], "ran no test here"), false, c.JSON["notes"])
}
