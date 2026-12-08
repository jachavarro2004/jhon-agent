package status

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// A small change has no folder (T31, L254): the branch names it, a slash
// naming a dash as in BranchChange, and its record is its RED and GREEN
// runs in `jhon executions`, kept under the git common dir so they never
// dirty the tree (L315).

func TestFolderlessChangeIsTheBranchs(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	for _, args := range [][]string{{"status", "--json"}, {"status", lddtest.SmallChange, "--json"}} {
		r := lddtest.JhonGit(t, root, args...)
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		s := lddtest.Object(t, r.Stdout)
		lddtest.Equal(t, s["ok"], true, args)
		lddtest.Equal(t, s["change"], lddtest.SmallChange, args)
		lddtest.Equal(t, s["directory"], nil, args)
		lddtest.Equal(t, s["folder"], false, args)
		lddtest.Equal(t, lddtest.AnyMatch(s["notes"], `^feat-small-fix has no folder: branch feat/small-fix names it`), true, s["notes"])
		k := lddtest.Keys(t, []byte(r.Stdout))
		lddtest.Equal(t, k[len(k)-2:], []string{"needs", "folder"}, args)
	}
	human := lddtest.JhonGit(t, root, "status").Stdout
	lddtest.Match(t, human, `(?m)^change      feat-small-fix  \(no folder: branch feat/small-fix names it\)$`)
}

// smallRepoBeside is lddtest.SmallRepo with the active folder changes named
// committed on main before the branch leaves it: changes the branch does
// not name and its own commits never touch.
func smallRepoBeside(t *testing.T, changes ...string) string {
	t.Helper()
	root := support.GitRepo(t, lddtest.Temp(t))
	files := map[string]string{
		"a/go.mod": "module example.com/a\n",
		"a/a.go":   "package a\n",
		"openspec/config.yaml": "test_command_override:\n  a: \"test ! -f ../red\"\n" +
			"lint_command_override:\n  a: \"true\"\nformat_command_override:\n  a: \"true\"\n",
	}
	for _, c := range changes {
		files["openspec/changes/"+c+"/tasks.md"] = "## Slice 1: " + c + "\n- [ ] 1.1 " + c + "\n"
	}
	support.Write(t, root, files)
	lddtest.Commit(t, root, "base")
	support.Git(t, root, "checkout", "-q", "-b", lddtest.SmallBranch)
	support.Write(t, root, map[string]string{"a/b.go": "package a\n\nvar B = 1\n", "a/b_test.go": "package a\n"})
	return root
}

// selected is the change bare `jhon status --json` selects in root, nil for none.
func selected(t *testing.T, root string) any {
	t.Helper()
	r := lddtest.JhonGit(t, root, "status", "--json")
	return lddtest.Object(t, r.Stdout)["change"]
}

// T288 (S4): with other folder changes active that the branch neither
// names, edits nor commits to, bare status selects the branch's own small
// change, as `jhon status <change>` does, rather than asking for a name.
func TestFolderlessBesideSeveralActiveChanges(t *testing.T) {
	t.Parallel()
	root := smallRepoBeside(t, "alpha", "beta")
	r := lddtest.JhonGit(t, root, "status", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	s := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, s["ok"], true, s)
	lddtest.Equal(t, s["change"], lddtest.SmallChange, s)
	lddtest.Equal(t, s["folder"], false, s)
	_, ranked := s["rankedChanges"]
	lddtest.Equal(t, ranked, false, "a selected change lists no candidates")
	named := lddtest.Object(t, lddtest.JhonGit(t, root, "status", lddtest.SmallChange, "--json").Stdout)
	lddtest.Equal(t, named["change"], lddtest.SmallChange, "the name selects the same change")
	// The human answer and an agent's unnamed run read the same selection.
	human := lddtest.JhonGit(t, root, "status")
	lddtest.Equal(t, human.Code, 0, human.Out())
	lddtest.Match(t, human.Stdout, `(?m)^change      feat-small-fix  \(no folder: branch feat/small-fix names it\)$`)
	run := lddtest.JhonGit(t, root, "executions", "run", "--json")
	lddtest.Equal(t, run.Code, 0, run.Out())
	lddtest.Equal(t, lddtest.Object(t, run.Stdout)["record"], lddtest.SmallRecord, run.Stdout)
	// The branch without code changes is no small change: the choice stays the caller's.
	os.Remove(filepath.Join(root, "a/b.go"))
	os.Remove(filepath.Join(root, "a/b_test.go"))
	idle := lddtest.JhonGit(t, root, "status", "--json")
	lddtest.Equal(t, idle.Code, 1, idle.Stdout)
	lddtest.Equal(t, lddtest.Object(t, idle.Stdout)["change"], nil)
	lddtest.Equal(t, lddtest.Object(t, idle.Stdout)["next"], "select-change")
}

