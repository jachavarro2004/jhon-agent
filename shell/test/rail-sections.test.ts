/**
 * The side column (T288, S2 and S3 of the design run; S1-S6; T303): one
 * header style for every section, the CHANGE section's empty state, FILES
 * (the tree's uncommitted files, T303 c), SESSION (T303 e), TODOS beside a
 * change, the folds kept across sessions and the adaptive fold; every row
 * fits the column's 42 cells and its narrowest, 38 (a boxed section), the
 * truncation order tested.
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
import { BOX_PADDING } from "../lib/ui/primitives/index.ts";
import { padded, plainTheme, rowsAt, spread } from "./rows.ts";

const W = PANE_TEXT;
const IN = W - 2;
/** The column's narrowest: a section drawn in its own box (density comfortable, lib/ui/pane.ts paneRows). */
const NARROWEST = PANE_TEXT - BOX_PADDING;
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
		{ type: "message", timestamp: "2026-11-20T10:00:00.000Z", message: { role: "assistant", provider: "anthropic", model: "claude-opus-5-5", usage: usage(100_000, 20_000, 900_000, 1.2), timestamp: 1 } },
		{ type: "message", message: { role: "assistant", provider: "anthropic", model: "claude-opus-5-5", usage: usage(100_000, 14_000, 80_000, 0.3), timestamp: 2 } },
		{ type: "message", message: { role: "assistant", provider: "openai", model: "gpt-6", usage: usage(20_000, 1_000, 0, 0.25), timestamp: 3 } },
		{ type: "message", message: { role: "toolResult", toolCallId: "a", toolName: "bash", isError: false, content: [], timestamp: 4 } },
		{ type: "message", timestamp: "2026-11-20T12:05:00.000Z", message: { role: "toolResult", toolCallId: "b", toolName: "bash", isError: true, content: [], timestamp: 5 } },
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
		files: rowsAt((w, t) => renderChangesSection(TREES, t, w), W),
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
	], "the count once, in the head (T303 b)");
	assert.deepEqual(idle("select-change", ["beta", "alpha"], ["split-billing"]), [
		spread("▾ CHANGE", "2 active", W),
		"  next name one: /jhon:status beta",
		"  ○ 1 umbrella",
	], "the umbrellas, which the head does not count, stay");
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

test("T303 b: the next line keeps the change's name whole: the words before it wrap first, then the name wraps at the column, never cut", () => {
	const idle = (active: string[], width: number, folded = false) => rowsAt((w, t) => renderLddPanel(undefined, t, w, { now: NOW, folded, idle: { next: "select-change", active, umbrellas: [] } }), width);
	// The owner's case: the name did not fit after `next name one: /jhon:status `.
	const name = "aml-tree-shaking-export";
	assert.deepEqual(idle([name, "b"], W), [spread("▾ CHANGE", "2 active", W), "  next name one:", `  /jhon:status ${name}`]);
	assert.deepEqual(idle([name, "b"], NARROWEST), [spread("▾ CHANGE", "2 active", NARROWEST), "  next name one:", `  /jhon:status ${name}`], "at the column's narrowest too");
	// A name longer than the column wraps at it, every character kept.
	const long = "a-change-whose-name-runs-well-past-the-width-of-the-column";
	for (const width of [NARROWEST, W]) {
		const rows = idle([long], width);
		assert.deepEqual(rows.slice(0, 3), [spread("▾ CHANGE", "1 active", width), "  next name one:", "  /jhon:status"], `${width}`);
		assert.equal(rows.slice(3).map((row) => row.slice(2)).join(""), long, `${width}: the name whole across its rows`);
		assert.ok(rows.length >= 5, `${width}: it wraps`);
		for (const row of rows.slice(3, -1)) assert.match(row, /-$/, `${width}: a row of the name ends at a dash: ${row}`);
		for (const row of rows) { assert.ok(visibleWidth(row) <= width, `${width}: ${row}`); assert.doesNotMatch(row, /…/, `${width}: nothing cut`); }
	}
	// Folded: the header and the whole next step, the name still whole.
	assert.deepEqual(idle([name, "b"], W, true), [spread("▸ CHANGE", "2 active", W), "  next name one:", `  /jhon:status ${name}`]);
});

