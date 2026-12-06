package ldd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// T347 (L393-L397): a main session's start removes what an archived
// change left behind when all of it is on the default branch as fetched,
// and leaves, naming it, anything it cannot prove is there.

// leftoversState is the owner's state (L393, L394) built with real git.
type leftoversState struct{ dir, root, wt, nested, archive string }

// leftoversRepo: an origin whose main got change c's two commits by a rebase
// merge (squash: one squashed commit) after another change, then the
// archive's commit by another rebase merge after one more change, the
// remote branches deleted after; the clone repo on main at origin's tip,
// clean; c's worktree repo-worktrees/c on feat/c, the change still active
// there, its execution record modified and uncommitted; a detached
// worktree repo-worktrees/c-worktrees/c-<sha> at feat/c's tip; and the
// archive's worktree repo-worktrees/archive-c on docs/archive-c.
func leftoversRepo(t *testing.T, squash bool) leftoversState {
	t.Helper()
	jhonRoot(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	s := leftoversState{dir: dir, root: filepath.Join(dir, "repo"), wt: filepath.Join(dir, "repo-worktrees", "c"), archive: filepath.Join(dir, "repo-worktrees", "archive-c")}
	origin := filepath.Join(dir, "origin.git")
	for _, d := range []string{origin, s.root} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitT(t, origin, "init", "-q", "--bare")
	gitT(t, s.root, "init", "-q")
	write(t, filepath.Join(s.root, "openspec/config.yaml"), "delivery: change\n")
	write(t, filepath.Join(s.root, "src/app.py"), "APP = 1\n")
	commitAll(t, s.root, "base")
	gitT(t, s.root, "remote", "add", "origin", origin)
	gitT(t, s.root, "push", "-q", "-u", "origin", "main")
	gitT(t, s.root, "remote", "set-head", "origin", "main")
	gitT(t, s.root, "worktree", "add", "-q", "-b", "feat/c", s.wt)
	write(t, filepath.Join(s.wt, "openspec/changes/c/tasks.md"), "## Slice 1: a\n- [x] 1.1 a\n## Slice 2: b\n- [ ] 2.1 b\n")
	write(t, filepath.Join(s.wt, "openspec/changes/c/execution-record.json"), "{}\n")
	write(t, filepath.Join(s.wt, "src/c.py"), "C = 1\n")
	commitAll(t, s.wt, "c: slice 1")
	write(t, filepath.Join(s.wt, "src/c2.py"), "C2 = 1\n")
	commitAll(t, s.wt, "c: slice 2")
	gitT(t, s.wt, "push", "-q", "-u", "origin", "feat/c")
	write(t, filepath.Join(s.root, "src/other.py"), "OTHER = 1\n")
	commitAll(t, s.root, "other change")
	if squash {
		gitT(t, s.root, "merge", "-q", "--squash", "feat/c")
		gitT(t, s.root, "commit", "-q", "-m", "c (#1)")
	} else {
		gitT(t, s.root, "cherry-pick", "feat/c~2..feat/c")
	}
	gitT(t, s.root, "worktree", "add", "-q", "-b", "docs/archive-c", s.archive, "main")
	if err := os.MkdirAll(filepath.Join(s.archive, "openspec/changes/archive"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, s.archive, "mv", "openspec/changes/c", "openspec/changes/archive/2026-12-05-c")
	commitAll(t, s.archive, "archive c")
	gitT(t, s.archive, "push", "-q", "-u", "origin", "docs/archive-c")
	write(t, filepath.Join(s.root, "src/more.py"), "MORE = 1\n")
	commitAll(t, s.root, "another change")
	gitT(t, s.root, "cherry-pick", "docs/archive-c")
	gitT(t, s.root, "push", "-q", "origin", "main")
	gitT(t, s.root, "push", "-q", "origin", "--delete", "feat/c", "docs/archive-c")
	gitT(t, s.root, "fetch", "-q", "--prune", "origin")
	sha := gitOutput(t, s.wt, "rev-parse", "--short=7", "HEAD")
	s.nested = filepath.Join(dir, "repo-worktrees", "c-worktrees", "c-"+sha)
	gitT(t, s.wt, "worktree", "add", "-q", "--detach", s.nested, "HEAD")
	write(t, filepath.Join(s.wt, "openspec/changes/c/execution-record.json"), "{\"runs\": 2}\n")
	return s
}

func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "--allow-empty", "-m", msg)
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// cleanupItem is ArchivedCleanup's item for worktree w, or for branch b alone.
func cleanupItem(t *testing.T, root, w, b string) Cleanup {
	t.Helper()
	for _, c := range ArchivedCleanup(root) {
		if w != "" && c.Worktree != nil && *c.Worktree == w || w == "" && c.Worktree == nil && c.Branch != nil && *c.Branch == b {
			return c
		}
	}
	t.Fatalf("no cleanup item for %q %q in %+v", w, b, ArchivedCleanup(root))
	return Cleanup{}
}

func TestOwnersCaseIsRemovedOnceAtTheStart(t *testing.T) {
	s := leftoversRepo(t, false)
	of := " of archived change c: all of it is on origin/main"
	want := []string{
		"Jhon removed the worktree " + s.nested + of,
		"Jhon removed the worktree " + s.archive + of,
		"Jhon deleted the branch docs/archive-c" + of,
		"Jhon removed the worktree " + s.wt + of,
		"Jhon deleted the branch feat/c" + of,
	}
	if got := CleanArchived(s.root, nil); !slices.Equal(got, want) {
		t.Fatalf("lines:\n got %q\nwant %q", got, want)
	}
	for _, d := range []string{s.nested, s.archive, s.wt} {
		if _, err := os.Stat(d); err == nil {
			t.Errorf("%s is still there", d)
		}
	}
	for _, b := range []string{"feat/c", "docs/archive-c"} {
		if branchExists(t, s.root, b) {
			t.Errorf("branch %s is still there", b)
		}
	}
	if list := gitOutput(t, s.root, "worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		t.Errorf("worktrees left:\n%s", list)
	}
	// The remote-tracking refs and the main checkout are untouched.
	gitOutput(t, s.root, "rev-parse", "--verify", "refs/remotes/origin/main")
	if st := gitOutput(t, s.root, "status", "--porcelain"); st != "" {
		t.Errorf("the main checkout changed: %q", st)
	}
	if got := cleanupNotes(statusOf(t, s.root, nil)); len(got) != 0 {
		t.Errorf("status still names: %q", got)
	}
	if got := CleanArchived(s.root, nil); got != nil {
		t.Errorf("a second start: %q", got)
	}
}

func TestOwnersCaseWithAnUntrackedSourceFileLeavesThatWorktree(t *testing.T) {
	s := leftoversRepo(t, false)
	write(t, filepath.Join(s.wt, "src/extra.py"), "EXTRA = 1\n")
	note := "archived change c still has its worktree " + s.wt + " and its branch feat/c, left: 1 untracked file outside the change (src/extra.py); `git worktree remove --force " + s.wt + "` and `git branch -D feat/c` would remove them and lose that"
	if got := cleanupNotes(statusOf(t, s.root, nil)); !slices.Contains(got, note) {
		t.Errorf("notes:\n got %q\nwant one %q", got, note)
	}
	of := " of archived change c"
	want := []string{
		"Jhon removed the worktree " + s.nested + of + ": all of it is on origin/main",
		"Jhon removed the worktree " + s.archive + of + ": all of it is on origin/main",
		"Jhon deleted the branch docs/archive-c" + of + ": all of it is on origin/main",
		"Jhon left the worktree " + s.wt + of + ": 1 untracked file outside the change (src/extra.py); `git worktree remove --force " + s.wt + "` would remove it and lose that",
		"Jhon left the branch feat/c" + of + ": its worktree stays",
	}
	if got := CleanArchived(s.root, nil); !slices.Equal(got, want) {
		t.Fatalf("lines:\n got %q\nwant %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(s.wt, "src/extra.py")); err != nil || !branchExists(t, s.root, "feat/c") {
		t.Errorf("the worktree or its branch went: %v", err)
	}
}

// K1: archived on the default branch as fetched, never on a local branch
// alone; also when the current checkout is behind.
func TestArchivedIsReadFromTheDefaultBranchAsFetched(t *testing.T) {
	s := leftoversRepo(t, false)
	// The main checkout behind: its folder still has c active, origin has it archived.
	gitT(t, s.root, "checkout", "-q", "--detach", "main~3")
	if c := cleanupItem(t, s.root, s.wt, ""); !c.Merged {
		t.Errorf("archived on origin/main, behind here: %+v", c)
	}
	// Archived only on a local branch: no candidate, even from its worktree.
	root, wt := archivedRepo(t)
	gitT(t, root, "checkout", "-q", "--detach", "main~1")
	gitT(t, root, "branch", "-f", "main", "HEAD")
	for _, dir := range []string{root, wt} {
		if got := ArchivedCleanup(dir); len(got) != 0 {
			t.Errorf("archived on feat/shipping-cost alone, from %s: %+v", dir, got)
		}
	}
}

// K2: each condition with its negative twin.
func TestAWorktreeGoesOnlyWhenAllOfItIsOnTheDefaultBranch(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(t *testing.T, s leftoversState)
		why  string // "" for removable
	}{
		{"untracked inside the change's folder", func(t *testing.T, s leftoversState) {
			write(t, filepath.Join(s.wt, "openspec/changes/c/notes.md"), "n\n")
		}, ""},
		{"modified outside", func(t *testing.T, s leftoversState) { write(t, filepath.Join(s.wt, "src/c.py"), "C = 2\n") }, "1 modified file outside the change (src/c.py)"},
		{"staged outside", func(t *testing.T, s leftoversState) {
			write(t, filepath.Join(s.wt, "src/new.py"), "N = 1\n")
			gitT(t, s.wt, "add", "src/new.py")
		}, "1 modified file outside the change (src/new.py)"},
		{"ignored file", func(t *testing.T, s leftoversState) {
			write(t, filepath.Join(s.root, ".git/info/exclude"), "*.log\n")
			write(t, filepath.Join(s.wt, "debug.log"), "x\n")
		}, "1 ignored file git would delete with it (debug.log)"},
		{"a commit never pushed", func(t *testing.T, s leftoversState) {
			write(t, filepath.Join(s.wt, "src/late.py"), "LATE = 1\n")
			commitAll(t, s.wt, "late work")
		}, "1 commit not on origin/main: late work"},
		{"a commit main later got the same way", func(t *testing.T, s leftoversState) {
			write(t, filepath.Join(s.wt, "src/same.py"), "SAME = 1\n")
			commitAll(t, s.wt, "same work")
			write(t, filepath.Join(s.root, "src/same.py"), "SAME = 1\n")
			commitAll(t, s.root, "same work, upstream")
			gitT(t, s.root, "push", "-q", "origin", "main")
		}, ""},
		{"upstream, then reverted on main", func(t *testing.T, s leftoversState) {
			gitT(t, s.root, "rm", "-q", "src/c.py")
			commitAll(t, s.root, "drop c.py")
			gitT(t, s.root, "push", "-q", "origin", "main")
		}, "1 commit not on origin/main: c: slice 1"},
		{"an empty commit", func(t *testing.T, s leftoversState) { commitAll(t, s.wt, "nothing") }, ""},
		{"a merge commit", func(t *testing.T, s leftoversState) {
			gitT(t, s.wt, "merge", "-q", "--no-ff", "-m", "merge other", gitOutput(t, s.root, "rev-parse", "main~4"))
		}, ""},
		{"locked", func(t *testing.T, s leftoversState) { gitT(t, s.root, "worktree", "lock", s.wt) }, "it is locked (`git worktree unlock` it first)"},
		{"a bisect in progress", func(t *testing.T, s leftoversState) { gitT(t, s.wt, "bisect", "start") }, "a bisect is in progress there"},
		{"submodules", func(t *testing.T, s leftoversState) {
			write(t, filepath.Join(s.wt, ".gitmodules"), "")
			gitT(t, s.wt, "add", ".gitmodules")
		}, "it holds submodules, which Jhon does not judge"},
		{"a stash made on its branch", func(t *testing.T, s leftoversState) {
			write(t, filepath.Join(s.wt, "src/c.py"), "C = 3\n")
			gitT(t, s.wt, "stash", "push", "-q", "-m", "keep", "--", "src/c.py")
		}, "1 stash entry made on it (`git stash list`)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := leftoversRepo(t, false)
			tc.edit(t, s)
			c := cleanupItem(t, s.root, s.wt, "")
			if tc.why == "" && (!c.Merged || len(c.Left) != 0) || tc.why != "" && (c.Merged || !slices.Contains(c.Left, tc.why)) {
				t.Errorf("left %q (merged %v), want %q", c.Left, c.Merged, tc.why)
			}
		})
	}
}