// A change the caller names still wins over the branch's small one.
func TestFolderlessBesideANamedChange(t *testing.T) {
	t.Parallel()
	root := smallRepoBeside(t, "alpha", "beta")
	r := lddtest.JhonGit(t, root, "status", "beta", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	s := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, s["change"], "beta", s)
	lddtest.Equal(t, s["folder"], true, s)
}

// A folder change on its own branch is still the branch's, beside others
// and with code changes (feat/small-fix names small-fix).
func TestFolderlessBesideTheBranchsFolderChange(t *testing.T) {
	t.Parallel()
	root := smallRepoBeside(t, "alpha", "small-fix")
	r := lddtest.JhonGit(t, root, "status", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	s := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, s["change"], "small-fix", s)
	lddtest.Equal(t, s["folder"], true, s)
}

// Several active changes on the default branch, which names none and
// carries no small change: the choice stays the caller's.
func TestFolderlessSeveralActiveOnTheDefaultBranch(t *testing.T) {
	t.Parallel()
	root := smallRepoBeside(t, "alpha", "beta")
	support.Git(t, root, "checkout", "-q", "main")
	r := lddtest.JhonGit(t, root, "status", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	s := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, s["change"], nil, s)
	lddtest.Equal(t, s["next"], "select-change", s)
	lddtest.Match(t, lddtest.JhonGit(t, root, "status").Stdout, `2 active changes; name one: `)
}

// S4 in full (T288): a lone active folder change the branch neither names,
// edits nor commits to gives way to the branch's own small change; named, it
// is still selected.
func TestFolderlessBesideTheOnlyActiveChange(t *testing.T) {
	t.Parallel()
	root := smallRepoBeside(t, "alpha")
	r := lddtest.JhonGit(t, root, "status", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	s := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, s["change"], lddtest.SmallChange, s)
	lddtest.Equal(t, s["folder"], false, s)
	lddtest.Match(t, lddtest.JhonGit(t, root, "status").Stdout, `(?m)^change      feat-small-fix  \(no folder: branch feat/small-fix names it\)$`)
	lddtest.Equal(t, lddtest.Object(t, lddtest.JhonGit(t, root, "status", "alpha", "--json").Stdout)["change"], "alpha", "named, it wins")
	// The branch without code changes carries no small change: the lone change is the session's.
	os.Remove(filepath.Join(root, "a/b.go"))
	os.Remove(filepath.Join(root, "a/b_test.go"))
	lddtest.Equal(t, selected(t, root), "alpha")
}

// The lone change with uncommitted files, or the one the branch's commits
// touched, is still the session's over the branch's small change.
func TestFolderlessBesideTheOnlyActiveChangeEditedOrLane(t *testing.T) {
	t.Parallel()
	edited := smallRepoBeside(t, "alpha")
	support.Write(t, edited, map[string]string{"openspec/changes/alpha/tasks.md": "## Slice 1: alpha\n- [x] 1.1 alpha\n"})
	lddtest.Equal(t, selected(t, edited), "alpha", "edited")
	lane := smallRepoBeside(t, "alpha")
	support.Write(t, lane, map[string]string{"openspec/changes/alpha/tasks.md": "## Slice 1: alpha\n- [x] 1.1 alpha\n"})
	lddtest.Commit(t, lane, "alpha 1.1")
	lddtest.Equal(t, selected(t, lane), "alpha", "the lane's")
}

