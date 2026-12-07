package ldd

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// The pass a main session's start runs (T347, K5) takes at most
// cleanChanges archived changes, and starts none after cleanTime: the rest
// waits for the next start, which the last line says.
const (
	// CleanArchivedSetting turns the pass off (T347): on by default.
	CleanArchivedSetting = "ldd.clean_archived"
	cleanChanges         = 5
	cleanTime            = 4 * time.Second
)

// cleanGitTime bounds each git call that removes: one past it is stopped,
// and what it was removing is left and named.
var cleanGitTime = 10 * time.Second

// CleanArchivedOn is whether CleanArchivedSetting is on. ldd reads no
// settings: the hook package, which every binary links, sets it to the
// owner's setting; on until then (the default).
var CleanArchivedOn = func() bool { return true }

// CleanArchived removes what the archived changes of dir's repository left
// behind and ArchivedCleanup finds all of on the default branch (K2, K3),
// for a main session that works in dir and keep, whose worktrees stay: each
// worktree, nested ones first, removed whole before its branch is deleted,
// so a pass cut short leaves what the next one finishes. Its lines say
// what it removed and what it left, one each. None outside a project
// that uses LDD at its repository's top level, and none, nothing removed,
// with CleanArchivedSetting false.
func CleanArchived(dir string, keep []string) []string {
	if !CleanArchivedOn() {
		return nil
	}
	root := vcs.GitTopLevel(dir)
	if root == "" || !layout.For(root).Detect(root) {
		return nil
	}
	start := time.Now()
	var lines, done, failed []string
	more := map[string]bool{}
	plan := slices.DeleteFunc(planCleanup(gitReads{}, root, append([]string{dir}, keep...)), func(c Cleanup) bool { return c.local })
	// The deepest worktree first, whatever its change; branches alone last (s1).
	depth := func(c Cleanup) int {
		if c.Worktree == nil {
			return -1
		}
		return strings.Count(*c.Worktree, string(filepath.Separator))
	}
	slices.SortStableFunc(plan, func(a, b Cleanup) int { return depth(b) - depth(a) })
	for _, c := range plan {
		if !slices.Contains(done, c.Change) {
			if len(done) == cleanChanges || time.Since(start) > cleanTime {
				more[c.Change] = true
				continue
			}
			done = append(done, c.Change)
		}
		lines = append(lines, c.clean(root, &failed)...)
	}
	if len(more) > 0 {
		lines = append(lines, fmt.Sprintf("Jhon left what %d more archived change(s) left behind for the next session start", len(more)))
	}
	return lines
}

// clean removes c when all of it is on the default branch, and says so,
// or says why it stays; failed are the worktrees git could not remove,
// which keep any worktree holding them.
func (c Cleanup) clean(root string, failed *[]string) []string {
	of := " of archived change " + typed.Shown(c.Change)
	left := func(what, value, cmd string, why []string) string {
		return "Jhon left the " + what + " " + typed.Shown(value) + of + ": " + strings.Join(why, "; ") + "; " + typed.Code(cmd, value) + " would remove it and lose that"
	}
	var out []string
	why := slices.Clone(c.Left)
	if c.Worktree != nil {
		w := *c.Worktree
		for _, f := range *failed {
			if strings.HasPrefix(f, w+string(filepath.Separator)) || filepath.Dir(f) == w+"-worktrees" {
				why = append(why, "the worktree "+typed.Shown(f)+" inside it stays")
			}
		}
		if len(why) == 0 {
			args := []string{"worktree", "remove", w}
			if c.force {
				args = []string{"worktree", "remove", "--force", w}
			}
			if msg, err := cleanGit(root, args...); err != nil || project.Exists(w) {
				*failed = append(*failed, w)
				why = append(why, "git could not remove it: "+typed.Shown(firstLine(string(msg))))
			}
		}
		if len(why) > 0 {
			out = append(out, left("worktree", w, c.removeWorktree(), why))
			if c.Branch != nil {
				out = append(out, "Jhon left the branch "+typed.Shown(*c.Branch)+of+": its worktree stays")
			}
			return out
		}
		out = append(out, "Jhon removed the worktree "+typed.Shown(w)+of+": all of it is on "+c.into)
	}
	if c.Branch == nil {
		return out
	}
	b := *c.Branch
	if sha, ok := gitReads(nil).git(root, "rev-parse", "--verify", "--quiet", "refs/heads/"+b); !ok || jscompat.Trim(sha) != c.head {
		why = append(why, "it moved since Jhon read it")
	}
	if len(why) == 0 {
		if msg, err := cleanGit(root, "branch", "-D", "--", b); err != nil {
			why = append(why, "git could not delete it: "+typed.Shown(firstLine(string(msg))))
		}
	}
	if len(why) > 0 {
		return append(out, left("branch", b, "git branch -D "+typed.Word(b), why))
	}
	return append(out, "Jhon deleted the branch "+typed.Shown(b)+of+": all of it is on "+c.into)
}

// cleanGit runs a git that removes, stopped past cleanGitTime (s3); the
// error then says so, git's output otherwise.
func cleanGit(root string, args ...string) (string, error) {
	c := project.GitCmd(root, args...)
	if c.Err != nil {
		return c.Err.Error(), c.Err
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanGitTime)
	defer cancel()
	cc := exec.CommandContext(ctx, c.Path, c.Args[1:]...)
	cc.Dir, cc.Env, cc.WaitDelay = c.Dir, c.Env, time.Second
	out, err := cc.CombinedOutput()
	if ctx.Err() != nil {
		return "it took over " + cleanGitTime.String(), ctx.Err()
	}
	return string(out), err
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return l
}

// archivedHere is the default branch holding change archived, for a
// project at its repository's top level where change is still active (K6);
// "" when it does not.
func archivedHere(g gitReads, root, change string) string {
	if top := vcs.GitTopLevel(root); top == "" || project.Realish(top) != project.Realish(root) {
		return ""
	}
	if v, ok := readArchived(g, root); ok && len(v.archived[change]) > 0 {
		return v.into
	}
	return ""
}
