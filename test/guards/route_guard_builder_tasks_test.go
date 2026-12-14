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
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// builderBrief is a builder's brief for c1: its scope names a file the
// fixture has.
const builderBrief = "Apply Slice 1 of c1.\n\n## Allowed edit surfaces\n\n- src/app.py\n"

// outlineTasks is c1's tasks.md when Slice 1 is only an outline and Slice 2
// holds the only task, as a delivered slice leaves the next one.
const outlineTasks = "## Intent\n\nWhy.\n\n## Slice 1: a\n\nDelivers: CA-01\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"

// taskedFirstTasks is the other way round: the delivered slice, Slice 1, has
// its tasks, and the current one, Slice 2, is only an outline.
const taskedFirstTasks = "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n"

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

// B1: a brief that names the outline slice is a launch for it, however many
// slices that have tasks it names with it: "Apply Slice 2 of c1; Slice 1
// left the helper you reuse" applies Slice 2, which has no tasks yet.
func TestRouteGuardRefusesABuilderWhoseBriefNamesTheOutlineSlice(t *testing.T) {
	t.Parallel()
	for _, brief := range []string{
		"Apply Slice 2 of c1; Slice 1 left the helper you reuse.\n\n## Allowed edit surfaces\n\n- src/app.py\n",
		"Apply Slice 2 of c1, as Slice 1 was applied.\n\n## Allowed edit surfaces\n\n- src/app.py\n",
	} {
		r := newRG(t, "")
		support.Write(t, r.p, map[string]string{"openspec/changes/c1/tasks.md": taskedFirstTasks})
		res := builderLaunch(t, r, "jhon-builder", brief)
		code(t, res, 2, brief)
		matches(t, res.Stderr, regexp.QuoteMeta("not launched for c1 while Slice 2 is only an outline: write Slice 2's tasks in tasks.md first"), "the refusal names the outline slice the brief names")
	}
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
		// A1: the brief's slice number may be spelled `Slice-1` or `Slice 01`.
		{"a remediation naming `Slice-1`", map[string]string{"openspec/changes/c1/tasks.md": taskedFirstTasks},
			"jhon-builder", "Fix the Slice-1 findings.\n\n## Allowed edit surfaces\n\n- src/app.py\n"},
		{"a remediation naming `Slice 01`", map[string]string{"openspec/changes/c1/tasks.md": taskedFirstTasks},
			"jhon-builder", "Fix Slice 01 findings.\n\n## Allowed edit surfaces\n\n- src/app.py\n"},
		{"a remediation naming `Slice 1` of a tasked first slice", map[string]string{"openspec/changes/c1/tasks.md": taskedFirstTasks},
			"jhon-builder", "Fix what verify found in Slice 1.\n\n## Allowed edit surfaces\n\n- src/app.py\n"},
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

// The worktree fallback names a change, not a worktree: two worktrees of one
// change name one launch's change, so the outline refusal holds.
func TestRouteGuardRefusesABuilderWhileTwoWorktreesNameOneChange(t *testing.T) {
	t.Parallel()
	r := newRG(t, "")
	one := filepath.Join(filepath.Dir(r.p), "proj-worktrees", "c1a")
	two := filepath.Join(filepath.Dir(r.p), "proj-worktrees", "c1b")
	support.Git(t, r.p, "worktree", "add", "-q", "-b", "feat/c1a", one)
	support.Git(t, r.p, "worktree", "add", "-q", "-b", "feat/c1b", two)
	for _, w := range []string{one, two} {
		support.Write(t, w, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n"})
	}
	res := builderLaunch(t, r, "jhon-builder", builderBrief)
	code(t, res, 2, "two worktrees of one change")
	matches(t, res.Stderr, regexp.QuoteMeta("not launched for c1 while Slice 1 is only an outline: write Slice 1's tasks in tasks.md first"), "the refusal names the change both worktrees carry")
}

// Two worktrees naming two changes are two launches the guard cannot tell
// apart: it refuses neither.
func TestRouteGuardLeavesABuilderWhenTwoWorktreesNameTwoChanges(t *testing.T) {
	t.Parallel()
	r := newRG(t, "")
	one := filepath.Join(filepath.Dir(r.p), "proj-worktrees", "c1")
	two := filepath.Join(filepath.Dir(r.p), "proj-worktrees", "c2")
	support.Git(t, r.p, "worktree", "add", "-q", "-b", "feat/c1", one)
	support.Git(t, r.p, "worktree", "add", "-q", "-b", "feat/c2", two)
	support.Write(t, one, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n"})
	support.Write(t, two, map[string]string{"openspec/changes/c2/tasks.md": "## Slice 1: b\n\nDelivers: CA-02\n"})
	res := builderLaunch(t, r, "jhon-builder", builderBrief)
	code(t, res, 0, "two worktrees of two changes")
	if res.Stdout != "" || res.Stderr != "" {
		t.Errorf("two changes the guard cannot tell apart pass silently: stdout %q, stderr %q", res.Stdout, res.Stderr)
	}
}

// A3: the session's own checkout has no layout while the change's worktree
// has one. The refusal is the field shape's, so it holds from the checkout
// that carries no openspec/config.yaml too.
func TestRouteGuardRefusesABuilderWhenOnlyTheWorktreeHasTheLayout(t *testing.T) {
	t.Parallel()
	scratch := realTemp(t)
	main := filepath.Join(scratch, "proj")
	support.Write(t, main, map[string]string{"src/app.py": "X = 1\n"})
	support.GitRepo(t, main)
	support.Git(t, main, "add", "-A")
	support.Git(t, main, "commit", "-q", "-m", "base")
	lane := filepath.Join(scratch, "proj-worktrees", "c1")
	support.Git(t, main, "worktree", "add", "-q", "-b", "feat/c1", lane)
	support.Write(t, lane, map[string]string{"openspec/config.yaml": "", "openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n"})
	state := filepath.Join(scratch, "state")
	env := support.Env("HOME=/home/jhon-route-test", "XDG_STATE_HOME="+state, "JHON_ROOT="+support.Root())
	res := hook(t, env, "route-guard", nil, map[string]any{"tool_name": "Agent", "permission_mode": "default",
		"tool_input": map[string]any{"subagent_type": "jhon-builder", "prompt": builderBrief}, "cwd": main})
	code(t, res, 2, "a builder when only the change's worktree has the layout")
	matches(t, res.Stderr, regexp.QuoteMeta("not launched for c1 while Slice 1 is only an outline: write Slice 1's tasks in tasks.md first"), "the refusal names the worktree change's outline slice")
}

// P45 S3, S4: the session sits in the main checkout of a repository whose
// change works in its own worktree (feat/c1) beside detached slice-run
// worktrees (<repo>-worktrees/<change>-<sha>, <change>-worktrees/<change>-<sha>)
// and a worktree on another branch that holds no change. The guard reads no
// worktree with no branch (L5), so what the detached ones hold (another
// change's outline, c1's tasks.md as an earlier or later tree has it) moves
// no decision. Today's decision holds: a refusal while the change's slice is
// only an outline, a pass once it has its tasks.
func TestRouteGuardJudgesABuilderByItsBranchWorktreesOnly(t *testing.T) {
	t.Parallel()
	outline := "## Slice 1: a\n\nDelivers: CA-01\n"
	tasked := "## Slice 1: a\n\nDelivers: CA-01\n\n- [ ] 1.1 a\n"
	for _, c := range []struct {
		name        string
		own, others string
		want        int
	}{
		{"an outline slice in the change's worktree", outline, tasked, 2},
		{"a slice with tasks in the change's worktree", tasked, outline, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRG(t, "")
			scratch := filepath.Dir(r.p)
			sha := strings.TrimSpace(support.Git(t, r.p, "rev-parse", "--short=7", "HEAD"))
			lane := filepath.Join(scratch, "proj-worktrees", "c1")
			support.Git(t, r.p, "worktree", "add", "-q", "-b", "feat/c1", lane)
			support.Write(t, lane, map[string]string{"openspec/changes/c1/tasks.md": c.own})
			// The change's slice runs, detached: c1's tasks.md as another
			// tree has it.
			for _, run := range []string{filepath.Join(scratch, "proj-worktrees", "c1-"+sha), filepath.Join(scratch, "c1-worktrees", "c1-"+sha)} {
				support.Git(t, r.p, "worktree", "add", "-q", "--detach", run, "HEAD")
				support.Write(t, run, map[string]string{"openspec/changes/c1/tasks.md": c.others})
			}
			// Another change's slice run, detached, holding an outline its
			// status would select; and a worktree on a branch holding no change.
			c2 := filepath.Join(scratch, "c2-worktrees", "c2-"+sha)
			support.Git(t, r.p, "worktree", "add", "-q", "--detach", c2, "HEAD")
			support.Write(t, c2, map[string]string{"openspec/changes/c2/tasks.md": outline})
			other := filepath.Join(scratch, "proj-worktrees", "release")
			support.Git(t, r.p, "worktree", "add", "-q", "-b", "release", other)
			res := builderLaunch(t, r, "jhon-builder", builderBrief)
			code(t, res, c.want, c.name)
			if res.Stdout != "" {
				t.Errorf("%s: stdout %q; want nothing", c.name, res.Stdout)
			}
			want := ""
			if c.want == 2 {
				want = "route-guard: a jhon-builder is not launched for c1 while Slice 1 is only an outline: write Slice 1's tasks in tasks.md first (jhon status: next tasks).\n"
			}
			if res.Stderr != want {
				t.Errorf("%s: stderr\n%q\nwant\n%q", c.name, res.Stderr, want)
			}
		})
	}
}

// P45 L4, L5: a worktree whose branch does not name its change (a lane,
// chore/tst-common working test-suite-tidyup-common, which status selects by
// its commits or as the only active change) is read as before: the
// builder for its outline slice is refused.
func TestRouteGuardRefusesABuilderOnALaneWorktreesOutlineSlice(t *testing.T) {
	t.Parallel()
	r := newRG(t, "")
	lane := filepath.Join(filepath.Dir(r.p), "proj-worktrees", "tst-common")
	support.Git(t, r.p, "worktree", "add", "-q", "-b", "chore/tst-common", lane)
	support.Write(t, lane, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n"})
	res := builderLaunch(t, r, "jhon-builder", builderBrief)
	code(t, res, 2, "a builder for a lane worktree's outline slice")
	want := "route-guard: a jhon-builder is not launched for c1 while Slice 1 is only an outline: write Slice 1's tasks in tasks.md first (jhon status: next tasks).\n"
	if res.Stderr != want || res.Stdout != "" {
		t.Errorf("stdout %q, stderr\n%q\nwant\n%q", res.Stdout, res.Stderr, want)
	}
}

// P45 L6, case H: another change's detached slice run is not read (L5), so
// it no longer makes the launch's change one the guard cannot name: the
// builder for c1's outline slice is refused.
func TestRouteGuardRefusesABuilderBesideAnotherChangesDetachedRun(t *testing.T) {
	t.Parallel()
	r := newRG(t, "")
	scratch := filepath.Dir(r.p)
	lane := filepath.Join(scratch, "proj-worktrees", "c1")
	support.Git(t, r.p, "worktree", "add", "-q", "-b", "feat/c1", lane)
	support.Write(t, lane, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n"})
	run := filepath.Join(scratch, "c2-worktrees", "c2-abc")
	support.Git(t, r.p, "worktree", "add", "-q", "--detach", run, "HEAD")
	support.Write(t, run, map[string]string{"openspec/changes/c2/tasks.md": "## Slice 1: b\n\nDelivers: CA-02\n"})
	res := builderLaunch(t, r, "jhon-builder", builderBrief)
	code(t, res, 2, "a builder beside another change's detached run")
	matches(t, res.Stderr, regexp.QuoteMeta("not launched for c1 while Slice 1 is only an outline: write Slice 1's tasks in tasks.md first"), "the refusal names c1's outline slice")
}
