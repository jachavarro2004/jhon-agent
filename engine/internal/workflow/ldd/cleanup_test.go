package ldd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

// T80b (L586, L589, L1074), T347: after a change is archived on the
// default branch, `jhon status` names the linked worktree and the branch it
// leaves behind, whether all of it is on the default branch (what a main
// session's start removes) or what removing it would lose, and the
// commands that remove them. Status only reports: it removes nothing.

// archivedRepo is a repository at <dir>/repo on main holding the LDD
// config, with change shipping-cost worked in the linked worktree
// <dir>/repo-worktrees/shipping-cost on branch feat/shipping-cost, archived
// there and merged into main by a rebase after another change (so the
// branch's merge base holds no archive, B4): the state a session leaves
// after delivery. No remote: withOrigin gives it one.
func archivedRepo(t *testing.T) (root, wt string) {
	t.Helper()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	root, wt = filepath.Join(dir, "repo"), filepath.Join(dir, "repo-worktrees", "shipping-cost")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "init", "-q")
	write(t, filepath.Join(root, "openspec/config.yaml"), "delivery: change\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "base")
	gitT(t, root, "worktree", "add", "-q", "-b", "feat/shipping-cost", wt)
	write(t, filepath.Join(wt, "openspec/changes/archive/2026-11-16-shipping-cost/tasks.md"), "## Slice 1: a\n- [x] 1.1 a\n")
	write(t, filepath.Join(wt, "src/shipping.py"), "COST = 1\n")
	gitT(t, wt, "add", "-A")
	gitT(t, wt, "commit", "-q", "-m", "shipping cost")
	write(t, filepath.Join(root, "src/other.py"), "OTHER = 1\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "other change")
	gitT(t, root, "cherry-pick", "feat/shipping-cost")
	return root, wt
}

// withOrigin gives root a bare origin holding its main, origin/HEAD naming
// it: the only default branch a removal reads (B1).
func withOrigin(t *testing.T, root string) {
	t.Helper()
	origin := filepath.Join(filepath.Dir(root), "origin.git")
	if err := os.Mkdir(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, origin, "init", "-q", "--bare")
	gitT(t, root, "remote", "add", "origin", origin)
	gitT(t, root, "push", "-q", "-u", "origin", "main")
	gitT(t, root, "remote", "set-head", "origin", "main")
}

// cleanupView is the status's cleanup notes, its text, and its JSON.
func cleanupView(t *testing.T, root string) (s Status, text, raw string) {
	t.Helper()
	s = statusOf(t, root, nil)
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return s, Human(s), string(b)
}

func cleanupNotes(s Status) []string {
	var out []string
	for _, n := range s.Notes {
		if strings.HasPrefix(n, "archived change ") {
			out = append(out, n)
		}
	}
	return out
}

func TestArchivedChangeNamesItsWorktreeAndMergedBranch(t *testing.T) {
	root, wt := archivedRepo(t)
	withOrigin(t, root)
	s, text, raw := cleanupView(t, root)
	note := "archived change shipping-cost still has its worktree " + wt + " and its branch feat/shipping-cost, all of it on origin/main: the next session start removes them, or now `git worktree remove " + wt + "` and `git branch -D feat/shipping-cost`"
	if got := cleanupNotes(s); len(got) != 1 || got[0] != note {
		t.Errorf("notes:\n got %q\nwant %q", got, note)
	}
	if !strings.Contains(text, "\n  - "+note) {
		t.Errorf("the text names it:\n%s", text)
	}
	want := `,"cleanup":[{"change":"shipping-cost","worktree":` + jsonString(t, wt) + `,"branch":"feat/shipping-cost","merged":true,"left":[],"commands":["git worktree remove ` + strings.Trim(jsonString(t, wt), `"`) + `","git branch -D feat/shipping-cost"]}]}`
	if !strings.HasSuffix(raw, want) {
		t.Errorf("the JSON names it, the last key:\n got %s\nwant suffix %s", raw, want)
	}
	// Status removes nothing (K3).
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("the worktree was removed: %v", err)
	}
	if !branchExists(t, root, "feat/shipping-cost") {
		t.Error("the branch was deleted")
	}
	// From the worktree itself, the same.
	if got := cleanupNotes(statusOf(t, wt, nil)); len(got) != 1 || got[0] != note {
		t.Errorf("from the worktree:\n got %q\nwant %q", got, note)
	}
}

