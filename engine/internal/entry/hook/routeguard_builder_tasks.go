package hook

// A builder applies a slice that has its tasks (S7 R1, L5): in the field
// session `jhon status` said `next tasks` with `0/0` tasks in the change's
// current slice, and the implementation was delegated to a jhon-builder
// anyway. Status notes never stop anything (contracts/ldd.md, "The record");
// this is the one refusal the outline adds: it stops the launch, never the
// write. A builder whose brief names a slice that has tasks (a
// done slice's remediation, L6) passes, as does every agent that is no
// builder, a change with no tasks.md, and a change the guard cannot name.
// A launched builder reaches this guard in Claude Code and in pi alike
// (shell/lib/guards/guards.ts); `subagent_continue` sends no Agent call and
// so passes unjudged.

import (
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// builderAgent is the bounded writer a change's slice is applied by (LDD's
// apply step, contracts/ldd.md).
const builderAgent = "jhon-builder"

// builderOutlineRefusal is why a jhon-builder launched in the repository at
// top may not start, or "" when it may.
func builderOutlineRefusal(top, brief string) string {
	change, slice, ok := builderSlice(top, brief)
	if !ok {
		return ""
	}
	noun := typed.Shown(sliceNoun(slice))
	return "a " + builderAgent + " is not launched for " + typed.Shown(change) + " while " + noun +
		" is only an outline: write " + noun + "'s tasks in tasks.md first (jhon status: next tasks)."
}

// sliceNoun is a slice's name as the refusal says it: its `Slice <n>` number,
// the title a heading writes after the colon left out.
func sliceNoun(name string) string {
	noun, _, _ := strings.Cut(name, ":")
	return strings.TrimSpace(noun)
}

// builderSlice is the change a builder launch is for and the slice of it
// that holds no task yet: the change `jhon status` selects at top, else the
// one exactly one of top's linked worktrees selects (a change works in its
// own worktree, T85a). ok is false when the guard cannot name the change:
// none is selected, two worktrees name two of them, or the slice it names
// has its tasks.
func builderSlice(top, brief string) (change, slice string, ok bool) {
	change, slice, ok = outlineAt(top, brief)
	if change != "" {
		return change, slice, ok
	}
	var named int
	for _, w := range vcs.LinkedWorktrees(top) {
		c, s, outlined := outlineAt(w.Path, brief)
		if c == "" {
			continue
		}
		named++
		if named > 1 {
			// Two worktrees name two changes: which one this launch is for
			// cannot be told, and the guard refuses nothing it cannot name.
			return "", "", false
		}
		change, slice, ok = c, s, outlined
	}
	return change, slice, ok
}

// outlineAt is the change `jhon status` selects at root and the slice of it
// a builder may not start on (ldd.OutlineSlice): change is "" when none is
// selected.
func outlineAt(root, brief string) (change, slice string, ok bool) {
	st, err := ldd.StatusOf(root, nil)
	if err != nil || st.Change == nil {
		return "", "", false
	}
	slice, ok = ldd.OutlineSlice(st.Tasks, brief)
	return *st.Change, slice, ok
}