test("FILES (T303 c): the uncommitted files and their lines, the command that opens the view; folded, the summary; all committed, its header; none outside a worktree", () => {
	assert.deepEqual(rowsAt((w, t) => renderChangesSection(TREES, t, w), W), [
		spread("▾ FILES", "3 uncommitted", W),
		`  ${spread("+52 −3", CHANGES_COMMAND, IN)}`,
		`  ${spread("M bars.ts  shell/lib/ui", "+12 −3", IN)}`,
		`  ${spread("? notes.md", "+40", IN)}`,
		`  ${spread("A logo.png", "bin", IN)}`,
	]);
	assert.deepEqual(rowsAt((w, t) => renderChangesSection(TREES, t, w, { folded: true }), W), [spread("▸ FILES", "3 uncommitted", W), `  ${spread("+52 −3", CHANGES_COMMAND, IN)}`]);
	assert.deepEqual(rowsAt((w, t) => renderChangesSection([{ ...TREES[0]!, files: [], added: 0, removed: 0 }], t, w), W), [spread("▾ FILES", "all committed", W)]);
	assert.equal(CHANGES_COMMAND, "/jhon:changes", "the view keeps its name");
	assert.deepEqual(rowsAt((w, t) => renderChangesSection(undefined, t, w), W), []);
	assert.deepEqual(rowsAt((w, t) => renderChangesSection([], t, w), W), []);
	// Two worktrees with changes: each named; past CHANGES_FILE_ROWS, `… N more`.
	const two: TreeChanges[] = [TREES[0]!, { root: "/repo/wt-rates", name: "wt-rates", added: 1, removed: 1, files: [{ path: "a.go", state: "D", added: 0, removed: 1 }, { path: "b.go", state: "R", from: "c.go", added: 1, removed: 0 }] }];
	const rows = rowsAt((w, t) => renderChangesSection(two, t, w), W);
	assert.deepEqual(rows.slice(0, 2), [spread("▾ FILES", "5 uncommitted", W), `  ${spread("+53 −4", CHANGES_COMMAND, IN)}`]);
	assert.deepEqual(rows.slice(2), [padded("  ⎇ acme_app", W), `  ${spread("M bars.ts  shell/lib/ui", "+12 −3", IN)}`, `  ${spread("? notes.md", "+40", IN)}`, padded("  … 3 more", W)]);
	assert.match(rowsAt((w, t) => renderChangesSection(TREES, t, w, { ascii: true }), W)[1]!, /^ {2}\+52 -3 +\/jhon:changes$/, "ASCII: its minus");
});

test("FILES' rows fit the column at every width: a file's folder is cut first, then its name; its lines stay at the right edge", () => {
	const long: TreeChanges[] = [{ root: "/r", name: "r", added: 1200, removed: 340, files: [{ path: "engine/internal/some/deeply/nested/folder/a_file_with_a_long_name.go", state: "M", added: 1200, removed: 340 }] }];
	for (let width = 16; width <= W; width++) {
		const rows = rowsAt((w, t) => renderChangesSection(long, t, w), width);
		for (const row of rows) assert.equal(visibleWidth(row), width, `${width}: ${JSON.stringify(row)}`);
	}
	const at = (width: number) => rowsAt((w, t) => renderChangesSection(long, t, w), width)[2]!;
	assert.equal(at(W), "  M a_file_with_a_long_name.go… +1200 −340", "the folder cut first");
	assert.equal(at(30), "  M a_file_with_a_… +1200 −340", "then the name; the lines stay");
});

const API = { spend: { total: 1.75, subscription: false }, kindOf: () => "API" as const };