func TestArchivedChangeWithACommitNotOnMainIsLeft(t *testing.T) {
	root, wt := archivedRepo(t)
	write(t, filepath.Join(wt, "src/late.py"), "LATE = 1\n")
	gitT(t, wt, "add", "-A")
	gitT(t, wt, "commit", "-q", "-m", "late")
	s, _, raw := cleanupView(t, root)
	note := "archived change shipping-cost still has its worktree " + wt + " and its branch feat/shipping-cost, left: 1 commit not on main: late; `git worktree remove " + wt + "` and `git branch -D feat/shipping-cost` would remove them and lose that"
	if got := cleanupNotes(s); len(got) != 1 || got[0] != note {
		t.Errorf("notes:\n got %q\nwant %q", got, note)
	}
	if !strings.Contains(raw, `"merged":false,"left":["1 commit not on main: late"],"commands":["git worktree remove `) {
		t.Errorf("what it would lose, and the commands:\n%s", raw)
	}
	// The worktree gone, the branch alone.
	gitT(t, root, "worktree", "remove", wt)
	s, _, raw = cleanupView(t, root)
	note = "archived change shipping-cost still has its branch feat/shipping-cost, left: 1 commit not on main: late; `git branch -D feat/shipping-cost` would remove it and lose that"
	if got := cleanupNotes(s); len(got) != 1 || got[0] != note {
		t.Errorf("branch alone:\n got %q\nwant %q", got, note)
	}
	if !strings.HasSuffix(raw, `,"cleanup":[{"change":"shipping-cost","worktree":null,"branch":"feat/shipping-cost","merged":false,"left":["1 commit not on main: late"],"commands":["git branch -D feat/shipping-cost"]}]}`) {
		t.Errorf("branch alone, JSON:\n%s", raw)
	}
}

func TestArchivedChangeNamesWhatIsLeftAndNothingOnceGone(t *testing.T) {
	root, wt := archivedRepo(t)
	_, cleanText, cleanJSON := func() (Status, string, string) {
		// The same repository with neither: the view a change leaves cleaned up.
		gitT(t, root, "worktree", "remove", wt)
		gitT(t, root, "branch", "-D", "feat/shipping-cost")
		return cleanupView(t, root)
	}()
	if strings.Contains(cleanText+cleanJSON, "archived change") || strings.Contains(cleanJSON, `"cleanup"`) {
		t.Errorf("both gone, nothing is named (K2):\n%s\n%s", cleanText, cleanJSON)
	}

	// A merged branch whose worktree is gone.
	root, wt = archivedRepo(t)
	withOrigin(t, root)
	gitT(t, root, "worktree", "remove", wt)
	s, _, raw := cleanupView(t, root)
	note := "archived change shipping-cost still has its branch feat/shipping-cost, all of it on origin/main: the next session start removes it, or now `git branch -D feat/shipping-cost`"
	if got := cleanupNotes(s); len(got) != 1 || got[0] != note {
		t.Errorf("branch alone:\n got %q\nwant %q", got, note)
	}
	if !strings.HasSuffix(raw, `,"cleanup":[{"change":"shipping-cost","worktree":null,"branch":"feat/shipping-cost","merged":true,"left":[],"commands":["git branch -D feat/shipping-cost"]}]}`) {
		t.Errorf("branch alone, JSON:\n%s", raw)
	}

	// A detached worktree, its branch gone: the worktree alone, by its path.
	root, wt = archivedRepo(t)
	withOrigin(t, root)
	gitT(t, wt, "checkout", "-q", "--detach")
	gitT(t, root, "branch", "-D", "feat/shipping-cost")
	s, _, raw = cleanupView(t, root)
	note = "archived change shipping-cost still has its worktree " + wt + ", all of it on origin/main: the next session start removes it, or now `git worktree remove " + wt + "`"
	if got := cleanupNotes(s); len(got) != 1 || got[0] != note {
		t.Errorf("worktree alone:\n got %q\nwant %q", got, note)
	}
	if !strings.Contains(raw, `"branch":null,"merged":true,"left":[],"commands":["git worktree remove `) {
		t.Errorf("worktree alone, JSON:\n%s", raw)
	}
}