// K2 c: a squash of several commits, main moved on in other files since.
func TestASquashMergedBranchIsOnTheDefaultBranch(t *testing.T) {
	s := leftoversRepo(t, true)
	if c := cleanupItem(t, s.root, s.wt, ""); !c.Merged {
		t.Errorf("squashed: %q", c.Left)
	}
}

// K2 d, e: a nested worktree goes first and keeps the one holding it when
// it stays; the session's own worktree stays; a process working in one
// keeps it.
func TestNestedSessionAndBusyWorktreesStay(t *testing.T) {
	s := leftoversRepo(t, false)
	inner := filepath.Join(s.wt, "c-1234567")
	gitT(t, s.wt, "worktree", "add", "-q", "--detach", inner, "HEAD")
	got := CleanArchived(s.root, []string{s.archive})
	if i, j := slices.Index(got, "Jhon removed the worktree "+inner+" of archived change c: all of it is on origin/main"),
		slices.Index(got, "Jhon removed the worktree "+s.wt+" of archived change c: all of it is on origin/main"); i < 0 || j < i {
		t.Errorf("the nested one, then the one holding it: %q", got)
	}
	if !slices.Contains(got, "Jhon left the worktree "+s.archive+" of archived change c: this session works in it; `git worktree remove "+s.archive+"` would remove it and lose that") {
		t.Errorf("the session's worktree: %q", got)
	}

	s = leftoversRepo(t, false)
	inner = filepath.Join(s.wt, "c-1234567")
	gitT(t, s.wt, "worktree", "add", "-q", "--detach", inner, "HEAD")
	write(t, filepath.Join(inner, "src/wip.py"), "W = 1\n")
	if c := cleanupItem(t, s.root, s.wt, ""); !slices.Contains(c.Left, "the worktree "+inner+" inside it stays") {
		t.Errorf("a nested one that stays: %q", c.Left)
	}
	if runtime.GOOS == "linux" {
		p := exec.Command("sleep", "30")
		p.Dir = s.archive
		if err := p.Start(); err != nil {
			t.Fatal(err)
		}
		defer p.Process.Kill()
		if c := cleanupItem(t, s.root, s.archive, ""); !slices.Contains(c.Left, fmt.Sprintf("a process works in it (pid %d)", p.Process.Pid)) {
			t.Errorf("a busy worktree: %q", c.Left)
		}
	}
}

