package guards

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestPreToolPinnedPRFromMainNamesTheDocsBranchNotAnInventedChange(t *testing.T) {
	m := newMG(t)
	support.Git(t, m.p, "checkout", "-q", "main")
	docs := filepath.Join(m.scratch, "docs")
	support.Git(t, m.p, "worktree", "add", "-q", "-b", "topic/docs", docs)
	support.Write(t, docs, map[string]string{"README.md": "# Documentation\n"})
	support.Git(t, docs, "add", "README.md")
	support.Git(t, docs, "commit", "-q", "-m", "documentation")
	head := m.rev(t, "topic/docs")
	support.Git(t, m.p, "update-ref", "refs/remotes/origin/topic/docs", head)

	line := "gh pr merge 8 --rebase --delete-branch --match-head-commit " + head
	r := preToolCall(t, m.env, m.p, "Bash", cmd(line), false)
	code(t, r, 2, line)
	equalStr(t, r.Stdout, "", "pre-tool stdout")
	equalStr(t, r.Stderr, "route-guard: `"+line+"` merges a pull request into the default branch main on its host, and no ready merge check of "+head[:12]+" is on record (the merge gate holds the commit it merges to a ready merge check). Branch topic/docs has no open change on record. If this branch carries implementation work, open its change before requesting a merge check. Otherwise this merge is the owner's: tell the owner the pull request is ready for them to merge.\n", "the refusal from main")
}

func TestJoinedMemberMergeKeepsTheCheckForThePrimarysChange(t *testing.T) {
	w := newWorkspace(t, "openspec/config.yaml")
	support.Write(t, w.app, map[string]string{"openspec/changes/c/tasks.md": "## Slice 1: library\nRepo: lib\n- [ ] Update the library\n"})
	w.join(t, w.lib)
	support.Git(t, w.lib, "checkout", "-q", "-b", "c")
	support.Write(t, w.lib, map[string]string{"src/a.py": "X = 2\n"})
	support.Git(t, w.lib, "commit", "-qam", "library change")
	head := strings.TrimSpace(support.Git(t, w.lib, "rev-parse", "HEAD"))
	support.Git(t, w.lib, "checkout", "-q", "main")

	line := "git merge --ff-only c"
	r := routeCall(t, w.env, w.lib, "Bash", cmd(line))
	code(t, r, 2, line)
	equalStr(t, r.Stdout, "", "route-guard stdout")
	equalStr(t, r.Stderr, "route-guard: `"+line+"` moves the default branch main to "+head[:12]+", and no ready merge check of that commit is on record (a check on the same line never counts: the guard reads the line before it runs): run `jhon deliver check c --action merge` on its own line, fix what it reports, then merge.\n", "the refusal in lib")
}