// A lone folder change on its own branch is the branch's (feat/small-fix names small-fix).
func TestFolderlessTheOnlyActiveChangeOnItsBranch(t *testing.T) {
	t.Parallel()
	lddtest.Equal(t, selected(t, smallRepoBeside(t, "small-fix")), "small-fix")
}

// The one change with uncommitted files still wins over the branch's small one.
func TestFolderlessBesideAnEditedChange(t *testing.T) {
	t.Parallel()
	root := smallRepoBeside(t, "alpha", "beta")
	support.Write(t, root, map[string]string{"openspec/changes/beta/tasks.md": "## Slice 1: beta\n- [x] 1.1 beta\n"})
	lddtest.Equal(t, selected(t, root), "beta")
}

// A lane branch keeps the change its own commits touched, its code changes
// notwithstanding.
func TestFolderlessBesideALaneChange(t *testing.T) {
	t.Parallel()
	root := smallRepoBeside(t, "alpha", "beta")
	support.Write(t, root, map[string]string{"openspec/changes/alpha/tasks.md": "## Slice 1: alpha\n- [x] 1.1 alpha\n"})
	lddtest.Commit(t, root, "alpha 1.1")
	lddtest.Equal(t, selected(t, root), "alpha")
}

// The idle case stays: the default branch, or a branch that changes no
// file outside openspec/.
func TestFolderlessIdle(t *testing.T) {
	t.Parallel()
	onMain := lddtest.SmallRepo(t)
	support.Git(t, onMain, "checkout", "-q", "main")
	empty := lddtest.SmallRepo(t)
	os.Remove(filepath.Join(empty, "a/b.go"))
	os.Remove(filepath.Join(empty, "a/b_test.go"))
	for _, root := range []string{onMain, empty} {
		r := lddtest.JhonGit(t, root, "status", "--json")
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		s := lddtest.Object(t, r.Stdout)
		lddtest.Equal(t, s["change"], nil)
		lddtest.Equal(t, s["next"], "start-change")
		_, has := s["folder"]
		lddtest.Equal(t, has, false, "an idle status has no folder")
	}
}

// A change with a folder says so, its record where it always was.
func TestFolderChangeSaysFolder(t *testing.T) {
	t.Parallel()
	s := lddtest.StatusJSON(t, cycle, "tasks-partial")
	lddtest.Equal(t, s["folder"], true)
}

// `jhon executions run` takes the branch's folderless change and keeps its
// record under the git common dir: the tree is never dirtied, and status
// and delivery read it there.
func TestFolderlessRecordUnderGitDir(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	before := support.Git(t, root, "status", "--porcelain")
	support.Write(t, root, map[string]string{"red": ""})
	r := lddtest.JhonGit(t, root, "executions", "run", lddtest.SmallChange, "--json")
	lddtest.Equal(t, r.Code, 1, r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["record"], lddtest.SmallRecord)
	os.Remove(filepath.Join(root, "red"))
	r = lddtest.JhonGit(t, root, "executions", "run", lddtest.SmallChange, "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, lddtest.SmallRecord)), true)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, "openspec/changes", lddtest.SmallChange)), false, "no folder is made")
	lddtest.Equal(t, support.Git(t, root, "status", "--porcelain"), before, "the tree is not dirtied")
	tests := lddtest.Object(t, string(lddtest.Field(t, []byte(lddtest.JhonGit(t, root, "status", "--json").Stdout), "tests")))
	lddtest.Equal(t, tests["red_before_green"], true, "status reads the record")

	// Delivery reads and writes beside it.
	lddtest.Commit(t, root, "small fix")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", lddtest.SmallChange, "--json").Code, 0)
	d := lddtest.JhonGit(t, root, "deliver", "check", lddtest.SmallChange, "--json")
	lddtest.Equal(t, d.Code, 0, d.Out())
	lddtest.Equal(t, lddtest.Object(t, d.Stdout)["ready"], true, d.Stdout)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, ".git/jhon/changes", lddtest.SmallChange, "delivery.json")), true)
	lddtest.Equal(t, strings.TrimSpace(support.Git(t, root, "status", "--porcelain")), "", "delivery leaves the tree clean")
}

