/**
 * The side column (T288, S2 and S3 of the design run; S1-S6): one header
 * style for every section, the CHANGE section's empty state, CHANGES,
 * SESSION, TODOS beside a change, the folds kept across sessions and the
 * adaptive fold; every row fits the column's 42 cells, the truncation order
 * tested.
 *
 *   cd shell && node --experimental-strip-types --test test/rail-sections.test.ts
 */
import "./isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { visibleWidth } from "@earendil-works/pi-tui";
import { renderAgentsSection, renderJobsSection, renderLddPanel, type RunningJobDisplay } from "../lib/ui/panel.ts";
import { renderChangesSection, renderSessionSection, CHANGES_COMMAND } from "../lib/ui/rail-sections.ts";
import { renderTodoPane } from "../lib/ui/todo-section.ts";
import { createFoldStore, foldFile, sectionFold } from "../lib/ui/fold-store.ts";
import { createSessionStats } from "../lib/ui/session-stats.ts";
import type { TreeChanges } from "../lib/ui/changes-data.ts";
import type { LddStatus } from "../lib/ui/ldd-status.ts";
import { PANE_TEXT } from "../lib/ui/pane.ts";
import { padded, plainTheme, rowsAt, spread } from "./rows.ts";

const W = PANE_TEXT;
const IN = W - 2;
const NOW = Date.parse("2026-11-20T12:00:00Z");

const LDD: LddStatus = { change: "add-invoice-export", slices: ["done", "current"], detail: [{ name: "Slice 1: a", total: 1, completed: 1 }, { name: "Slice 2: b", total: 2, completed: 0 }], next: "apply", route: "standard" };
const TREES: TreeChanges[] = [{
	root: "/repo/acme_app", name: "acme_app", added: 52, removed: 3,
	files: [
		{ path: "shell/lib/ui/bars.ts", state: "M", added: 12, removed: 3 },
		{ path: "notes.md", state: "?", added: 40, removed: 0 },
		{ path: "logo.png", state: "A", added: 0, removed: 0, binary: true },
	],
}];

function statsOf(): ReturnType<typeof createSessionStats> {
	const clock = { now: 0 };
	const stats = createSessionStats({ now: () => clock.now });
	const usage = (input: number, output: number, cacheRead: number, cost: number) => ({ input, output, cacheRead, cacheWrite: 0, totalTokens: 0, cost: { total: cost } });
	const entries = [
		{ type: "message", message: { role: "assistant", provider: "anthropic", model: "claude-opus-5-5", usage: usage(100_000, 20_000, 900_000, 1.2), timestamp: 1 } },
		{ type: "message", message: { role: "assistant", provider: "anthropic", model: "claude-opus-5-5", usage: usage(100_000, 14_000, 80_000, 0.3), timestamp: 2 } },
		{ type: "message", message: { role: "assistant", provider: "openai", model: "gpt-6", usage: usage(20_000, 1_000, 0, 0.25), timestamp: 3 } },
		{ type: "message", message: { role: "toolResult", toolCallId: "a", toolName: "bash", isError: false, content: [], timestamp: 4 } },
		{ type: "message", message: { role: "toolResult", toolCallId: "b", toolName: "bash", isError: true, content: [], timestamp: 5 } },
	];
	stats.sync({ getSessionId: () => "s", getEntries: () => entries });
	stats.agentStart();
	clock.now = 14 * 60_000;
	stats.agentEnd();
	stats.subagents({ tasks: [{ id: "agent-1", kind: "agent", tokens: 120_000, cost: 0.4 }, { id: "agent-2", kind: "agent", tokens: 5_000 }, { id: "agent-3", kind: "agent", tokens: 1_000 }], finished: [] });
	return stats;
}

