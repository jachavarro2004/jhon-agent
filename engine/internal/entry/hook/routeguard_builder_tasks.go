package hook

// A builder applies a slice that has its tasks (S7 R1, L5): in the field
// session `jhon status` said `next tasks` with `0/0` tasks in the change's
// current slice, and the implementation was delegated to a jhon-builder
// anyway. Status notes never stop anything (contracts/ldd.md, "The record");
// this is the one refusal the outline adds: it stops the launch, never the
// write. A builder whose brief names a slice that has tasks (a
// done slice's remediation, L6) passes, as does every agent that is no
// builder, a change with no tasks.md, and a change the guard cannot name.
// The change is the one `jhon status` selects, else the one the repository's
// linked worktrees on a branch name (a worktree with no branch, a detached
// slice run's or a deploy's, is skipped: P45 L5): two worktrees of one
// change are one change, two different changes are none the guard can name,
// and a checkout with no layout of its own judges a launch the change's
// worktree answers.
// A launched builder reaches this guard in Claude Code and in pi alike
// (shell/lib/guards/guards.ts); `subagent_continue` sends no Agent call and
// so passes unjudged.

import (
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/retirednames"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// builderAgent is the bounded writer a change's slice is applied by (LDD's
// apply step, contracts/ldd.md).
const builderAgent = "jhon-builder"

// builderRefusal is why an Agent call launch is refused for an outline
// slice, or "" when it is no builder's or the outline it names may start.
func builderRefusal(top string, p Payload) string {
	if p.Str("tool_name") != "Agent" || retirednames.AgentNow(strings.TrimSpace(p.Obj("tool_input").Str("subagent_type"))) != builderAgent {
		return ""
	}
	return builderOutlineRefusal(top, p.Obj("tool_input").Str("prompt"))
}

// builderOutlineRefusal is why a jhon-builder launched in the repository at
// top may not start, or "" when it may.
func builderOutlineRefusal(top, brief string) string {
	change, slice, ok := builderSlice(top, brief)
	if !ok {
		return ""
	}
	noun := typed.Shown(ldd.SliceNoun(slice))
	return "a " + builderAgent + " is not launched for " + typed.Shown(change) + " while " + noun +
		" is only an outline: write " + noun + "'s tasks in tasks.md first (jhon status: next tasks)."
}

// builderSlice is the change a builder launch is for and the slice of it
// that holds no task yet: the change `jhon status` selects at top, else the
// one of top's linked worktrees selects when those name one change (a change
// works in its own worktree, T85a). ok is false when the guard cannot name
// the change: none is selected, the worktrees name two different changes, or
// the slice it names has its tasks. Two worktrees of one change name one
// change. A worktree with no branch (a detached slice run's
// <repo>-worktrees/<change>-<sha>, a deploy's) is not read (P45 S3, L5): a
// full status of every worktree took 8.5 s of the hook's 9 s in the field
// (L1, S2), mostly in detached slice runs. Every worktree on a branch is
// read, whether or not its branch names its change (a lane, L4).
func builderSlice(top, brief string) (change, slice string, ok bool) {
	change, slice, ok = outlineAt(top, brief)
	if change != "" {
		return change, slice, ok
	}
	if top == "" {
		return "", "", false
	}
	defer judgeWorktree("")
	var named []string
	for _, w := range vcs.LinkedWorktrees(top) {
		if w.Branch == "" {
			continue
		}
		judgeWorktree(w.Path)
		c, s, outlined := outlineAt(w.Path, brief)
		if c == "" || slices.Contains(named, c) {
			continue
		}
		named = append(named, c)
		if len(named) > 1 {
			// Two worktrees name two different changes: which one this launch
			// is for cannot be told, and the guard refuses nothing it cannot name.
			return "", "", false
		}
		change, slice, ok = c, s, outlined
	}
	return change, slice, ok
}

// outlineAt is the change `jhon status` selects at root and the slice of it
// a builder may not start on (ldd.OutlineSlice): change is "" when none is
// selected. Tests replace it.
var outlineAt = func(root, brief string) (change, slice string, ok bool) {
	st, err := ldd.StatusOf(root, nil)
	if err != nil || st.Change == nil {
		return "", "", false
	}
	slice, ok = ldd.OutlineSlice(st.Tasks, brief)
	return *st.Change, slice, ok
}
