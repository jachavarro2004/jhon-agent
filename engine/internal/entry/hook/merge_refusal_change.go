package hook

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

var mergeChangeComponent = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// missingBranchChangeAdvice only replaces advice after a refusal. Call it with
// the source branch that supplied ChangeOfBranch, never an explicit change name.
// A failed lookup tells us nothing about the change: keep the original wording.
func missingBranchChangeAdvice(root, branch string, pullRequest bool) string {
	name := execution.ChangeOfBranch(branch)
	if !mergeChangeComponent.MatchString(name) || !filepath.IsLocal(name) || name == "archive" {
		return ""
	}
	top, ok := project.ReadGit(root, "rev-parse", "--show-toplevel")
	if !ok {
		return ""
	}
	record, err := execution.CommonChangeDir(top, name)
	if err != nil {
		return ""
	}
	absent := func(path string) bool { _, err := os.Lstat(path); return errors.Is(err, fs.ErrNotExist) }
	if !absent(record) {
		return ""
	}
	// A member's record can live in its primary. Even an unreadable or
	// stale pointer is not evidence that the local lookup is sufficient.
	main := project.MainWorktree(top)
	if main == "" || !absent(workspace.File(main)) {
		return ""
	}
	var paths []string
	for _, l := range layout.Layouts {
		paths = append(paths, l.ChangeDir(name))
	}
	absentIn := func(dir string) bool {
		for _, path := range paths {
			if !absent(layout.At(dir, path)) {
				return false
			}
		}
		return true
	}
	if !absentIn(top) {
		return ""
	}
	// A refusal may be rendered from main, not the source branch's worktree.
	// Its local folder or its committed tree is evidence even if main has neither.
	ref := "refs/heads/" + branch
	location, err := project.ReadGitCmd(top, "for-each-ref", "--format=%(refname)%00%(worktreepath)", ref).Output()
	if err != nil {
		return ""
	}
	label, worktree, found := strings.Cut(strings.TrimSuffix(string(location), "\n"), "\x00")
	if !found || label != ref {
		return ""
	}
	if worktree != "" && filepath.Clean(worktree) != filepath.Clean(top) {
		if info, err := os.Stat(worktree); err != nil || !info.IsDir() || !absentIn(worktree) {
			return ""
		}
	}
	entries, err := project.ReadGitCmd(top, append([]string{"ls-tree", "-z", ref, "--"}, paths...)...).Output()
	if err != nil || len(entries) != 0 {
		return ""
	}
	// A branch that only archives a change merges by that change's check (P43).
	if change := ldd.ArchiveBranch(root, branch); change != "" {
		return "Branch " + typed.Shown(branch) + " archives the change " + typed.Shown(change) + ": " + s4Instruction(change)
	}
	subject := "branch"
	if pullRequest {
		subject = "pull request"
	}
	return "Branch " + typed.Shown(branch) + " has no open change on record. If this branch carries implementation work, open its change before requesting a merge check. Otherwise this merge is the owner's: tell the owner the " + subject + " is ready for them to merge."
}
