package status

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T80b (L1074), T347: after `jhon archive`, once the archive is on the
// default branch, `jhon status` names the change's linked worktree and
// branch, whether all of it is there, and the commands that remove them;
// once both are gone it names nothing, and it never removes them itself.
// An archive on the change's branch alone names nothing (K1).
func TestStatusNamesTheArchivedChangesCleanup(t *testing.T) {
	t.Parallel()
	dir := lddtest.Temp(t)
	root, wt := filepath.Join(dir, "repo"), filepath.Join(dir, "repo-worktrees", "shipping-cost")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	support.GitRepo(t, root)
	support.Write(t, root, map[string]string{"openspec/config.yaml": "delivery: change\n"})
	lddtest.Commit(t, root, "base")
	support.Git(t, root, "worktree", "add", "-q", "-b", "feat/shipping-cost", wt)
	support.Write(t, wt, map[string]string{
		"openspec/changes/shipping-cost/tasks.md": "## Slice 1: a\n- [x] 1.1 a\n",
		"src/shipping.py":                         "COST = 1\n",
	})
	lddtest.RecordRedGreen(t, filepath.Join(wt, "openspec/changes/shipping-cost"), true)
	lddtest.Commit(t, wt, "shipping cost")
	a := lddtest.JhonGit(t, wt, "archive", "shipping-cost", "2026-11-16")
	lddtest.Equal(t, a.Code, 0, a.Out())
	lddtest.Commit(t, wt, "archive shipping-cost")

	statusNotes := func(dir string) (text string, s map[string]any) {
		t.Helper()
		h := lddtest.JhonGit(t, dir, "status")
		j := lddtest.JhonGit(t, dir, "status", "--json")
		lddtest.Equal(t, j.Code, 0, j.Stderr)
		return h.Stdout, lddtest.Object(t, j.Stdout)
	}

	// Archived on its branch, not on main yet (seen from the worktree,
	// where the archive is): nothing is named (K1).
	text, s := statusNotes(wt)
	lddtest.NoMatch(t, text, "archived change")
	_, present := s["cleanup"]
	lddtest.Equal(t, present, false, s)

	// Delivered: on main by a rebase merge, pushed to origin; both commands.
	support.Write(t, root, map[string]string{"src/other.py": "OTHER = 1\n"})
	lddtest.Commit(t, root, "other change")
	support.Git(t, root, "cherry-pick", "main..feat/shipping-cost")
	origin := filepath.Join(dir, "origin.git")
	if err := os.Mkdir(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	support.Git(t, origin, "init", "-q", "--bare")
	support.Git(t, root, "remote", "add", "origin", origin)
	support.Git(t, root, "push", "-q", "-u", "origin", "main")
	support.Git(t, root, "remote", "set-head", "origin", "main")
	merged := "archived change shipping-cost still has its worktree " + wt + " and its branch feat/shipping-cost, all of it on origin/main: the next session start removes them, or now `git worktree remove " + wt + "` and `git branch -D feat/shipping-cost`"
	text, s = statusNotes(root)
	lddtest.Match(t, text, `(?m)^  - `+regexp.QuoteMeta(merged)+`$`)
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^"+regexp.QuoteMeta(merged)+"$"), true, s["notes"])
	lddtest.Equal(t, s["cleanup"], []any{map[string]any{
		"change": "shipping-cost", "worktree": wt, "branch": "feat/shipping-cost", "merged": true, "left": []any{},
		"commands": []any{"git worktree remove " + wt, "git branch -D feat/shipping-cost"},
	}})
	// Status removed nothing.
	lddtest.Equal(t, lddtest.Exists(wt), true, "the worktree is still there")
	support.Git(t, root, "rev-parse", "--verify", "--quiet", "refs/heads/feat/shipping-cost")

	// Both gone: nothing named.
	support.Git(t, root, "worktree", "remove", wt)
	support.Git(t, root, "branch", "-D", "feat/shipping-cost")
	text, s = statusNotes(root)
	lddtest.NoMatch(t, text, "archived change")
	_, present = s["cleanup"]
	lddtest.Equal(t, present, false, s)
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^archived change"), false, s["notes"])
}

// ownersCase is the owner's state (L393, L394): an origin whose main got
// change c's two commits by a rebase merge after another change, then the
// archive's commit (`jhon archive`) by another rebase merge after one more,
// the remote branches deleted after; the clone repo on main at origin's
// tip; c's worktree on feat/c, the change still active there and its
// execution record modified, uncommitted; a detached worktree beside it
// (repo-worktrees/c-worktrees/c-<sha>); the archive's worktree
// repo-worktrees/archive-c on docs/archive-c.
func ownersCase(t *testing.T) (root, wt, nested, archive string) {
	t.Helper()
	dir := lddtest.Temp(t)
	origin := filepath.Join(dir, "origin.git")
	root, wt, archive = filepath.Join(dir, "repo"), filepath.Join(dir, "repo-worktrees", "c"), filepath.Join(dir, "repo-worktrees", "archive-c")
	for _, d := range []string{origin, root} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	support.Git(t, origin, "init", "-q", "--bare")
	support.GitRepo(t, root)
	support.Write(t, root, map[string]string{"openspec/config.yaml": "delivery: change\n", "src/app.py": "APP = 1\n"})
	lddtest.Commit(t, root, "base")
	support.Git(t, root, "remote", "add", "origin", origin)
	support.Git(t, root, "push", "-q", "-u", "origin", "main")
	support.Git(t, root, "remote", "set-head", "origin", "main")
	support.Git(t, root, "worktree", "add", "-q", "-b", "feat/c", wt)
	support.Write(t, wt, map[string]string{"openspec/changes/c/tasks.md": "## Slice 1: a\n- [x] 1.1 a\n## Slice 2: b\n- [x] 2.1 b\n", "src/c.py": "C = 1\n"})
	lddtest.RecordRedGreen(t, filepath.Join(wt, "openspec/changes/c"), true)
	lddtest.Commit(t, wt, "c: slice 1")
	support.Write(t, wt, map[string]string{"src/c2.py": "C2 = 1\n"})
	lddtest.Commit(t, wt, "c: slice 2")
	support.Git(t, wt, "push", "-q", "-u", "origin", "feat/c")
	support.Write(t, root, map[string]string{"src/other.py": "OTHER = 1\n"})
	lddtest.Commit(t, root, "other change")
	support.Git(t, root, "cherry-pick", "feat/c~2..feat/c")
	support.Git(t, root, "worktree", "add", "-q", "-b", "docs/archive-c", archive, "main")
	a := lddtest.JhonGit(t, archive, "archive", "c", "2026-12-05")
	lddtest.Equal(t, a.Code, 0, a.Out())
	lddtest.Commit(t, archive, "archive c")
	support.Git(t, archive, "push", "-q", "-u", "origin", "docs/archive-c")
	support.Write(t, root, map[string]string{"src/more.py": "MORE = 1\n"})
	lddtest.Commit(t, root, "another change")
	support.Git(t, root, "cherry-pick", "docs/archive-c")
	support.Git(t, root, "push", "-q", "origin", "main")
	support.Git(t, root, "push", "-q", "origin", "--delete", "feat/c", "docs/archive-c")
	support.Git(t, root, "fetch", "-q", "--prune", "origin")
	nested = filepath.Join(dir, "repo-worktrees", "c-worktrees", "c-"+strings.TrimSpace(support.Git(t, wt, "rev-parse", "--short=7", "HEAD")))
	support.Git(t, wt, "worktree", "add", "-q", "--detach", nested, "HEAD")
	support.Write(t, wt, map[string]string{"openspec/changes/c/execution-record.json": strings.Replace(lddtest.RedGreenRecord(true), "10:01", "10:02", 1)})
	return root, wt, nested, archive
}

// sessionStart is pi's main session's start in dir (the shell runs it at
// an interactive startup): its lines.
func sessionStart(t *testing.T, dir string) []any {
	t.Helper()
	r := support.Hook(t, support.Env("JHON_PI_CHILD=", "JHON_IN_SANDBOX="), "archived-cleanup", map[string]any{"cwd": dir})
	lddtest.Equal(t, r.Code, 0, r.Out())
	lines, _ := lddtest.Object(t, r.Stdout)["lines"].([]any)
	return lines
}

// T347: the owner's case, end to end: the main session's start removes the
// three worktrees and the two branches, five lines say so, `jhon status`
// is clean, and a second start does nothing.
func TestTheOwnersArchivedChangeIsCleanedAtTheMainSessionsStart(t *testing.T) {
	t.Parallel()
	root, wt, nested, archive := ownersCase(t)
	// Inside the change's worktree: archived on the default branch (K6).
	s := lddtest.Object(t, lddtest.JhonGit(t, wt, "status", "--json").Stdout)
	lddtest.Equal(t, s["change"], "c")
	lddtest.Equal(t, s["archived"], "origin/main")
	lddtest.Match(t, lddtest.JhonGit(t, wt, "status").Stdout, `change c is archived on the default branch \(origin/main\): this checkout still has it active, but nothing of it is open`)

	of := " of archived change c: all of it is on origin/main"
	lddtest.Equal(t, sessionStart(t, root), []any{
		"Jhon removed the worktree " + nested + of,
		"Jhon removed the worktree " + archive + of,
		"Jhon deleted the branch docs/archive-c" + of,
		"Jhon removed the worktree " + wt + of,
		"Jhon deleted the branch feat/c" + of,
	})
	for _, d := range []string{nested, archive, wt} {
		lddtest.Equal(t, lddtest.Exists(d), false, d)
	}
	lddtest.Equal(t, strings.TrimSpace(support.Git(t, root, "branch", "--list")), "* main")
	lddtest.Equal(t, strings.Count(support.Git(t, root, "worktree", "list", "--porcelain"), "worktree "), 1)
	text := lddtest.JhonGit(t, root, "status").Stdout
	lddtest.NoMatch(t, text, "archived change")
	_, present := lddtest.Object(t, lddtest.JhonGit(t, root, "status", "--json").Stdout)["cleanup"]
	lddtest.Equal(t, present, false)
	lddtest.Equal(t, len(sessionStart(t, root)), 0)
}

// Its twin: one untracked source file in the change's worktree leaves that
// worktree and its branch, named; the others go.
func TestTheOwnersArchivedChangeWithUntrackedWorkKeepsThatWorktree(t *testing.T) {
	t.Parallel()
	root, wt, nested, archive := ownersCase(t)
	support.Write(t, wt, map[string]string{"src/extra.py": "EXTRA = 1\n"})
	of := " of archived change c"
	lddtest.Equal(t, sessionStart(t, root), []any{
		"Jhon removed the worktree " + nested + of + ": all of it is on origin/main",
		"Jhon removed the worktree " + archive + of + ": all of it is on origin/main",
		"Jhon deleted the branch docs/archive-c" + of + ": all of it is on origin/main",
		"Jhon left the worktree " + wt + of + ": 1 untracked file outside the change (src/extra.py); `git worktree remove --force " + wt + "` would remove it and lose that",
		"Jhon left the branch feat/c" + of + ": its worktree stays",
	})
	lddtest.Equal(t, support.Read(t, filepath.Join(wt, "src/extra.py")), "EXTRA = 1\n")
	support.Git(t, root, "rev-parse", "--verify", "--quiet", "refs/heads/feat/c")
	note := "archived change c still has its worktree " + wt + " and its branch feat/c, left: 1 untracked file outside the change (src/extra.py); `git worktree remove --force " + wt + "` and `git branch -D feat/c` would remove them and lose that"
	lddtest.Match(t, lddtest.JhonGit(t, root, "status").Stdout, `(?m)^  - `+regexp.QuoteMeta(note)+`$`)
}

// T347: with ldd.clean_archived false the main session's start removes
// nothing and says nothing; `jhon status` still says the change is
// archived and names its leftovers with the commands that remove them.
func TestTheArchivedCleanupOffRemovesAndSaysNothing(t *testing.T) {
	t.Parallel()
	root, wt, nested, archive := ownersCase(t)
	file := filepath.Join(lddtest.Temp(t), "settings.toml")
	if err := os.WriteFile(file, []byte("schema = 1\n\n[ldd]\nclean_archived = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := support.Env("JHON_SETTINGS="+file, "JHON_PI_CHILD=", "JHON_IN_SANDBOX=")
	r := support.Hook(t, env, "archived-cleanup", map[string]any{"cwd": root})
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, strings.TrimSpace(r.Stdout), `{"lines":[]}`)
	for _, d := range []string{nested, archive, wt} {
		lddtest.Equal(t, lddtest.Exists(d), true, d)
	}
	for _, b := range []string{"feat/c", "docs/archive-c"} {
		support.Git(t, root, "rev-parse", "--verify", "--quiet", "refs/heads/"+b)
	}
	note := "archived change c still has its worktree " + wt + " and its branch feat/c, all of it on origin/main: ldd.clean_archived is off, so no session start removes them; remove them with `git worktree remove --force " + wt + "` (--force drops its uncommitted edits to the change's own record) and `git branch -D feat/c`"
	lddtest.Match(t, support.Jhon(t, root, env, "status").Stdout, `(?m)^  - `+regexp.QuoteMeta(note)+`$`)
	s := lddtest.Object(t, support.Jhon(t, wt, env, "status", "--json").Stdout)
	lddtest.Equal(t, s["archived"], "origin/main")
}
