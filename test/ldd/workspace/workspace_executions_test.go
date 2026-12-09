package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T57 slice 6 (L1315): the tests of a workspace's member are run by
// `jhon executions run <change> --repo <name>`, in the primary or in any
// member, and recorded in the primary's record of the change under
// `repos.<name>`; `jhon deliver check <change>` in the member reads that
// entry with the tested-tree rules; tasks.md slices name their repository
// with `Repo: <name>`.

func headTree(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(support.Git(t, dir, "rev-parse", "HEAD^{tree}"))
}

// E1: a run with --repo, in the primary or in the member, runs the member's
// own test command and records it under repos.<name>; the primary's own run
// keeps that entry, and the entry keeps the primary's run.
func TestWorkspaceExecutionsRunPerRepo(t *testing.T) {
	t.Parallel()
	f := lddtest.WorkspaceFixture(t)

	r := f.Run(t, f.App, "executions", "run", "c", "--repo", "lib")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, strings.Count(r.Stderr, "suite priority lowered; xdist auto <= "), 1)
	lddtest.Match(t, r.Stdout, `(?m)^==> a: grep -q good a\.go$`)
	lddtest.Match(t, r.Stdout, `(?m)^jhon executions: pass, exit 0 \(3 of 3 passed; record ldd/changes/c/execution-record\.json, repos\.lib\)$`)
	rec := f.Record(t)
	repos, _ := rec["repos"].(map[string]any)
	lib, _ := repos["lib"].(map[string]any)
	ks := []string{}
	for k := range lib {
		ks = append(ks, k)
	}
	// T223: the entry says when the run ended; a first run keeps no history.
	lddtest.Equal(t, len(ks), 6, ks)
	lddtest.Match(t, lib["timestamp"].(string), `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`)
	lddtest.Equal(t, lib["working_tree"], headTree(t, f.Lib))
	lddtest.Equal(t, lib["after_working_tree"], headTree(t, f.Lib))
	lddtest.Equal(t, lib["passed"], true)
	lddtest.Equal(t, lib["complete"], true)
	ex := lib["executions"].([]any)[0].(map[string]any)
	lddtest.Equal(t, ex["project"], "a")
	lddtest.Equal(t, ex["command"], "grep -q good a.go")
	lddtest.Equal(t, ex["status"], "pass")
	// The primary ran nothing of its own: no last run in its status.
	lddtest.Equal(t, rec["executions"], nil)
	lddtest.Equal(t, statusOf(t, f, f.App)["tests"], nil)

	// The primary's own run, as today, keeps the member's entry.
	r = f.Run(t, f.App, "executions", "run", "c")
	lddtest.Equal(t, r.Code, 0, r.Out())
	rec = f.Record(t)
	lddtest.Equal(t, rec["executions"].([]any)[0].(map[string]any)["project"], "p")
	lddtest.Equal(t, rec["repos"].(map[string]any)["lib"], lib)

	// From the member, a failing run replaces the entry; the primary's run stays.
	support.Write(t, f.Lib, map[string]string{"a/a.go": "package a // bad\n"})
	r = f.Run(t, f.Lib, "executions", "run", "c", "--repo", "lib", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	sum := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, sum["repo"], "lib")
	lddtest.Equal(t, sum["passed"], false)
	again := f.Record(t)
	lddtest.Equal(t, again["executions"], rec["executions"])
	lib = again["repos"].(map[string]any)["lib"].(map[string]any)
	lddtest.Equal(t, lib["passed"], false)
	lddtest.Equal(t, lib["executions"].([]any)[0].(map[string]any)["status"], "fail")
	lddtest.Equal(t, lib["working_tree"] == headTree(t, f.Lib), false)

	// Refusals write nothing.
	before := support.Read(t, filepath.Join(f.App, "ldd", "changes", "c", "execution-record.json"))
	for _, c := range []struct {
		dir    string
		args   []string
		stderr string
	}{
		{f.App, []string{"executions", "run", "c", "--repo", "web"}, "jhon executions: the workspace of " + f.App + " lists no member web (members: lib)\n"},
		{f.Lib, []string{"executions", "run", "nope", "--repo", "lib"}, "jhon executions: ldd/changes/nope/ does not exist or is not an active change under " + f.App + "\n"},
		{f.Lib, []string{"executions", "run", "--repo", "lib"}, "jhon executions: --repo needs the change named: jhon executions run <change> --repo <name>\n"},
		{f.Lib, []string{"executions", "run", "c", "--repo", "lib", "--affected", "main"}, "jhon executions: --repo runs the member's whole test command: --affected, --dry-run and --jobs are not taken with it\n"},
	} {
		r := f.Run(t, c.dir, c.args...)
		lddtest.Equal(t, r.Code, 2, c.args, r.Out())
		lddtest.Equal(t, r.Stderr, c.stderr, c.args)
	}
	lddtest.Equal(t, support.Read(t, filepath.Join(f.App, "ldd", "changes", "c", "execution-record.json")), before)

	// Outside a workspace --repo is refused, and nothing is written.
	plain := lddtest.DeliverProject(t, "true")
	r = lddtest.JhonGit(t, plain, "executions", "run", lddtest.DeliverChange, "--repo", "lib")
	lddtest.Equal(t, r.Code, 2, r.Out())
	lddtest.Equal(t, r.Stderr, "jhon executions: --repo needs a multi-repository workspace, and "+plain+" is in none (no workspace pointer)\n")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(plain, lddtest.DeliverDir, "execution-record.json")), false)
	// A run with no member's entry writes no repos key.
	r = lddtest.JhonGit(t, plain, "executions", "run", lddtest.DeliverChange)
	lddtest.Equal(t, r.Code, 0, r.Out())
	_, has := lddtest.Object(t, support.Read(t, filepath.Join(plain, lddtest.DeliverDir, "execution-record.json")))["repos"]
	lddtest.Equal(t, has, false)
}

