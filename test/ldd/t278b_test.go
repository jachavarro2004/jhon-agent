package ldd

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T278 option B: a run with the change's base whose every selected project's
// tests are left to the PR's CI (lib changed, no test module of it did, and
// its pytest-testmon record is missing since its first run was cut) runs
// nothing and is the tested tree, with the note; its record says where it
// measured from.
func TestT278bARunThatLeftEveryProjectToTheCIIsTheTestedTree(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	p.sliced(t)
	equal(t, p.cut(t).Code, 1, "the first run, cut: lib has no record")
	// The change's base is the slice's start: main moves there, and the change
	// goes on, on a branch of its own, with one file that is no test module.
	support.Git(t, p.root, "branch", "-f", "main", "slice")
	support.Git(t, p.root, "checkout", "-q", "-b", "feat2")
	support.Write(t, p.root, map[string]string{"lib/other.py": "Y = 2\n"})
	support.Git(t, p.root, "commit", "-qam", "lib only")
	r := p.jhon(t, nil, "executions", "run", "c1", "--affected", "main", "--json")
	equal(t, r.Code, 0, r.Out())
	notes := strings.Join(notesOf(t, r.Stdout), "\n")
	match(t, notes, `no test module of it changed, so none runs here, and the rest is left to the PR's CI`)
	match(t, notes, `(?m)^no project selected; the record holds no execution$`)
	rec := readRecord(t, p.root)
	equal(t, len(rec["executions"].([]any)), 0)
	equal(t, rec["scope"], "full", "lib, the one project, was selected, and left to the CI")
	equal(t, rec["affected_from"], strings.TrimSpace(support.Git(t, p.root, "rev-parse", "main")))
	support.Git(t, p.root, "add", "-A")
	support.Git(t, p.root, "commit", "-qm", "record")

	d := p.jhon(t, nil, "deliver", "check", "c1", "--json")
	c := object(t, d.Stdout)
	for _, reason := range c["reasons"].([]any) {
		if s := reason.(string); strings.Contains(s, "test run") || strings.Contains(s, "tested tree") {
			t.Errorf("refused: %s", s)
		}
	}
	equal(t, slices.Contains(c["notes"].([]any), any("the last test run (`--affected` from the change's base) ran no test here: the change selects no project's tests, or leaves every selected project's tests to the PR's CI, so the PR's CI tests it")), true, c["notes"])
}

// T314: in a workspace member, the reasons of its delivery check name the
// run that writes its entry, `jhon executions run <change> --repo <name>`,
// never the plain run, which in a member writes a record of its own.
func TestT314AMembersReasonsNameItsOwnRun(t *testing.T) {
	t.Parallel()
	f := workspaceFixture(t)
	const order = "; order: a passing run (`jhon executions run c --repo lib`), commit the tree it tested, then `jhon deliver check`"
	check := func() []any {
		t.Helper()
		r := f.run(t, f.lib, "deliver", "check", "c", "--json")
		equal(t, r.Code, 1, r.Out())
		return object(t, r.Stdout)["reasons"].([]any)
	}
	equal(t, f.run(t, f.lib, "executions", "run", "c", "--repo", "lib").Code, 0)

	// Edited after the run, uncommitted.
	support.Write(t, f.lib, map[string]string{"a/b.go": "package a\n"})
	reasons := check()
	equal(t, anyMatch(reasons, `^the working tree is not clean \(commit or remove the uncommitted changes\), and 1 file\(s\) changed after its last test run \(a/b\.go\)`+regexp.QuoteMeta(order)+`$`), true, reasons)
	// Committed after the run.
	commit(t, f.lib, "more")
	reasons = check()
	equal(t, anyMatch(reasons, `^HEAD's tree is not the tested tree: 1 path\(s\) differ \(a/b\.go\); test this revision`+regexp.QuoteMeta(order)+`$`), true, reasons)
	equal(t, anyMatch(reasons, "`jhon executions run`"), false, reasons)
	// With no run yet, as before: its own run, named.
	support.Write(t, f.app, map[string]string{"ldd/changes/c/execution-record.json": "{}\n"})
	equal(t, check(), []any{"no recorded test run: run jhon executions run c --repo lib (" + filepath.Join(f.app, "ldd", "changes", "c", "execution-record.json") + ", repos.lib)"})
}