test("one header style for every section: the fold glyph, the name in capitals, the count at the right edge; the rows two cells in", () => {
	const jobs: RunningJobDisplay[] = [{ id: "j", kind: "command", label: "npm test", startedAt: NOW - 5_000 }, { id: "a", kind: "agent", label: "jhon-scout: map", startedAt: NOW - 5_000 }];
	const sections: Record<string, string[]> = {
		change: rowsAt((w, t) => renderLddPanel(LDD, t, w, { now: NOW }), W),
		todos: rowsAt((w, t) => renderTodoPane({ tasks: [{ id: 1, title: "read", status: "in_progress" }], nextId: 2, updatedTurn: 0 }, t as never, w, { collapsed: false, top: 0, staleTurns: 0, height: 10 }).rows, W),
		changes: rowsAt((w, t) => renderChangesSection(TREES, t, w), W),
		agents: rowsAt((w, t) => renderAgentsSection(jobs, t, w, { now: NOW }), W),
		jobs: rowsAt((w, t) => renderJobsSection(jobs, t, w, { now: NOW }), W),
		session: rowsAt((w, t) => renderSessionSection(statsOf().current(), t, w), W),
	};
	for (const [name, rows] of Object.entries(sections)) {
		assert.match(rows[0]!, new RegExp(`^▾ ${name.toUpperCase()}( +\\S.*)?$`), `${name}: ${rows[0]}`);
		assert.equal(visibleWidth(rows[0]!), W, `${name}: the header spans the column`);
		for (const row of rows.slice(1)) {
			assert.ok(row === "" || row.startsWith("  "), `${name}: a row two cells in: ${JSON.stringify(row)}`);
			assert.ok(visibleWidth(row) <= W, `${name}: ${row}`);
		}
	}
});

test("CHANGE with no change says the next useful step: the change to name among the active ones, or how to start one; the others folded to a count", () => {
	const idle = (next: string | undefined, active: string[], umbrellas: string[] = [], folded = false) => rowsAt((w, t) => renderLddPanel(undefined, t, w, { now: NOW, folded, idle: { ...(next ? { next } : {}), active, umbrellas } }), W);
	assert.deepEqual(idle("select-change", ["beta", "alpha"]), [
		spread("▾ CHANGE", "2 active", W),
		"  next name one: /jhon:status beta",
		"  ○ 2 active changes",
	]);
	assert.deepEqual(idle("start-change", [], ["split-billing"]), [
		spread("▾ CHANGE", "none", W),
		"  No change on this branch",
		"  next start one: git switch -c <name>",
		"  then jhon executions run (RED, GREEN)",
		"  ○ 1 umbrella",
	]);
	assert.deepEqual(idle("start-change", [], [], true), [spread("▸ CHANGE", "none", W), "  No change on this branch"], "folded: its first row");
	assert.deepEqual(rowsAt((w, t) => renderLddPanel(undefined, t, w, { now: NOW }), W), ["No active LDD change"], "no reading yet: the one dim line, as before");
	for (const rows of [idle("select-change", ["a-change-whose-name-runs-past-the-column-width"]), idle(undefined, [])]) for (const row of rows) assert.ok(visibleWidth(row) <= W, row);
});