// Any other name without a folder is refused as before.
func TestFolderlessOtherNameRefused(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	r := lddtest.JhonGit(t, root, "executions", "run", "feat-other")
	lddtest.Equal(t, r.Code, 2)
	lddtest.Equal(t, r.Stderr, "jhon executions: openspec/changes/feat-other/ does not exist or is not an active change under "+root+"\n")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, ".git/jhon")), false)
}

// A high-risk change needs tasks.md, so a folder: delivery says where its
// independent verification goes instead of naming a folder that is not there.
func TestFolderlessHighRiskDeliverNamesTheFolder(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	os.Remove(filepath.Join(root, "a/b_test.go"))
	lddtest.Commit(t, root, "untested code")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", lddtest.SmallChange, "--json").Code, 0)
	d := lddtest.JhonGit(t, root, "deliver", "check", lddtest.SmallChange, "--json")
	lddtest.Equal(t, d.Code, 1, d.Out())
	lddtest.Equal(t, lddtest.AnyMatch(lddtest.Object(t, d.Stdout)["reasons"], `^the change is high risk \(a/b\.go: .*\) and has no folder: risk high needs its tasks\.md, so write it under openspec/changes/feat-small-fix/ and record there a verify-report\.md stating verdict: pass \(the jhon-checker agent\)$`), true, d.Stdout)
}

// T68 (L550): the folderless change's branch name is taken as its name, so
// `executions run feat/small-fix` is `executions run feat-small-fix`.
func TestFolderlessBranchNameRunsTheChange(t *testing.T) {
	t.Parallel()
	byBranch, byName := lddtest.SmallRepo(t), lddtest.SmallRepo(t)
	b := lddtest.JhonGit(t, byBranch, "executions", "run", lddtest.SmallBranch, "--json")
	n := lddtest.JhonGit(t, byName, "executions", "run", lddtest.SmallChange, "--json")
	lddtest.Equal(t, b.Code, 0, b.Stderr)
	lddtest.Equal(t, b.Code, n.Code)
	lddtest.Equal(t, b.Stderr, n.Stderr)
	lddtest.Equal(t, lddtest.Object(t, b.Stdout)["record"], lddtest.SmallRecord)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(byBranch, lddtest.SmallRecord)), true)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(byBranch, ".git/jhon/changes/feat")), false, "no record under the slash")
	bh := lddtest.JhonGit(t, byBranch, "executions", "run", lddtest.SmallBranch, "--dry-run")
	nh := lddtest.JhonGit(t, byName, "executions", "run", lddtest.SmallChange, "--dry-run")
	lddtest.Equal(t, bh.Code, nh.Code)
	lddtest.Equal(t, strings.ReplaceAll(bh.Stdout, byBranch, "R"), strings.ReplaceAll(nh.Stdout, byName, "R"))
}

// The branch name without its prefix is not taken, but the error names the
// change to use.
func TestFolderlessBareNameNamesTheChange(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	r := lddtest.JhonGit(t, root, "executions", "run", "small-fix")
	lddtest.Equal(t, r.Code, 2)
	lddtest.Equal(t, r.Stderr, "jhon executions: openspec/changes/small-fix/ does not exist or is not an active change under "+root+"\n"+
		"jhon executions: branch feat/small-fix names change feat-small-fix: run `jhon executions run feat-small-fix`\n")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, ".git/jhon")), false)
}

// Another branch's name is refused as before; a folder change's layout is
// unchanged: its name runs, a slashed name is refused as before.
func TestFolderlessOtherBranchRefused(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	r := lddtest.JhonGit(t, root, "executions", "run", "feat/other")
	lddtest.Equal(t, r.Code, 2)
	lddtest.Equal(t, r.Stderr, "jhon executions: openspec/changes/feat/other/ does not exist or is not an active change under "+root+"\n")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, ".git/jhon")), false)

	folder := lddtest.SmallRepo(t)
	support.Write(t, folder, map[string]string{"openspec/changes/feat-small-fix/tasks.md": "- [ ] 1.1 x\n"})
	r = lddtest.JhonGit(t, folder, "executions", "run", lddtest.SmallBranch)
	lddtest.Equal(t, r.Code, 2)
	lddtest.Equal(t, r.Stderr, "jhon executions: openspec/changes/feat/small-fix/ does not exist or is not an active change under "+folder+"\n")
	lddtest.Equal(t, lddtest.JhonGit(t, folder, "executions", "run", lddtest.SmallChange, "--json").Code, 0)
}

