package ldd

import (
	"os"
	"path/filepath"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

// SmallRedGreen is how a small change records its RED and GREEN (T146h
// L4): the bare run twice, no unit's run between.
const SmallRedGreen = "run `jhon executions run` while its new test fails (RED), then `jhon executions run` again once it passes (GREEN): two runs, nothing between"

// Small is whether the status is a small change's (T146 FA2): no folder,
// and a record that needs no tasks.md.
func (s Status) Small() bool { return s.Branch != "" && s.Needs != nil && !s.Needs.Tasks }

// NotSmall is whether the repository holding dir has a change selected
// that is not small: a session there starts with the full context
// (T146h T2). No LDD config, no change, or a small one is false.
func NotSmall(dir string) bool {
	top, _ := riskGit(dir, "rev-parse", "--show-toplevel")
	top = jscompat.Trim(top)
	if top == "" || !project.UsesLdd(top) {
		return false
	}
	s, err := StatusOf(top, nil)
	return err == nil && s.Change != nil && !s.Small()
}

// FullContextFile is the install's full context for runtime (T146h L2):
// <home>/.local/share/jhon/current/prose/full-<runtime>.md, the file the
// renderer writes and the lean text points to.
func FullContextFile(home, runtime string) string {
	return filepath.Join(home, ".local", "share", "jhon", "current", "prose", "full-"+runtime+".md")
}

// sessionRuntime is the runtime the calling session runs in, from its
// environment: pi's agent directory (jhon start pi), else Claude Code's
// marker; "" for neither.
func sessionRuntime() string {
	switch {
	case os.Getenv("PI_CODING_AGENT_DIR") != "":
		return "pi"
	case os.Getenv("CLAUDECODE") != "":
		return "claude-code"
	}
	return ""
}

// NotSmallNote is what status tells a change that is not small (T146h T1):
// read the full context of the session's runtime before the next edit;
// outside both runtimes it names Claude Code's file and pi's beside it.
func NotSmallNote() string {
	home := project.Home()
	rt := sessionRuntime()
	if rt == "" {
		return "not small: read " + FullContextFile(home, "claude-code") + " (pi: full-pi.md) before the next edit"
	}
	return "not small: read " + FullContextFile(home, rt) + " before the next edit"
}

// SmallChangeNote is what status tells a small change: no bookkeeping, and
// its GREEN run is its delivery evidence once the tree it tested is committed.
func SmallChangeNote(change string) string {
	return "small change (no folder, one component, under the advisory size, not high risk): it " + SmallKeepsNo + ", and saves no memory or session summary; the run that records its GREEN is its delivery evidence: commit the tree it tested, then " + typed.Code("jhon deliver check "+typed.Change(change), change) + ", with no re-run"
}

// SmallKeepsNo is what a small change keeps none of, in the words the
// prose, the route text and pi's todo text share (T146g G3).
const SmallKeepsNo = "keeps no tasks.md, archive, light verify or todo list"

// SmallStart is the commands a small change starts with on the default
// branch (T146g G1): its own branch, then its run.
const SmallStart = "git switch -c <name>, then jhon executions run"

// MemberStart is SmallStart in name, a joined member of a workspace
// (T328): a change there is the primary's, its branch named after it, and
// its runs are the member's own, recorded from the primary.
func MemberStart(name string) string {
	return "git switch -c <change>, then from the primary jhon executions run <change> --repo " + typed.Word(name)
}

// MemberStartNote is StartNote in name, a joined member of primary's
// workspace (T328): a change there is the primary's (its folder in the
// primary), on a branch named after it, and its RED and GREEN are the
// member's own runs, recorded in the primary's record from the primary.
func MemberStartNote(primary, name string) string {
	return "no active change here: in " + name + ", a member of the workspace of " + primary + ", a change is the primary's (its folder is in " + primary + "), on a branch of its own here named after it: `git switch -c <change>`; its runs are recorded from the primary: " +
		typed.Code("jhon executions run <change> --repo "+typed.Word(name), name) + " while its new test fails (RED), then again once it passes (GREEN)"
}

// NoGitStartNote is what status says with no change in progress in a folder
// that is no git repository: a change starts as its folder there, and a
// small change, which a branch names, needs git first.
func NoGitStartNote(changes string) string {
	return "no active change under " + changes + "/ and no git repository here: a change starts as its folder, `" + changes + "/<name>/tasks.md`; a small change on a branch of its own needs git, which is initialised only with the owner's consent"
}

// StartNote is what status says with no change in progress under changes/
// on the default branch: how a small change starts, and today's words for
// one that is not small.
func StartNote(changes string) string {
	return "no active change under " + changes + "/: a small change (one component, under the advisory size, not high risk) starts on a branch of its own: `git switch -c <name>`, then `jhon executions run` while its new test fails (RED) and again once it passes (GREEN); a change that is not small (several components, over the advisory size, or high risk): before you finish, start one (tasks.md) and record a run (`jhon executions run`)"
}