test("CHANGES: the files and their lines, the command that opens the view; folded, the summary; clean, its header; none outside a worktree", () => {
	assert.deepEqual(rowsAt((w, t) => renderChangesSection(TREES, t, w), W), [
		spread("▾ CHANGES", "3 files", W),
		`  ${spread("+52 −3", CHANGES_COMMAND, IN)}`,
		`  ${spread("M bars.ts  shell/lib/ui", "+12 −3", IN)}`,
		`  ${spread("? notes.md", "+40", IN)}`,
		`  ${spread("A logo.png", "bin", IN)}`,
	]);
	assert.deepEqual(rowsAt((w, t) => renderChangesSection(TREES, t, w, { folded: true }), W), [spread("▸ CHANGES", "3 files", W), `  ${spread("+52 −3", CHANGES_COMMAND, IN)}`]);
	assert.deepEqual(rowsAt((w, t) => renderChangesSection([{ ...TREES[0]!, files: [], added: 0, removed: 0 }], t, w), W), [spread("▾ CHANGES", "clean", W)]);
	assert.deepEqual(rowsAt((w, t) => renderChangesSection(undefined, t, w), W), []);
	assert.deepEqual(rowsAt((w, t) => renderChangesSection([], t, w), W), []);
	// Two worktrees with changes: each named; past CHANGES_FILE_ROWS, `… N more`.
	const two: TreeChanges[] = [TREES[0]!, { root: "/repo/wt-rates", name: "wt-rates", added: 1, removed: 1, files: [{ path: "a.go", state: "D", added: 0, removed: 1 }, { path: "b.go", state: "R", from: "c.go", added: 1, removed: 0 }] }];
	const rows = rowsAt((w, t) => renderChangesSection(two, t, w), W);
	assert.deepEqual(rows.slice(0, 2), [spread("▾ CHANGES", "5 files", W), `  ${spread("+53 −4", CHANGES_COMMAND, IN)}`]);
	assert.deepEqual(rows.slice(2), [padded("  ⎇ acme_app", W), `  ${spread("M bars.ts  shell/lib/ui", "+12 −3", IN)}`, `  ${spread("? notes.md", "+40", IN)}`, padded("  … 3 more", W)]);
	assert.match(rowsAt((w, t) => renderChangesSection(TREES, t, w, { ascii: true }), W)[1]!, /^ {2}\+52 -3 +\/jhon:changes$/, "ASCII: its minus");
});

test("CHANGES' rows fit the column at every width: a file's folder is cut first, then its name; its lines stay at the right edge", () => {
	const long: TreeChanges[] = [{ root: "/r", name: "r", added: 1200, removed: 340, files: [{ path: "engine/internal/some/deeply/nested/folder/a_file_with_a_long_name.go", state: "M", added: 1200, removed: 340 }] }];
	for (let width = 16; width <= W; width++) {
		const rows = rowsAt((w, t) => renderChangesSection(long, t, w), width);
		for (const row of rows) assert.equal(visibleWidth(row), width, `${width}: ${JSON.stringify(row)}`);
	}
	const at = (width: number) => rowsAt((w, t) => renderChangesSection(long, t, w), width)[2]!;
	assert.equal(at(W), "  M a_file_with_a_long_name.go… +1200 −340", "the folder cut first");
	assert.equal(at(30), "  M a_file_with_a_… +1200 −340", "then the name; the lines stay");
});

test("SESSION: turns, answers, active time, tokens in and out, the cache, tool calls and failures, cost per model and of the sub-agents; nothing the footer says", () => {
	const rows = rowsAt((w, t) => renderSessionSection(statsOf().current(), t, w), W);
	assert.deepEqual(rows, [
		spread("▾ SESSION", "14m00s active", W),
		`  ${padded("3 turns · 1 answer", IN)}`,
		`  ${padded("in 1.2M · out 35k", IN)}`,
		`  ${padded("cache 82% · read 980k", IN)}`,
		`  ${padded("tools 2 · 1 failed", IN)}`,
		`  ${spread("claude-opus-5-5", "$1.50", IN)}`,
		`  ${spread("gpt-6", "$0.250", IN)}`,
		`  ${spread("sub-agents 3 · 126k", "$0.400", IN)}`,
	]);
	assert.doesNotMatch(rows.join("\n"), /\$2\.15|ctx|%\s*│/, "no total, no context: the footer's");
	assert.deepEqual(rowsAt((w, t) => renderSessionSection(statsOf().current(), t, w, { folded: true }), W), [spread("▸ SESSION", "14m00s active", W)], "folded: its header alone");
	assert.deepEqual(rowsAt((w, t) => renderSessionSection(createSessionStats().current(), t, w), W), [padded("▾ SESSION", W), `  ${padded("nothing spent yet", IN)}`]);
});

