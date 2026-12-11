package render

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T31 (D, L252, L254, L258, L311): the LDD prose states the proportional,
// binding record the engine applies (ldd.Needs, Route.String): start with
// `jhon status --brief`, and `jhon status` and `jhon risk` on a change not
// small (T277 C1), the needed record and the RED test before
// the first behaviour-changing edit, tasks.md and a spec delta only when
// needed, no folder for a small change, archive only with a record.
func TestLDDProseIsProportionalAndBinding(t *testing.T) {
	read := func(p string) string { return flat(support.Read(t, treePath(repoRoot, p))) }
	wants := map[string][]string{
		"contracts/ldd.md": {
			"Where the session says LDD is active, every change starts the same way",
			"Run `jhon status --brief` in its tree, and `jhon status` and `jhon risk` on a change not small.",
			"before its first behaviour-changing edit",
			"run it through `jhon executions run <change> --affected <base>` while it fails (RED)",
			"over about 400 lines of code",
			"Create it yourself, without being asked, when you see several rules or cases to cover or a design decision on the way.",
			"A spec delta only when a main spec under `openspec/specs/` changes or is added.",
			"only when the route asks for one",
			"A small change has no folder: the branch names it",
			"nothing to archive",
			"Archive only a change with a folder and its RED before GREEN on record",
			// T127 (L837): every slice outlined from the first plan, only the current one tasked.
			"A tasks.md, if any, outlines every slice first, `## Slice <n>: <name>` and `Delivers: <acceptance criteria or observable value>`",
			"Only the current slice holds tasks, written after the one before is delivered; evidence revises the outline.",
			"tasks outside a `## Slice <n>:` section, in a later slice than the current one (an outline is expected), or past 12 in a slice",
		},
		"contracts/tdd.md": {
			"TDD always.",
			"through `jhon executions run <change> --affected <base>` while it fails (RED), unit runs (`--affected`) between",
		},
		"orchestrator.md": {
			"run `jhon status --brief` in its tree, and `jhon status` and `jhon risk` on a change not small",
			"before the first behaviour-changing edit",
			"`jhon executions run <change> --affected <base>` while it fails (RED)",
			"Unit runs between (`contracts/tdd.md`)",
			// T146 FA3 (L1217): the delivery rules are read on demand.
			"read `contracts/delivery.md`",
			// T64: the session says whether LDD is active; a record LDD cannot keep never stops the work.
			"**Where the session says LDD is active, these bind.**",
			"When LDD's tools cannot record a run, still do the task test-first (RED, then GREEN) with the project's own test command and say the record is missing; never stop with the work undone.",
		},
		"contracts/delivery.md": {
			"Create tasks.md yourself when you see several rules or cases to cover or a design decision on the way.",
			"built in slices outlined first, each tasked after the last is delivered",
		},
		"skills/ldd/references/init.md": {
			"Use the project's layout: `openspec/` when it exists, else `ldd/`.",
			"when `jhon init` reports only `.`, with no marker",
			"and the config has no override for it, run the command its tests use (`python3 -m unittest`) once; when it runs, write it as `test_command_override` for `\".\"`",
		},
		"skills/ldd/SKILL.md": {"what a change needs is in `contracts/ldd.md`, \"The record\""},
		"skills/ldd/references/tasks.md": {"Write tasks.md only when the change needs one", "Create it yourself when you see several rules or cases to cover or a design decision on the way.",
			// T126 (L797): a slice that crosses layers lists its passes.
			"A slice that crosses layers lists its passes as its tasks, one layer each", "each naming its files and its one commit; tick each",
			// T127 (L837): the outline of later slices.
			"Then outline every slice, `## Slice <n>: <name>`",
			"Only the current slice gets tasks, written once the one before is delivered; revise the outline when evidence says so.",
			"Tasks in a later slice, over 12 in a slice, or a slice without `Delivers:` get a note in `jhon status`.",
			"## Slice 2: {name} Delivers: {CA-03} ```"},
		"skills/ldd/references/apply.md": {"`jhon executions run {change-name} --affected <base-ref>` while it fails (RED)"},
		"skills/ldd/references/archive.md": {"Archive only a change with a folder and its RED before GREEN on record",
			// P43 (S2): the agent delivers the archive itself, by a slice's path.
			"run `jhon deliver check {change-name} --action merge` on its own line", "then `gh pr merge <n> --match-head-commit <the head it printed>`",
			// P43 (L5 A3): a check that stays not ready is the owner's to hear.
			"When the check stays not ready (for example, the change has no RED before GREEN on record), report its reasons to the owner and do not merge."},
		"agents/jhon-builder.md": {"`jhon executions run <change> --affected <base>` while it fails (RED)"},
		// T76: jhon-scout reports the standing decisions on what it covers.
		"agents/jhon-scout.md": {"for prior decisions on each entity you cover, and report each by id"},
	}
	// Each sentence that made every change carry tasks.md, a spec, a
	// proposal, or an archive.
	stale := []string{
		"one-line tasks.md", "one-line `tasks.md`", "Specs and tasks first", "tasks.md is the record",
		"intent opens `tasks.md`", "A preference about outcomes, never a gate",
		"Each change of value leaves its why, its slices, and its tasks",
		"can be the whole record", "Archive runs once, after the last slice is merged.",
		// T127 (L837): slices are outlined from the first plan.
		"there is no upfront plan", "never upfront", "Plan the next slice after this one is delivered",
		"each planned after the last is delivered", "names the first slice", "Tasks planned ahead",
		// T145b (L1203 N2): RED and GREEN follow the inner loop of docs/ldd.md, "Test runs".
		"`jhon executions run <change>` while it fails", "`jhon executions run {change-name}` while it fails",
		"focused commands stay for iterating",
		// P43 (S2): the archive's merge is no longer the owner's.
		"how it is delivered is the owner's call", "how its commit is delivered is the owner's call",
	}
	for file, phrases := range wants {
		body := read(file)
		for _, p := range phrases {
			if !strings.Contains(body, p) {
				t.Errorf("%s does not say %q", file, p)
			}
		}
	}
	for _, file := range []string{"contracts/ldd.md", "contracts/tdd.md", "contracts/routing.md", "orchestrator.md",
		"skills/ldd/SKILL.md", "skills/ldd/references/tasks.md", "skills/ldd/references/apply.md",
		"skills/ldd/references/archive.md", "skills/ldd/references/propose.md", "agents/jhon-builder.md"} {
		body := read(file)
		for _, s := range stale {
			if strings.Contains(body, s) {
				t.Errorf("%s still says %q", file, s)
			}
		}
	}
	// One table (T154): delivery.md's tier table; ldd.md points to it.
	if ldd := read("contracts/ldd.md"); strings.Contains(ldd, "| Route |") || !strings.Contains(ldd, "is the one table, `contracts/delivery.md`'s") {
		t.Error("contracts/ldd.md keeps its own route table instead of pointing to delivery.md's")
	}
}