func TestCleanupNamesOnlyArchivedChanges(t *testing.T) {
	root, _ := archivedRepo(t)
	// A branch naming an active change, and one naming none, are not named.
	write(t, filepath.Join(root, "openspec/changes/rates/tasks.md"), "## Slice 1: a\n- [ ] 1.1 a\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "plan rates")
	gitT(t, root, "branch", "feat/rates")
	gitT(t, root, "branch", "chore/tidy")
	// An archived change a branch only contains, not ends with, is not its.
	write(t, filepath.Join(root, "openspec/changes/archive/2026-11-01-old/tasks.md"), "- [x] a\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "old")
	gitT(t, root, "branch", "feat/hold")
	gitT(t, root, "branch", "feat/old-rates")
	s, _, raw := cleanupView(t, root)
	got := cleanupNotes(s)
	if len(got) != 1 || !strings.HasPrefix(got[0], "archived change shipping-cost ") {
		t.Errorf("only the archived change:\n%q", got)
	}
	if strings.Contains(raw, "feat/rates") || strings.Contains(raw, "chore/tidy") || strings.Contains(raw, "hold") || strings.Contains(raw, "old-rates") {
		t.Errorf("an active change's branch or an unrelated one is named:\n%s", raw)
	}
	// A project nested in a repository has no branches of its own.
	write(t, filepath.Join(root, "sub/openspec/changes/archive/2026-11-16-shipping-cost/tasks.md"), "- [x] a\n")
	if n := cleanupNotes(statusOf(t, filepath.Join(root, "sub"), nil)); len(n) != 0 {
		t.Errorf("a nested project, no cleanup: %q", n)
	}
	// Outside a repository: nothing.
	plain, _ := filepath.EvalSymlinks(t.TempDir())
	write(t, filepath.Join(plain, "openspec/changes/archive/2026-11-16-x/tasks.md"), "- [x] a\n")
	if n := cleanupNotes(statusOf(t, plain, nil)); len(n) != 0 {
		t.Errorf("no repository, no cleanup: %q", n)
	}
}

func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func branchExists(t *testing.T, root, branch string) bool {
	t.Helper()
	return exec.Command("git", "-C", root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Run() == nil
}

// T308 verifier probe: cleanup with only one of worktree and branch
// typable gives the typable one's command, names the other in words, and
// never puts the untypable value inside a command.
func TestCleanupWithOneUntypableValue(t *testing.T) {
	for _, tc := range []struct {
		wt, br string
		merged bool
		want   []string
	}{
		{"/w/x\ry", "feature/x", true, []string{"git branch -D feature/x"}},
		{"/w/ok", "feature/x", true, []string{"git worktree remove /w/ok", "git branch -D feature/x"}},
		{"/w/x\u202ey", "feature/x", false, []string{"git branch -D feature/x"}},
		{"/w/x\xffy", "b\x01", true, []string{}},
	} {
		wt, br := tc.wt, tc.br
		c := Cleanup{Change: "c", Worktree: &wt, Branch: &br, Merged: tc.merged, Left: []string{}, into: "main"}
		if !tc.merged {
			c.Left = []string{"1 commit not on main: x"}
		}
		got := c.commands()
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%q %q: commands %q, want %q", wt, br, got, tc.want)
		}
		n := c.Note()
		t.Logf("note: %q", n)
		for _, cmd := range got {
			if strings.ContainsAny(cmd, "\r\u202e\x01") {
				t.Errorf("command holds an untypable value: %q", cmd)
			}
		}
		// The value no line can hold is named in words, escaped (T308).
		if strings.ContainsAny(n, "\r\u202e\x01") || (!typed.Typable(wt) || !typed.Typable(br)) && !strings.Contains(n, "cannot be typed safely") {
			t.Errorf("note %q", n)
		}
	}
}