test("SESSION keeps to three rows of cost: the dearest models, the rest summed, the sub-agents last", () => {
	const stats = createSessionStats();
	const entry = (model: string, cost: number) => ({ type: "message", message: { role: "assistant", provider: "p", model, usage: { input: 1, output: 1, cacheRead: 0, cacheWrite: 0, cost: { total: cost } } } });
	stats.sync({ getSessionId: () => "s", getEntries: () => [entry("m1", 0.1), entry("m2", 0.4), entry("m3", 0.2), entry("m4", 0.05)] });
	const costs = (s: typeof stats) => rowsAt((w, t) => renderSessionSection(s.current(), t, w), W).filter((row) => /\$/.test(row)).map((row) => row.trim().replace(/ +/g, " "));
	assert.deepEqual(costs(stats), ["m2 $0.400", "m3 $0.200", "2 more models $0.150"]);
	stats.subagents({ tasks: [{ id: "x", kind: "agent", tokens: 10, cost: 0.01 }] });
	assert.deepEqual(costs(stats), ["m2 $0.400", "3 more models $0.350", "sub-agents 1 · 10 $0.010"]);
});

test("SESSION's facts give way from the last, its costs stay at the right edge; every row is the column's width down to 16 cells", () => {
	const stats = statsOf().current();
	const at = (width: number) => rowsAt((w, t) => renderSessionSection(stats, t, w), width);
	for (let width = 16; width <= W; width++) for (const row of at(width)) assert.equal(visibleWidth(row), width, `${width}: ${JSON.stringify(row)}`);
	assert.equal(at(24)[2]!.trim(), "in 1.2M · out 35k");
	assert.equal(at(18)[2]!.trim(), "in 1.2M", "out goes first");
	assert.equal(at(18)[4]!.trim(), "tools 2", "the failures go before the calls");
	assert.match(at(20)[5]!, /^ {2}claude-opus… +\$1\.50$/, "a model's name is cut, its cost kept");
});

test("the folds are the owner's and kept across sessions, in $XDG_STATE_HOME/jhon-shell/folds.json; a section folds itself while auto holds, never unfolding the owner's fold", () => {
	assert.equal(foldFile({ XDG_STATE_HOME: "/state", HOME: "/home/o" }), "/state/jhon-shell/folds.json");
	assert.equal(foldFile({ XDG_STATE_HOME: "relative", HOME: "/home/o" }), "/home/o/.local/state/jhon-shell/folds.json");
	const dir = mkdtempSync(join(tmpdir(), "jhon-folds-"));
	const file = join(dir, "jhon-shell", "folds.json");
	const first = createFoldStore(file);
	const session = sectionFold("session", () => false, () => first);
	assert.equal(session.folded(), false);
	session.toggle();
	assert.equal(session.folded(), true);
	assert.deepEqual(JSON.parse(readFileSync(file, "utf8")), { folded: ["session"] }, "written when the owner folds");
	const next = createFoldStore(file);
	assert.equal(next.folded("session"), true, "the next session reads it");
	// The adaptive fold: while live it folds itself; the owner's fold is never undone by it.
	let live = true;
	const store = createFoldStore(join(dir, "other.json"));
	const adaptive = sectionFold("session", () => live, () => store);
	assert.equal(adaptive.folded(), true, "live: folded by itself");
	live = false;
	assert.equal(adaptive.folded(), false, "nothing live: open");
	live = true;
	adaptive.toggle();
	assert.equal(adaptive.folded(), false, "the owner opened it while live: it stays open");
	adaptive.toggle();
	live = false;
	assert.equal(adaptive.folded(), true, "the owner folded it: nothing unfolds it");
	assert.equal(store.folded("session"), true);
	// A file that is not ours to read is no folds, and one write fixes it.
	writeFileSync(join(dir, "bad.json"), "{nope");
	const bad = createFoldStore(join(dir, "bad.json"));
	assert.equal(bad.folded("changes"), false);
	bad.set("changes", true);
	assert.deepEqual(JSON.parse(readFileSync(join(dir, "bad.json"), "utf8")), { folded: ["changes"] });
	// One read per process, however many sections ask.
	let reads = 0;
	const counted = createFoldStore("/nowhere", { read: () => { reads++; return '{"folded":["ldd"]}'; }, write: () => {} });
	for (let i = 0; i < 50; i++) for (const key of ["ldd", "todo", "changes", "agents", "jobs", "session"]) counted.folded(key);
	assert.equal(reads, 1);
});