test("T303 e: SESSION says the spend with its kind and the session's span, the turns, input and cache reads apart, the cache's hit rate, tools, the sub-agents and a line per model", () => {
	const rows = rowsAt((w, t) => renderSessionSection(statsOf().current(), t, w, API), W);
	assert.deepEqual(rows, [
		spread("▾ SESSION", "3 turns", W),
		`  ${padded("spent $1.75 API over 2h05m", IN)}`,
		`  ${padded("in 220k · out 35k", IN)}`,
		`  ${padded("cache 82% hit · 980k read", IN)}`,
		`  ${padded("tools 2 · 1 failed", IN)}`,
		`  ${spread("agents 3 runs · 126k tok", "$0.400", IN)}`,
		`  ${padded("claude-opus-5-5", IN)}`,
		`  ${spread("  2 turns · 1.2M tok", "$1.50 API", IN)}`,
		`  ${padded("gpt-6", IN)}`,
		`  ${spread("  1 turn · 21k tok", "$0.250 API", IN)}`,
	]);
	// `in` never holds the cache reads: 220k in + 980k read is every input token.
	assert.doesNotMatch(rows.join("\n"), /in 1\.2M/);
	assert.deepEqual(rowsAt((w, t) => renderSessionSection(statsOf().current(), t, w, { ...API, folded: true }), W), [spread("▸ SESSION", "3 turns", W)], "folded: its header alone");
	assert.deepEqual(rowsAt((w, t) => renderSessionSection(createSessionStats().current(), t, w), W), [padded("▾ SESSION", W), `  ${padded("nothing spent yet", IN)}`]);
	// The spend is the one it is given (the footer's); a subscription says so, a model the registry does not know says no kind.
	const sub = rowsAt((w, t) => renderSessionSection(statsOf().current(), t, w, { spend: { total: 1.75, subscription: true }, kindOf: (key) => (key.startsWith("anthropic/") ? "sub" : undefined) }), W);
	assert.equal(sub[1], `  ${padded("spent $1.75 sub over 2h05m", IN)}`);
	assert.equal(sub[7], `  ${spread("  2 turns · 1.2M tok", "$1.50 sub", IN)}`);
	assert.equal(sub[9], `  ${spread("  1 turn · 21k tok", "$0.250", IN)}`, "no kind where the registry gives none");
});

test("T303 e: no made-up figure: no span without two timestamps, no cache row without cache reads or writes, no agents row without runs, no kind without a spend given", () => {
	const stats = createSessionStats();
	stats.sync({ getSessionId: () => "s", getEntries: () => [{ type: "message", message: { role: "assistant", provider: "p", model: "m1", usage: { input: 10, output: 5, cacheRead: 0, cacheWrite: 0, cost: { total: 0.4 } } } }] });
	assert.deepEqual(rowsAt((w, t) => renderSessionSection(stats.current(), t, w), W), [
		spread("▾ SESSION", "1 turn", W),
		`  ${padded("spent $0.400", IN)}`,
		`  ${padded("in 10 · out 5", IN)}`,
		`  ${padded("m1", IN)}`,
		`  ${spread("  1 turn · 15 tok", "$0.400", IN)}`,
	]);
});

test("T303 e: the model work outside the conversation (summaries, cache warming) has its own row, apart from the spend", () => {
	const stats = createSessionStats();
	stats.sync({ getSessionId: () => "s", getEntries: () => [
		{ type: "message", message: { role: "assistant", provider: "p", model: "m1", usage: { input: 10, output: 5, cacheRead: 0, cacheWrite: 0, cost: { total: 0.4 } } } },
		{ type: "compaction", usage: { input: 30_000, output: 2_000, cacheRead: 0, cacheWrite: 0, cost: { total: 0.05 } } },
	] });
	const rows = rowsAt((w, t) => renderSessionSection(stats.current(), t, w), W);
	assert.ok(rows.includes(`  ${spread("other calls 1 · 32k tok", "$0.050", IN)}`), rows.join("\n"));
	assert.equal(rows[1], `  ${padded("spent $0.400", IN)}`, "the spend is the conversation's, the footer's figure");
	assert.equal(rows[2], `  ${padded("in 10 · out 5", IN)}`);
});