// T278 B1 (the adversarial round, S5): where no default branch differs from
// HEAD, the change's base is HEAD itself, and a run from HEAD of committed
// code selects nothing. Here the default branch is trunk, with
// origin/trunk and no origin/HEAD (made with update-ref): that run is no
// tested tree, the merge check names the full run, and route-guard refuses
// `gh pr merge` for the commit.
func TestT278bARunFromHEADIsNoTestedTreeWhenTheBaseIsHEAD(t *testing.T) {
	t.Parallel()
	root := deliverProject(t, "true")
	support.Git(t, root, "branch", "-M", "trunk")
	support.Git(t, root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"a/a.go": "package a\n\nvar X = 1\n"})
	commit(t, root, "the change")
	r := jhonGit(t, root, "executions", "run", deliverChange, "--affected", "HEAD", "--json")
	equal(t, r.Code, 0, r.Out())
	match(t, strings.Join(notesOf(t, r.Stdout), "\n"), `(?m)^no project selected; the record holds no execution$`)
	head := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	equal(t, object(t, support.Read(t, filepath.Join(root, deliverDir, "execution-record.json")))["affected_from"], head)
	// The record is left uncommitted, as the check allows: HEAD stays the base.

	c := check(t, root, "--action", "merge")
	equal(t, c.Code, 1, c.Out())
	equal(t, slices.Contains(c.json["reasons"].([]any), any("the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`")), true, c.json["reasons"])
	equal(t, anyMatch(c.json["notes"], "ran no test here"), false, c.json["notes"])

	sha := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	payload := `{"tool_name": "Bash", "cwd": "` + root + `", "permission_mode": "default", "tool_input": {"command": "gh pr merge 1 --squash --match-head-commit ` + sha + `"}}`
	g := support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "route-guard"}, Env: support.Env(), Stdin: payload})
	equal(t, g.Code, 2, "gh pr merge of an untested commit", g.Out())
}

// T278 A8 (the second look): a change that, after its RED and GREEN,
// declares its own code inert in the LDD config and adds more code selects
// nothing with `--affected main`; that run is no tested tree, so the merge
// check names the full run. Option B takes no run of nothing where the
// change edits the config the run read its settings from.
func TestT278cARunOfNothingAfterTheConfigDeclaresTheCodeInertIsRefused(t *testing.T) {
	t.Parallel()
	root := deliverProject(t, "test ! -f red")
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"a/a.go": "package a\n\nvar X = 1\n", "a/a_test.go": "package a\n", "a/red": ""})
	equal(t, jhonGit(t, root, "executions", "run", deliverChange, "--affected", "main").Code, 1, "RED")
	if err := os.Remove(filepath.Join(root, "a", "red")); err != nil {
		t.Fatal(err)
	}
	equal(t, jhonGit(t, root, "executions", "run", deliverChange, "--affected", "main").Code, 0, "GREEN")
	commit(t, root, "the change, green")
	config := support.Read(t, filepath.Join(root, "openspec", "config.yaml"))
	support.Write(t, root, map[string]string{"openspec/config.yaml": config + "executions_inert: [a/]\n", "a/b.go": "package a\n\nvar B = 1\n"})
	commit(t, root, "inert, and more code")
	r := jhonGit(t, root, "executions", "run", deliverChange, "--affected", "main", "--json")
	equal(t, r.Code, 0, r.Out())
	match(t, strings.Join(notesOf(t, r.Stdout), "\n"), `(?m)^no project selected; the record holds no execution$`)
	commit(t, root, "record")

	c := check(t, root, "--action", "merge")
	equal(t, c.Code, 1, c.Out())
	equal(t, slices.Contains(c.json["reasons"].([]any), any("the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`")), true, c.json["reasons"])
	equal(t, anyMatch(c.json["notes"], "ran no test here"), false, c.json["notes"])
}
