// T328 (a) (S1, S11, S12; L272 F1, L273 F6, L298, L324): a workspace
// member's words name the member's own run, recorded from the primary
// (`jhon executions run <change> --repo <name>`), never a run in the member
// or `--affected <base>` in the primary; and a run started in the member
// for the primary's change refuses with that line, running and recording
// nothing.

package workspace

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// memberLine is the line a member's words name for change c of the
// primary app, from member lib.
func memberLine(app string) string {
	return "run `jhon executions run c --repo lib` while its new test fails (RED), then again once it passes (GREEN), from " + app
}

// A member's merge check names its own run from the primary, never
// `--affected <base>` in the primary.
func TestMemberMergeReasonNamesItsRunFromThePrimary(t *testing.T) {
	t.Parallel()
	f := memberOnlyFixture(t)
	support.Git(t, f.Lib, "checkout", "-q", "-b", "c")
	support.Write(t, f.Lib, map[string]string{"a/a_test.go": memberTest, "a/a.go": memberFix})
	lddtest.Commit(t, f.Lib, "test and fix together")
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", "lib").Code, 0, "GREEN alone")

	r := f.Run(t, f.Lib, "deliver", "check", "c", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta("has no RED before GREEN on record (LDD, contracts/ldd.md, TDD always): "+memberLine(f.App)+". Keep the work as it is"), "the member's own run")
	lddtest.NoMatch(t, r.Stdout, regexp.QuoteMeta("--affected <base>"), "no affected run in the primary")
}

// A member's status on its default branch names the primary's change and
// the member's own run, recorded from the primary.
func TestMemberStatusStartNamesTheRunFromThePrimary(t *testing.T) {
	t.Parallel()
	f := memberOnlyFixture(t)
	s := lddtest.Object(t, f.Run(t, f.Lib, "status", "--json").Stdout)
	human := f.Run(t, f.Lib, "status").Stdout
	lddtest.Match(t, human, `(?m)^command +`+regexp.QuoteMeta("git switch -c <change>, then from the primary jhon executions run <change> --repo lib")+`$`)
	lddtest.NoMatch(t, human, regexp.QuoteMeta("git switch -c <name>, then jhon executions run"), "no run in the member")
	notes, _ := s["notes"].([]any)
	if len(notes) == 0 || !strings.Contains(notes[0].(string), "a change is the primary's (its folder is in "+f.App+"), on a branch of its own here named after it: `git switch -c <change>`; its runs are recorded from the primary: `jhon executions run <change> --repo lib` while its new test fails (RED), then again once it passes (GREEN)") {
		t.Errorf("notes: %v", notes)
	}
}

// A member on the branch named after the primary's change is told that
// change's run from the primary, not to make the branch.
func TestMemberStatusOnTheChangesBranchNamesItsRun(t *testing.T) {
	t.Parallel()
	f := memberOnlyFixture(t)
	support.Git(t, f.Lib, "checkout", "-q", "-b", "c")
	human := f.Run(t, f.Lib, "status").Stdout
	lddtest.NoMatch(t, human, regexp.QuoteMeta("git switch -c"))
	lddtest.Match(t, human, `(?m)^command +`+regexp.QuoteMeta("from the primary jhon executions run c --repo lib")+`$`)
	lddtest.Match(t, human, regexp.QuoteMeta("on branch c here, named after the primary's change c (its folder is in "+f.App+"): its runs are recorded from the primary: `jhon executions run c --repo lib` while its new test fails (RED), then again once it passes (GREEN)"))
}

// A run started in a workspace member for the primary's change says the
// member's line, recorded from the primary, and runs and records nothing:
// plain, affected, dry and JSON alike.
func TestRunInAMemberForThePrimarysChangeNamesTheRunFromThePrimary(t *testing.T) {
	t.Parallel()
	f := memberOnlyFixture(t)
	support.Git(t, f.Lib, "checkout", "-q", "-b", "c")
	support.Write(t, f.Lib, map[string]string{"a/a_test.go": memberTest})
	lddtest.Commit(t, f.Lib, "test")
	line := "jhon executions: c is a change of the workspace's primary " + f.App + ", and this is its member lib: " + memberLine(f.App) + "; nothing was run or recorded\n"
	before := support.Git(t, f.Lib, "status", "--porcelain", "--untracked-files=all", "--ignored")
	for _, args := range [][]string{
		{"executions", "run", "c"},
		{"executions", "run", "c", "--affected", "main"},
		{"executions", "run", "c", "--dry-run"},
		{"executions", "run", "c", "--json"},
	} {
		r := f.Run(t, f.Lib, args...)
		lddtest.Equal(t, r.Code, 2, args, r.Out())
		lddtest.Equal(t, r.Stderr, line, args)
		lddtest.Equal(t, r.Stdout, "", args)
		if _, err := os.Stat(filepath.Join(f.App, "ldd", "changes", "c", "execution-record.json")); err == nil {
			t.Errorf("%v wrote the primary's record", args)
		}
		if _, err := os.Stat(filepath.Join(f.Lib, ".git", "jhon", "changes")); err == nil {
			t.Errorf("%v wrote a record in the member", args)
		}
		lddtest.Equal(t, support.Git(t, f.Lib, "status", "--porcelain", "--untracked-files=all", "--ignored"), before, args, "the member's tree")
	}
}

// PRESERVE (L289): a member with its own LDD folder and its own change of
// that name records there, as before.
func TestRunInAMemberWithItsOwnChangeRecordsThere(t *testing.T) {
	t.Parallel()
	f := lddtest.WorkspaceFixture(t)
	support.Write(t, f.Lib, map[string]string{"ldd/changes/c/tasks.md": "- [x] done\n"})
	r := f.Run(t, f.Lib, "executions", "run", "c")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta("record ldd/changes/c/execution-record.json"))
}

// PRESERVE (L304 B1): a joined member with its own LDD layout, on a branch
// named after the change, whose folderless change is active, records its
// own run there, as before; its dry run too.
func TestMemberWithItsOwnFolderlessChangeRecordsThere(t *testing.T) {
	t.Parallel()
	f := lddtest.WorkspaceFixture(t)
	support.Git(t, f.Lib, "checkout", "-q", "-b", "c")
	support.Write(t, f.Lib, map[string]string{"a/a.go": "package a // good, changed\n"})
	lddtest.Commit(t, f.Lib, "a change")
	r := f.Run(t, f.Lib, "executions", "run", "c", "--dry-run")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.NoMatch(t, r.Out(), "is a change of the workspace's primary")
	r = f.Run(t, f.Lib, "executions", "run", "c")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.NoMatch(t, r.Out(), "is a change of the workspace's primary")
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta("record     .git/jhon/changes/c/execution-record.json"))
}