// T146g G3 (L1273, L1274): a small change keeps no tasks.md, archive, light
// verify or todo list, and every text that would ask for one exempts it in
// the same words: the orchestrator, the light-verify rule, and pi's todo
// tool text, which asked for a list at "any change to code". G2: the
// orchestrator and the delivery contract order a delivery GREEN run, commit,
// `jhon deliver check`, never a run after the commit.
const smallKeepsNo = "small change (`jhon status` says so) keeps no tasks.md, archive, light verify or todo list"

func TestSmallChangeExemptInTheSameWords(t *testing.T) {
	t.Parallel()
	read := func(rel string) string { return flat(support.Read(t, filepath.Join(repoRoot, rel))) }
	light := read("prose/contracts/ldd.md")
	light = light[strings.Index(light, "### Light verify"):]
	light = light[:strings.Index(light, "## Delivery")]
	for name, text := range map[string]string{
		"prose/orchestrator.md":         read("prose/orchestrator.md"),
		"contracts/ldd.md Light verify": light,
		"shell/lib/workflow/todo.ts":    read("shell/lib/workflow/todo.ts"),
	} {
		if !strings.Contains(strings.ToLower(text), strings.ToLower(smallKeepsNo)) {
			t.Errorf("%s does not exempt a small change in the shared words %q", name, smallKeepsNo)
		}
	}
	if s := read("shell/lib/workflow/todo.ts"); strings.Contains(s, "any change to code") {
		t.Error("pi's todo text still asks for a list at any change to code")
	}
}

func TestDeliveryOrderIsRunCommitCheck(t *testing.T) {
	t.Parallel()
	order := "after the GREEN run, commit the tree it tested, then `jhon deliver check"
	// T156 (L1394): the orchestrator no longer repeats delivery.md's order; it
	// reads `contracts/delivery.md` before delivering.
	for _, rel := range []string{"prose/orchestrator.md", "prose/contracts/delivery.md"} {
		s := flat(support.Read(t, filepath.Join(repoRoot, rel)))
		if rel == "prose/contracts/delivery.md" && !strings.Contains(s, order) {
			t.Errorf("%s does not order a delivery %q", rel, order)
		}
		if strings.Contains(s, "on the clean tree at HEAD") {
			t.Errorf("%s still asks for a run after the commit", rel)
		}
	}
}
