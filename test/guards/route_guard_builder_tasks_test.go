// route-guard refuses the launch of a jhon-builder while the change's
// current slice is only an outline (S7 R1, L5): the field session delegated
// the implementation with `jhon status` at `next tasks` and `0/0` tasks in
// its current slice. A builder whose brief names a slice that has tasks (a
// done slice's remediation, L6) passes, and so does every launch that is no
// builder's, a change with no tasks.md, and a change the guard cannot name.

package guards

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// builderBrief is a builder's brief for c1: its scope names a file the
// fixture has.
const builderBrief = "Apply Slice 1 of c1.\n\n## Allowed edit surfaces\n\n- src/app.py\n"

// outlineTasks is c1's tasks.md when Slice 1 is only an outline and Slice 2
// holds the only task, as a delivered slice leaves the next one.
const outlineTasks = "## Intent\n\nWhy.\n\n## Slice 1: a\n\nDelivers: CA-01\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"

// builderLaunch is a builder's Agent call from the owner's session in r.
func builderLaunch(t *testing.T, r rgEnv, kind, brief string) support.Result {
	t.Helper()
	return r.call(t, "Agent", map[string]any{"subagent_type": kind, "prompt": brief}, true)
}

// The outline refusal: exit 2, its exact words, and nothing on stdout.
func TestRouteGuardRefusesABuilderOnAnOutlineSlice(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"jhon-builder", "worker"} {
		r := newRG(t, "")
		support.Write(t, r.p, map[string]string{"openspec/changes/c1/tasks.md": outlineTasks})
		res := builderLaunch(t, r, kind, builderBrief)
		code(t, res, 2, kind+" on an outline slice")
		want := "route-guard: a jhon-builder is not launched for c1 while Slice 1 is only an outline: write Slice 1's tasks in tasks.md first (jhon status: next tasks).\n"
		if res.Stderr != want {
			t.Errorf("%s: stderr\n%q\nwant\n%q", kind, res.Stderr, want)
		}
		if res.Stdout != "" {
			t.Errorf("%s: a refusal prints nothing on stdout: %q", kind, res.Stdout)
		}
	}
}

// The field session's own shape (L5): the session sits in the main checkout,
// the change works in its own worktree, and the launch is made from the
// session's folder.
func TestRouteGuardRefusesABuilderOnAWorktreesOutlineSlice(t *testing.T) {
	t.Parallel()
	r := newRG(t, "")
	lane := filepath.Join(filepath.Dir(r.p), "proj-worktrees", "c1")
	support.Git(t, r.p, "worktree", "add", "-q", "-b", "feat/c1", lane)
	support.Write(t, lane, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n"})
	res := builderLaunch(t, r, "jhon-builder", builderBrief)
	code(t, res, 2, "a builder for the worktree change's outline slice")
	matches(t, res.Stderr, regexp.QuoteMeta("not launched for c1 while Slice 1 is only an outline: write Slice 1's tasks in tasks.md first (jhon status: next tasks)"), "the refusal names the slice")
}

// Every launch the rule must not stop: a slice with tasks, a brief naming a
// slice that has tasks, another agent, a change with no tasks.md, and a
// change the guard cannot name. Each passes silently.
func TestRouteGuardLeavesTheBuilderLaunchesItMust(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		files map[string]string
		kind  string
		brief string
	}{
		{"a slice with tasks", map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [ ] 1.1 a\n"}, "jhon-builder", builderBrief},
		{"a remediation naming a slice that has tasks", map[string]string{"openspec/changes/c1/tasks.md": outlineTasks},
			"jhon-builder", "Fix what verify found in Slice 2.\n\n## Allowed edit surfaces\n\n- src/app.py\n"},
		{"a scout", map[string]string{"openspec/changes/c1/tasks.md": outlineTasks}, "jhon-scout", builderBrief},
		{"a checker", map[string]string{"openspec/changes/c1/tasks.md": outlineTasks}, "jhon-checker", builderBrief},
		{"a change with no tasks.md", map[string]string{"openspec/changes/c1/proposal.md": "## Why\n\nX.\n\n## What Changes\n\nY.\n"}, "jhon-builder", builderBrief},
		{"no change at all", nil, "jhon-builder", builderBrief},
		{"two changes, the guard cannot name the launch's", map[string]string{
			"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n",
			"openspec/changes/c2/tasks.md": "## Slice 1: b\n\nDelivers: CA-02\n",
		}, "jhon-builder", builderBrief},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRG(t, "")
			if c.files != nil {
				support.Write(t, r.p, c.files)
			}
			res := builderLaunch(t, r, c.kind, c.brief)
			code(t, res, 0, c.name)
			if res.Stdout != "" || res.Stderr != "" {
				t.Errorf("%s passes silently: stdout %q, stderr %q", c.name, res.Stdout, res.Stderr)
			}
		})
	}
}