// K3: a branch alone (its worktree gone, its remote branch deleted) is
// deleted, as a pass cut short after a worktree leaves it; one checked out
// in the main worktree stays; the default branch and the remote refs never.
func TestABranchAloneGoesWhenAllOfItIsUpstream(t *testing.T) {
	s := leftoversRepo(t, false)
	gitT(t, s.root, "worktree", "remove", "--force", s.wt)
	gitT(t, s.root, "worktree", "remove", s.archive)
	gitT(t, s.root, "checkout", "-q", "docs/archive-c")
	got := CleanArchived(s.root, nil)
	if !slices.Contains(got, "Jhon deleted the branch feat/c of archived change c: all of it is on origin/main") {
		t.Errorf("the branch alone: %q", got)
	}
	left := "Jhon left the branch docs/archive-c of archived change c: it is checked out in " + s.root + "; `git branch -D docs/archive-c` would remove it and lose that"
	if !slices.Contains(got, left) {
		t.Errorf("checked out in the main worktree:\n got %q\nwant %q", got, left)
	}
	for _, ref := range []string{"refs/heads/main", "refs/remotes/origin/main", "refs/remotes/origin/HEAD"} {
		gitOutput(t, s.root, "rev-parse", "--verify", ref)
	}
}

// K5: at most cleanChanges changes a start; the rest the next one.
func TestAPassIsBoundedAndTheNextStartGoesOn(t *testing.T) {
	jhonRoot(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(dir, "repo")
	os.Mkdir(root, 0o755)
	gitT(t, root, "init", "-q")
	write(t, filepath.Join(root, "openspec/config.yaml"), "delivery: change\n")
	commitAll(t, root, "base")
	for i := range 7 {
		gitT(t, root, "branch", fmt.Sprintf("feat/c%d", i))
		write(t, filepath.Join(root, fmt.Sprintf("openspec/changes/archive/2026-12-01-c%d/tasks.md", i)), "- [x] a\n")
		commitAll(t, root, fmt.Sprint(i))
	}
	withOrigin(t, root)
	first := CleanArchived(root, nil)
	if len(first) != 6 || first[5] != "Jhon left what 2 more archived change(s) left behind for the next session start" {
		t.Errorf("first start: %q", first)
	}
	if second := CleanArchived(root, nil); len(second) != 2 {
		t.Errorf("second start: %q", second)
	}
}

// K6: in a worktree whose branch still has the change active while the
// default branch has it archived, status says so.
func TestStatusSaysTheChangeIsArchivedOnTheDefaultBranch(t *testing.T) {
	s := leftoversRepo(t, false)
	st := statusOf(t, s.wt, nil)
	b, _ := json.Marshal(st)
	if st.Change == nil || *st.Change != "c" || !strings.Contains(string(b), `"folder":true,"archived":"origin/main"`) {
		t.Errorf("JSON: %s", b)
	}
	if !slices.Contains(st.Notes, "change c is archived on the default branch (origin/main): this checkout still has it active, but nothing of it is open") {
		t.Errorf("notes: %q", st.Notes)
	}
	// An active change archived nowhere has no such field.
	root, wt := archivedRepo(t)
	write(t, filepath.Join(wt, "openspec/changes/next/tasks.md"), "## Slice 1: a\n- [ ] 1.1 a\n")
	if b, _ := json.Marshal(statusOf(t, wt, nil)); strings.Contains(string(b), `"archived"`) {
		t.Errorf("not archived: %s", b)
	}
	_ = root
}

// K7: 30 archived changes, 20 worktrees of active ones, no leftover: the
// pass reads, removes nothing, and stays well under a second.
func TestAPassWithNoLeftoverIsCheap(t *testing.T) {
	jhonRoot(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(dir, "repo")
	os.Mkdir(root, 0o755)
	gitT(t, root, "init", "-q")
	write(t, filepath.Join(root, "openspec/config.yaml"), "delivery: change\n")
	for i := range 30 {
		write(t, filepath.Join(root, fmt.Sprintf("openspec/changes/archive/2026-11-%02d-old%d/tasks.md", i%28+1, i)), "- [x] a\n")
	}
	for i := range 20 {
		write(t, filepath.Join(root, fmt.Sprintf("openspec/changes/new%d/tasks.md", i)), "- [ ] a\n")
	}
	commitAll(t, root, "base")
	for i := range 20 {
		gitT(t, root, "worktree", "add", "-q", "-b", fmt.Sprintf("feat/new%d", i), filepath.Join(dir, "repo-worktrees", fmt.Sprintf("new%d", i)))
	}
	start := time.Now()
	got := CleanArchived(root, nil)
	took := time.Since(start)
	t.Logf("the pass took %v", took)
	if got != nil || took > time.Second {
		t.Errorf("%v: %q", took, got)
	}
}

// ── T347 verification (L407): B1-B4, s1-s3 ──────────────────────────────────

// stillThere is that dir is still there and the commit sha still reachable
// from a ref.
func stillThere(t *testing.T, root, dir, sha string) {
	t.Helper()
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("%s went: %v", dir, err)
	}
	if sha != "" && !strings.Contains(gitOutput(t, root, "rev-list", "--all"), sha) {
		t.Errorf("commit %s is no longer reachable", sha)
	}
}

// B1: removal reads only a remote-tracking default ref; with none, nothing
// goes and status does not say a start will remove it.
func TestB1NoRemoteTrackingDefaultRemovesNothing(t *testing.T) {
	jhonRoot(t)
	// d4: no remote at all; the archive on local main.
	root, wt := archivedRepo(t)
	if got := CleanArchived(root, nil); got != nil {
		t.Errorf("no remote: %q", got)
	}
	stillThere(t, root, wt, "")
	if !branchExists(t, root, "feat/shipping-cost") {
		t.Error("no remote: the branch went")
	}
	for _, n := range cleanupNotes(statusOf(t, root, nil)) {
		if strings.Contains(n, "the next session start removes") || !strings.Contains(n, "no remote-tracking default branch") {
			t.Errorf("no remote: status says a start removes it: %q", n)
		}
	}
	// d8c: origin's default is trunk, no origin/HEAD; c squash-merged and
	// archived on local main only, nothing of it pushed.
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	origin, root, wt := filepath.Join(dir, "origin.git"), filepath.Join(dir, "repo"), filepath.Join(dir, "repo-wt", "c")
	os.Mkdir(origin, 0o755)
	os.Mkdir(root, 0o755)
	gitT(t, origin, "init", "-q", "--bare")
	gitT(t, root, "init", "-q")
	write(t, filepath.Join(root, "openspec/config.yaml"), "delivery: change\n")
	commitAll(t, root, "base")
	gitT(t, root, "remote", "add", "origin", origin)
	gitT(t, root, "push", "-q", "origin", "main:trunk")
	gitT(t, origin, "symbolic-ref", "HEAD", "refs/heads/trunk")
	gitT(t, root, "fetch", "-q", "origin")
	gitT(t, root, "worktree", "add", "-q", "-b", "feat/c", wt)
	write(t, filepath.Join(wt, "openspec/changes/c/tasks.md"), "t\n")
	write(t, filepath.Join(wt, "src/c.py"), "C unique, never pushed\n")
	commitAll(t, wt, "c1")
	gitT(t, root, "merge", "-q", "--squash", "feat/c")
	gitT(t, root, "commit", "-q", "-m", "sq")
	os.MkdirAll(filepath.Join(root, "openspec/changes/archive"), 0o755)
	gitT(t, root, "mv", "openspec/changes/c", "openspec/changes/archive/2026-12-05-c")
	commitAll(t, root, "arch")
	if got := CleanArchived(root, nil); got != nil {
		t.Errorf("trunk on origin, archive on local main: %q", got)
	}
	stillThere(t, root, wt, gitOutput(t, wt, "rev-parse", "HEAD"))
}

// B2: a path a commit of the branch touched whose net change is nothing
// keeps the worktree and the branch.
func TestB2HistoryTheTipNoLongerHasKeepsIt(t *testing.T) {
	gap := func(t *testing.T, dir, file string) string {
		t.Helper()
		write(t, filepath.Join(dir, file), "unique work\n")
		commitAll(t, dir, "add unique")
		sha := gitOutput(t, dir, "rev-parse", "HEAD")
		gitT(t, dir, "rm", "-q", file)
		commitAll(t, dir, "drop unique")
		return sha
	}
	why := func(file string) string {
		return "its history holds changes to " + file + " that its tip no longer has"
	}
	// c1: on feat/c.
	s := leftoversRepo(t, false)
	sha := gap(t, s.wt, "src/secret.py")
	if c := cleanupItem(t, s.root, s.wt, ""); c.Merged || !slices.Contains(c.Left, why("src/secret.py")) {
		t.Errorf("c1: %q", c.Left)
	}
	CleanArchived(s.root, nil)
	stillThere(t, s.root, s.wt, sha)
	// c3: on the detached nested c-<sha>.
	s = leftoversRepo(t, false)
	sha = gap(t, s.nested, "src/n.py")
	if c := cleanupItem(t, s.root, s.nested, ""); c.Merged || !slices.Contains(c.Left, why("src/n.py")) {
		t.Errorf("c3: %q", c.Left)
	}
	CleanArchived(s.root, nil)
	stillThere(t, s.root, s.nested, sha)
	// e3b: a worktree owned by its folder's name, on another branch.
	s = leftoversRepo(t, false)
	tools := filepath.Join(s.dir, "tools", "c")
	gitT(t, s.root, "worktree", "add", "-q", "-b", "experiment", tools, "origin/main~1")
	sha = gap(t, tools, "src/e.py")
	if c := cleanupItem(t, s.root, tools, ""); c.Merged || !slices.Contains(c.Left, why("src/e.py")) {
		t.Errorf("e3b: %q", c.Left)
	}
	CleanArchived(s.root, nil)
	stillThere(t, s.root, tools, sha)
}

// B3: only .codegraph is the change's own for the cleanup: Engram's and
// studio's data are work.
func TestB3EngramAndStudioDataAreWork(t *testing.T) {
	// x2: ignored .engram data: left; ignored .codegraph alone: removed.
	s := leftoversRepo(t, false)
	write(t, filepath.Join(s.root, ".git/info/exclude"), ".engram/\n.codegraph/\n.jhon/\n")
	write(t, filepath.Join(s.archive, ".codegraph/idx"), "index\n")
	write(t, filepath.Join(s.wt, ".engram/engram.db"), "memories\n")
	if c := cleanupItem(t, s.root, s.wt, ""); c.Merged || !slices.Contains(c.Left, "1 ignored file git would delete with it (.engram/)") {
		t.Errorf("x2 .engram: %q", c.Left)
	}
	if c := cleanupItem(t, s.root, s.archive, ""); !c.Merged {
		t.Errorf("x2 .codegraph alone: %q", c.Left)
	}
	CleanArchived(s.root, nil)
	stillThere(t, s.root, s.wt, "")
	if _, err := os.Stat(s.archive); err == nil {
		t.Error("x2: the worktree with only .codegraph stays")
	}
	// a7d: untracked .engram beside an edited own record: left, no --force run.
	s = leftoversRepo(t, false)
	write(t, filepath.Join(s.wt, ".engram/engram.db"), "memories\n")
	if c := cleanupItem(t, s.root, s.wt, ""); c.Merged || !slices.Contains(c.Left, "1 untracked file outside the change (.engram/engram.db)") {
		t.Errorf("a7d: %q", c.Left)
	}
	CleanArchived(s.root, nil)
	stillThere(t, s.root, filepath.Join(s.wt, ".engram/engram.db"), "")
	// a8: a committed .engram note not upstream: the branch stays.
	s = leftoversRepo(t, false)
	write(t, filepath.Join(s.wt, ".engram/notes.md"), "committed knowledge\n")
	commitAll(t, s.wt, "engram notes")
	sha := gitOutput(t, s.wt, "rev-parse", "HEAD")
	if c := cleanupItem(t, s.root, s.wt, ""); c.Merged || !slices.Contains(c.Left, "1 commit not on origin/main: engram notes") {
		t.Errorf("a8: %q", c.Left)
	}
	CleanArchived(s.root, nil)
	stillThere(t, s.root, s.wt, sha)
	if !branchExists(t, s.root, "feat/c") {
		t.Error("a8: the branch went")
	}
}

// B4: a branch started after the archive (its merge base holds it) is a
// new change of the same name, no leftover: untouched and unnamed.
func TestB4ANameUsedAgainIsNoLeftover(t *testing.T) {
	for _, commit := range []bool{false, true} {
		s := leftoversRepo(t, false)
		if got := CleanArchived(s.root, nil); len(got) != 5 {
			t.Fatalf("the owner's case: %q", got)
		}
		gitT(t, s.root, "worktree", "add", "-q", "-b", "feat/c", s.wt, "origin/main")
		write(t, filepath.Join(s.wt, "openspec/changes/c/proposal.md"), "NEW c proposal\n")
		if commit {
			commitAll(t, s.wt, "new c proposal")
		}
		if got := CleanArchived(s.root, nil); got != nil {
			t.Errorf("commit %v: %q", commit, got)
		}
		if got := ArchivedCleanup(s.root); len(got) != 0 {
			t.Errorf("commit %v: named %+v", commit, got)
		}
		stillThere(t, s.root, filepath.Join(s.wt, "openspec/changes/c/proposal.md"), "")
	}
}

// s1: nested worktrees go first across changes; s2: the command works with
// only untracked .codegraph; s3: a removal past its deadline is left, named.
func TestS1NestedFirstAcrossChanges(t *testing.T) {
	jhonRoot(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	origin, root := filepath.Join(dir, "origin.git"), filepath.Join(dir, "repo")
	os.Mkdir(origin, 0o755)
	os.Mkdir(root, 0o755)
	gitT(t, origin, "init", "-q", "--bare")
	gitT(t, root, "init", "-q")
	write(t, filepath.Join(root, "openspec/config.yaml"), "delivery: change\n")
	commitAll(t, root, "base")
	gitT(t, root, "remote", "add", "origin", origin)
	gitT(t, root, "worktree", "add", "-q", "-b", "feat/a", filepath.Join(dir, "wt", "a"))
	gitT(t, root, "worktree", "add", "-q", "-b", "feat/z", filepath.Join(dir, "wt", "a", ".wt", "z"))
	for _, n := range []string{"a", "z"} {
		write(t, filepath.Join(root, "openspec/changes/archive/2026-12-05-"+n+"/tasks.md"), "t\n")
	}
	commitAll(t, root, "arch")
	gitT(t, root, "push", "-q", "-u", "origin", "main")
	gitT(t, root, "remote", "set-head", "origin", "main")
	got := CleanArchived(root, nil)
	z := slices.Index(got, "Jhon removed the worktree "+filepath.Join(dir, "wt", "a", ".wt", "z")+" of archived change z: all of it is on origin/main")
	a := slices.Index(got, "Jhon removed the worktree "+filepath.Join(dir, "wt", "a")+" of archived change a: all of it is on origin/main")
	if z < 0 || a < z {
		t.Errorf("z, then a: %q", got)
	}
	if list := gitOutput(t, root, "worktree", "list", "--porcelain"); strings.Contains(list, "prunable") {
		t.Errorf("a worktree left prunable:\n%s", list)
	}
}

func TestS2TheRemovalWorksWithOnlyCodegraphUntracked(t *testing.T) {
	s := leftoversRepo(t, false)
	write(t, filepath.Join(s.archive, ".codegraph/db"), "idx\n")
	if c := cleanupItem(t, s.root, s.archive, ""); !c.Merged || !slices.Contains(c.Commands, "git worktree remove --force "+s.archive) {
		t.Errorf("a7a: %+v", c)
	}
	if got := CleanArchived(s.root, nil); !slices.Contains(got, "Jhon removed the worktree "+s.archive+" of archived change c: all of it is on origin/main") {
		t.Errorf("a7a: %q", got)
	}
}

func TestS3ARemovalPastItsDeadlineIsLeft(t *testing.T) {
	s := leftoversRepo(t, false)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	write(t, filepath.Join(bin, "git"), "#!/bin/sh\nfor a in \"$@\"; do [ \"$a\" = remove ] && exec sleep 30; done\nexec "+real+" \"$@\"\n")
	os.Chmod(filepath.Join(bin, "git"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	was := cleanGitTime
	cleanGitTime = time.Second
	defer func() { cleanGitTime = was }()
	got := CleanArchived(s.root, nil)
	want := "Jhon left the worktree " + s.nested + " of archived change c: git could not remove it: it took over 1s; `git worktree remove " + s.nested + "` would remove it and lose that"
	if len(got) == 0 || got[0] != want {
		t.Errorf("lines:\n got %q\nwant first %q", got, want)
	}
	stillThere(t, s.root, s.nested, "")
}