// T84 (L606, L607): a change starts with its RED run, so on a fresh branch
// in a worktree, the layout set up in ldd/ untracked, a new untracked test
// is the change: status selects it and `executions run` records the RED run.
func TestFolderlessUntrackedTestInWorktree(t *testing.T) {
	t.Parallel()
	root, wt := shippingWorktree(t)
	support.Write(t, wt, map[string]string{"a/c_test.go": "package a\n", "red": ""})
	s := lddtest.Object(t, lddtest.JhonGit(t, wt, "status", "--json").Stdout)
	lddtest.Equal(t, s["change"], "feat-shipping-cost", s)
	r := lddtest.JhonGit(t, wt, "executions", "run", "feat-shipping-cost", "--json")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, ".git/jhon/changes/feat-shipping-cost/execution-record.json")), true, "the RED run is recorded")
}

// A fresh branch whose only untracked files are the layout's is no change,
// and `executions run` with the branch's change says why and what to do.
func TestFolderlessLayoutOnlyBranchSaysWhy(t *testing.T) {
	t.Parallel()
	_, wt := shippingWorktree(t)
	s := lddtest.Object(t, lddtest.JhonGit(t, wt, "status", "--json").Stdout)
	lddtest.Equal(t, s["change"], nil, s)
	for _, name := range []string{"feat-shipping-cost", "feat/shipping-cost"} {
		r := lddtest.JhonGit(t, wt, "executions", "run", name)
		lddtest.Equal(t, r.Code, 2)
		lddtest.Equal(t, r.Stderr, "jhon executions: ldd/changes/"+name+"/ does not exist or is not an active change under "+wt+"\n"+
			"jhon executions: branch feat/shipping-cost names change feat-shipping-cost, which has no changes yet: no file outside ldd/ differs from the base or is new; write the failing test first (a new untracked file counts), then run `jhon executions run`\n") // T146h L4: the bare run
	}
}

// The default branch with untracked files is no change, as before.
func TestFolderlessDefaultBranchUntrackedIdle(t *testing.T) {
	t.Parallel()
	root, _ := shippingWorktree(t)
	support.Write(t, root, map[string]string{"ldd/config.yaml": "test_command_override:\n  a: \"true\"\n", "a/c_test.go": "package a\n"})
	s := lddtest.Object(t, lddtest.JhonGit(t, root, "status", "--json").Stdout)
	lddtest.Equal(t, s["change"], nil, s)
	r := lddtest.JhonGit(t, root, "executions", "run", "main")
	lddtest.Equal(t, r.Code, 2)
	lddtest.Equal(t, r.Stderr, "jhon executions: ldd/changes/main/ does not exist or is not an active change under "+root+"\n")
}

// shippingWorktree is a committed repository with project `a` and no
// layout, and a worktree of it on a fresh branch feat/shipping-cost whose
// ldd/ is set up but untracked; its tests fail while `red` is there.
func shippingWorktree(t *testing.T) (root, wt string) {
	t.Helper()
	dir := lddtest.Temp(t)
	if err := os.Mkdir(filepath.Join(dir, "repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	root = support.GitRepo(t, filepath.Join(dir, "repo"))
	support.Write(t, root, map[string]string{"a/go.mod": "module example.com/a\n", "a/a.go": "package a\n"})
	lddtest.Commit(t, root, "base")
	wt = filepath.Join(dir, "shipping-cost")
	support.Git(t, root, "worktree", "add", "-q", "-b", "feat/shipping-cost", wt)
	support.Write(t, wt, map[string]string{
		"ldd/config.yaml": "test_command_override:\n  a: \"test ! -f ../red\"\n" +
			"lint_command_override:\n  a: \"true\"\nformat_command_override:\n  a: \"true\"\n",
		"ldd/specs/.keep": "", "ldd/changes/archive/.keep": "",
	})
	return root, wt
}