test("T303 e: SESSION keeps to three models, the dearest first, and says +N more with their cost; it never grows with the models", () => {
	const stats = createSessionStats();
	const entry = (model: string, cost: number) => ({ type: "message", message: { role: "assistant", provider: "p", model, usage: { input: 1, output: 1, cacheRead: 0, cacheWrite: 0, cost: { total: cost } } } });
	stats.sync({ getSessionId: () => "s", getEntries: () => [entry("m1", 0.1), entry("m2", 0.4), entry("m3", 0.2), entry("m4", 0.05), entry("m5", 0.01)] });
	const rows = rowsAt((w, t) => renderSessionSection(stats.current(), t, w), W).map((row) => row.trim().replace(/ +/g, " "));
	assert.deepEqual(rows.slice(3), ["m2", "1 turn · 2 tok $0.400", "m3", "1 turn · 2 tok $0.200", "m1", "1 turn · 2 tok $0.100", "+2 more models $0.060"]);
	const many = createSessionStats();
	many.sync({ getSessionId: () => "s", getEntries: () => Array.from({ length: 40 }, (_, i) => entry(`m${i}`, 0.01 * (i + 1))) });
	assert.equal(rowsAt((w, t) => renderSessionSection(many.current(), t, w), W).length, rows.length, "forty models: as many rows as five");
});

test("T303 e: at the column's narrowest (a boxed section, 38 cells) the owner's session is said whole; every row is the width down to 16 cells", () => {
	const stats = createSessionStats();
	const u = (input: number, output: number, cacheRead: number, cost: number) => ({ input, output, cacheRead, cacheWrite: 0, cost: { total: cost } });
	const entries: unknown[] = [];
	for (let i = 0; i < 688; i++) entries.push({ type: "message", timestamp: i === 0 ? "2026-11-21T00:00:00.000Z" : undefined, message: { role: "assistant", provider: "anthropic", model: "claude-fable-5-2", usage: u(8_000, 400, 540_000, 0.2725) } });
	for (let i = 0; i < 1185; i++) entries.push({ type: "message", message: { role: "assistant", provider: "anthropic", model: "claude-opus-5-5", usage: u(10_000, 600, 443_000, 0.14873) } });
	for (let i = 0; i < 1954; i++) entries.push({ type: "message", timestamp: i === 1953 ? "2026-11-30T10:22:00.000Z" : undefined, message: { role: "toolResult", isError: i < 51 } });
	stats.sync({ getSessionId: () => "s", getEntries: () => entries });
	stats.subagents({ tasks: Array.from({ length: 79 }, (_, i) => ({ id: `a${i}`, kind: "agent", tokens: 24_329_000, cost: 7.93 })) });
	const spend = { total: 363.71, subscription: true };
	const rows = rowsAt((w, t) => renderSessionSection(stats.current(), t, w, { spend, kindOf: () => "sub" }), NARROWEST);
	assert.deepEqual(rows.map((row) => row.trim().replace(/ +/g, " ")), [
		"▾ SESSION 1873 turns",
		"spent $363.71 sub over 226h22m",
		"in 17M · out 986k",
		"cache 98% hit · 896M read",
		"tools 1954 · 51 failed",
		"agents 79 runs · 1922M tok $626.47",
		"claude-fable-5-2",
		"688 turns · 377M tok $187.48 sub",
		"claude-opus-5-5",
		"1185 turns · 538M tok $176.25 sub",
	]);
	for (const row of rows) { assert.equal(visibleWidth(row), NARROWEST, row); assert.doesNotMatch(row, /…/, `nothing cut at the narrowest: ${row}`); }
	for (let width = 16; width <= W; width++) for (const row of rowsAt((w, t) => renderSessionSection(statsOf().current(), t, w, API), width)) assert.equal(visibleWidth(row), width, `${width}: ${JSON.stringify(row)}`);
	const at = (width: number) => rowsAt((w, t) => renderSessionSection(statsOf().current(), t, w, API), width);
	assert.equal(at(18)[2]!.trim(), "in 220k", "out goes first");
	assert.equal(at(18)[4]!.trim(), "tools 2", "the failures go before the calls");
	assert.match(at(22)[7]!, /^ {4}2 turns +\$1\.50 API$/, "a model's facts give way from the last, its cost kept");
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