// ---------------------------------------------------------------- the confirmation round's corrections (L10)

test("A10: with one model and no sub-agents SESSION draws no cost row: the footer has the total", () => {
	const stats = createSessionStats();
	stats.sync({ getSessionId: () => "s", getEntries: () => [{ type: "message", message: { role: "assistant", provider: "p", model: "m1", usage: { input: 10, output: 5, cacheRead: 0, cacheWrite: 0, cost: { total: 0.4 } } } }] });
	const rows = rowsAt((w, t) => renderSessionSection(stats.current(), t, w), W);
	assert.equal(rows.filter((row) => /\$/.test(row)).length, 0, rows.join("\n"));
	stats.subagents({ tasks: [{ id: "a", kind: "agent", tokens: 10, cost: 0.1 }] });
	const costs = rowsAt((w, t) => renderSessionSection(stats.current(), t, w), W).filter((row) => /\$/.test(row)).map((row) => row.trim().replace(/ +/g, " "));
	assert.deepEqual(costs, ["m1 $0.400", "sub-agents 1 · 10 $0.100"], "beside the sub-agents the model's row says what was the session's own");
});

test("A3: a file counted by its first 1 MiB wears a mark, the totals too; one not counted yet shows no count", () => {
	const trees: TreeChanges[] = [{ root: "/r", name: "r", added: 10_382, removed: 0, files: [
		{ path: "big.log", state: "?", added: 10_382, removed: 0, partial: true },
		{ path: "later.txt", state: "?", added: 0, removed: 0, uncounted: true },
	] }];
	const rows = rowsAt((w, t) => renderChangesSection(trees, t, w), W);
	assert.equal(rows[1], `  ${spread("+10382…", CHANGES_COMMAND, IN)}`);
	assert.equal(rows[2], `  ${spread("? big.log", "+10382…", IN)}`);
	assert.equal(rows[3], `  ${padded("? later.txt", IN)}`);
});

test("A7: in a folder that is no git repository CHANGE's empty state says a change starts as its folder, never git switch -c", () => {
	const rows = rowsAt((w, t) => renderLddPanel(undefined, t, w, { now: NOW, idle: { next: "start-change", active: [], umbrellas: [], git: false } }), W);
	assert.deepEqual(rows, [
		spread("▾ CHANGE", "none", W),
		"  No git repository here",
		"  next start one: a folder with tasks.md",
		"  git init only with your consent",
	]);
	assert.doesNotMatch(rows.join("\n"), /git switch/);
});

test("A6: a folds file over 64 KiB is not read: no folds, and the next fold writes a small one", () => {
	const dir = mkdtempSync(join(tmpdir(), "jhon-folds-big-"));
	const file = join(dir, "folds.json");
	writeFileSync(file, JSON.stringify({ folded: ["session", ...Array.from({ length: 20_000 }, (_, i) => `x${i}`)] }));
	const store = createFoldStore(file);
	assert.equal(store.folded("session"), false, "over 64 KiB: ignored");
	store.set("changes", true);
	assert.deepEqual(JSON.parse(readFileSync(file, "utf8")), { folded: ["changes"] });
	let reads = 0;
	const io = createFoldStore("/x", { read: () => { reads++; return `{"folded":["ldd"]}${" ".repeat(70 * 1024)}`; }, write: () => {} });
	assert.equal(io.folded("ldd"), false, "a reader that hands back more than 64 KiB: ignored too");
	assert.equal(reads, 1);
});