func statusOf(t *testing.T, f lddtest.WsFixture, dir string) map[string]any {
	t.Helper()
	return lddtest.Object(t, f.Run(t, dir, "status", "c", "--json").Stdout)
}

// E2: a slice's `Repo: <name>` line is its repository, in status's JSON
// and in its slices line.
func TestWorkspaceSliceRepo(t *testing.T) {
	t.Parallel()
	f := lddtest.WorkspaceFixture(t)
	s := statusOf(t, f, f.App)
	sl := s["tasks"].(map[string]any)["slices"].([]any)
	_, has := sl[0].(map[string]any)["repo"]
	lddtest.Equal(t, has, false, sl[0])
	lddtest.Equal(t, sl[1].(map[string]any)["repo"], "lib")
	lddtest.Equal(t, sl[0].(map[string]any)["delivers"], "the core")
	r := f.Run(t, f.App, "status", "c")
	lddtest.Match(t, r.Stdout, `(?m)^slices      0/2 done, current Slice 1: core \(0/1 checked\), next Slice 2: lib side \(0/1 checked, repo lib\)$`)
}

// E3: deliver check in a member reads its entry in the primary's record
// with the tested-tree rules: a passing, complete, undisturbed run whose
// tested tree is HEAD's, the tree clean.
func TestWorkspaceDeliverCheckInAMember(t *testing.T) {
	t.Parallel()
	f := lddtest.WorkspaceFixture(t)
	recFile := filepath.Join(f.App, "ldd", "changes", "c", "execution-record.json")
	check := func() (support.Result, map[string]any) {
		t.Helper()
		r := f.Run(t, f.Lib, "deliver", "check", "c", "--json")
		return r, lddtest.Object(t, r.Stdout)
	}
	reasonsOf := func(c map[string]any) string { b, _ := json.Marshal(c["reasons"]); return string(b) }
	// The primary's change has its RED before GREEN, which a member's merge
	// check holds (T272, as its PR's refusal did).
	support.Write(t, f.App, map[string]string{"ldd/changes/c/execution-record.json": `{"timestamp":"2026-01-01T00:01:00.000Z","complete":true,"scope":"full","executions":[{"project":"p","command":"true","status":"pass","exit_code":0}],"history":[{"timestamp":"2026-01-01T00:00:00.000Z","passed":false}]}` + "\n"})

	// No entry yet.
	r, c := check()
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, c["reasons"], []any{"no recorded test run: run jhon executions run c --repo lib (" + recFile + ", repos.lib)"})

	// A pass on uncommitted work: commit it, with no re-run.
	support.Write(t, f.Lib, map[string]string{"a/a.go": "package a // good, v2\n", "a/a_test.go": "package a // v2\n"})
	lddtest.Equal(t, f.Run(t, f.Lib, "executions", "run", "c", "--repo", "lib").Code, 0)
	r, c = check()
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, c["reasons"], []any{"the working tree is not clean, and the last test run passed on it as it is: commit it, then `jhon deliver check c`, with no re-run"})
	lddtest.Commit(t, f.Lib, "v2")
	r, c = check()
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, c["ready"], true)
	lddtest.Equal(t, c["tested_tree"], headTree(t, f.Lib))
	lddtest.Equal(t, c["tested_commit"], nil)
	// The ready check's record stays out of both trees.
	lddtest.Equal(t, strings.TrimSpace(support.Git(t, f.Lib, "status", "--porcelain")), "")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(f.App, "ldd", "changes", "c", "delivery.json")), false)
	// The text form names the same.
	r = f.Run(t, f.Lib, "deliver", "check", "c")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^merge  ready$`)
	lddtest.Match(t, r.Stdout, `(?m)^tested  none  tree `+headTree(t, f.Lib)+`$`)

	// A commit after the run: HEAD's tree is not the tested tree.
	support.Write(t, f.Lib, map[string]string{"a/b.go": "package a\n", "a/b_test.go": "package a\n"})
	lddtest.Commit(t, f.Lib, "more")
	r, c = check()
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, reasonsOf(c), regexp.QuoteMeta("HEAD's tree is not the tested tree: 2 path(s) differ (a/b.go, a/b_test.go); test this revision"))

	// A failing run.
	support.Write(t, f.Lib, map[string]string{"a/a.go": "package a // bad\n", "a/a_test.go": "package a // bad\n"})
	lddtest.Commit(t, f.Lib, "bad")
	lddtest.Equal(t, f.Run(t, f.Lib, "executions", "run", "c", "--repo", "lib").Code, 1)
	r, c = check()
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, c["reasons"], []any{"the last test run did not pass: a"})

	// A run whose tree changed while it ran, or that did not finish.
	support.Write(t, f.Lib, map[string]string{"a/a.go": "package a // good\n", "a/a_test.go": "package a // good\n"})
	lddtest.Commit(t, f.Lib, "good")
	lddtest.Equal(t, f.Run(t, f.Lib, "executions", "run", "c", "--repo", "lib").Code, 0)
	_, c = check()
	lddtest.Equal(t, c["ready"], true, c)
	original := support.Read(t, recFile)
	tree := headTree(t, f.Lib)
	other := strings.TrimSpace(support.Git(t, f.App, "rev-parse", "HEAD^{tree}"))
	support.Write(t, f.App, map[string]string{"ldd/changes/c/execution-record.json": strings.Replace(original, `"after_working_tree": "`+tree+`"`, `"after_working_tree": "`+other+`"`, 1)})
	r, c = check()
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, c["reasons"], []any{"the candidate changed during the last test run: what was tested is not one revision; run the tests again"})
	partial := lddtest.Object(t, original)
	partial["repos"].(map[string]any)["lib"].(map[string]any)["complete"] = false
	unfinished, _ := json.Marshal(partial)
	support.Write(t, f.App, map[string]string{"ldd/changes/c/execution-record.json": string(unfinished)})
	r, c = check()
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, c["reasons"], []any{"the last test run did not finish: its record is partial"})

	// The primary's own check reads its own run, not the member's: with the
	// primary's run taken out, it has none.
	own := lddtest.Object(t, original)
	for _, k := range []string{"timestamp", "complete", "scope", "executions", "history"} {
		delete(own, k)
	}
	membersOnly, _ := json.Marshal(own)
	support.Write(t, f.App, map[string]string{"ldd/changes/c/execution-record.json": string(membersOnly)})
	r = f.Run(t, f.App, "deliver", "check", "c", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, reasonsOf(lddtest.Object(t, r.Stdout)), regexp.QuoteMeta("no recorded test run: run jhon executions run c (ldd/changes/c/execution-record.json)"))
}

// E3 (L1323): a member's run whose test command edits the tree it tests is
// no delivery evidence, even once that edit is committed; nor is a run that
// saw an untracked file that is gone.
func TestMemberDeliverRefusesMidRunEditAndVanishedFile(t *testing.T) {
	t.Parallel()
	f := lddtest.WorkspaceFixture(t)
	notReady := func(why string) {
		t.Helper()
		r := f.Run(t, f.Lib, "deliver", "check", "c")
		lddtest.Equal(t, r.Code, 1, r.Out())
		lddtest.Match(t, r.Stdout, regexp.QuoteMeta(why))
	}
	support.Write(t, f.Lib, map[string]string{"ldd/config.yaml": "test_command_override:\n  a: \"grep -q good a.go && echo 'package a // good, edited' > a.go\"\n"})
	lddtest.Commit(t, f.Lib, "editing test")
	lddtest.Equal(t, f.Run(t, f.Lib, "executions", "run", "c", "--repo", "lib").Code, 0)
	notReady("the candidate changed during the last test run")
	lddtest.Commit(t, f.Lib, "the edit")
	notReady("the candidate changed during the last test run")

	support.Write(t, f.Lib, map[string]string{"ldd/config.yaml": "test_command_override:\n  a: \"grep -q good a.go\"\n"})
	lddtest.Commit(t, f.Lib, "plain test")
	support.Write(t, f.Lib, map[string]string{"a/u.txt": "untracked\n"})
	lddtest.Equal(t, f.Run(t, f.Lib, "executions", "run", "c", "--repo", "lib").Code, 0)
	if err := os.Remove(filepath.Join(f.Lib, "a", "u.txt")); err != nil {
		t.Fatal(err)
	}
	notReady("HEAD's tree is not the tested tree")
}

// T223 L4 (A2): a workspace change's RED before GREEN recorded in a
// member's entry (repos.<name>, `jhon executions run c --repo lib`) counts
// as the primary's does: status reports tests.red_before_green and
// `jhon archive` takes the change; a member's GREEN alone does not.
func TestArchiveCountsAMembersRedBeforeGreen(t *testing.T) {
	t.Parallel()
	redGreen := func(t *testing.T, f lddtest.WsFixture, runs ...bool) {
		t.Helper()
		for _, red := range runs {
			code, src := 0, "package a // good\n"
			if red {
				code, src = 1, "package a // bad\n"
			}
			support.Write(t, f.Lib, map[string]string{"a/a.go": src})
			lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", "lib").Code, code, "the member's run")
		}
	}
	tests := func(t *testing.T, f lddtest.WsFixture) any {
		t.Helper()
		s := lddtest.Object(t, f.Run(t, f.App, "status", "c", "--json").Stdout)
		tk, _ := s["tests"].(map[string]any)
		if tk == nil {
			return nil
		}
		return tk["red_before_green"]
	}

	f := lddtest.WorkspaceFixture(t)
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 1, "no run on record", r.Out())
	lddtest.Equal(t, r.Stderr, lddtest.Refusal("c", "ldd"))
	redGreen(t, f, true, false)
	lddtest.Equal(t, tests(t, f), true, "status reports the member's RED before GREEN")
	r = f.Run(t, f.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 0, "the member's RED before GREEN", r.Out())
	lddtest.Equal(t, lddtest.Exists(filepath.Join(f.App, "ldd/changes/archive/2026-11-18-c/tasks.md")), true, "archived")

	// A member's GREEN alone is no RED before GREEN.
	g := lddtest.WorkspaceFixture(t)
	redGreen(t, g, false)
	lddtest.Equal(t, tests(t, g) == true, false, "status with a member's GREEN alone")
	r = g.Run(t, g.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 1, "a member's GREEN alone", r.Out())
	lddtest.Equal(t, r.Stderr, lddtest.Refusal("c", "ldd"))
}
