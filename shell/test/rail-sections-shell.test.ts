/**
 * The side column through extensions/ui.ts (T288, S5, S6; T303): the CHANGE
 * section's empty state from status's idle answer, FILES from the feed at
 * events (never a git read per frame), SESSION from the stats model, folding
 * itself while a change is live, and a fold the owner makes kept for the
 * next session; the footer's cost and SESSION's spend one figure, the
 * footer's edited files beside FILES' uncommitted ones, the footer after a
 * compaction.
 *
 *   cd shell && node --experimental-strip-types --test test/rail-sections-shell.test.ts
 */
import "./isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import type { TUI } from "@earendil-works/pi-tui";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import jhonShellUi, { type ShellDeps } from "../extensions/ui.ts";
import { paneState, type PanePart } from "../lib/ui/pane.ts";
import { stripAnsi } from "../lib/ui/primitives/index.ts";
import type { LddStatus } from "../lib/ui/ldd-status.ts";
import { CHANGES_DEBOUNCE_MS, type TreeChanges } from "../lib/ui/changes-data.ts";
import { SESSION_CHANGE_ENTRY } from "../lib/ui/session-changes.ts";
import { plainTheme } from "./rows.ts";
import { useMemorySettings } from "./fake-jhon-settings.ts";

const TREES: TreeChanges[] = [{ root: "/repo", name: "repo", added: 3, removed: 1, files: [{ path: "a.ts", state: "M", added: 3, removed: 1 }] }];
const CHANGE: LddStatus = { change: "add-export", slices: ["current"], detail: [{ name: "Slice 1: a", total: 1, completed: 0 }], next: "apply" };

/** The UI extension on a stand-in pi, its footer drawn into a terminal of its own; `timers` fires the feed's. */
async function column(deps: Partial<ShellDeps>, session: { entries?: unknown[]; registry?: Record<string, unknown>; context?: unknown; trees?: TreeChanges[] } = {}) {
	const handlers = new Map<string, Array<(event: unknown, ctx: ExtensionContext) => unknown>>();
	const pi = {
		on(event: string, handler: never) { handlers.set(event, [...(handlers.get(event) ?? []), handler]); },
		appendEntry() {}, registerTool() {}, registerMessageRenderer() {}, sendMessage() {}, registerCommand() {}, registerShortcut() {},
		events: { on() { return () => {}; }, emit() {} },
		getThinkingLevel: () => "high",
	} as unknown as ExtensionAPI;
	const timers: Array<{ fn: () => void; ms: number; live: boolean }> = [];
	let reads = 0;
	jhonShellUi(pi, { JHON_SHELL: "1" }, {
		now: () => 1_000, rootExists: () => true, resolveWorktree: () => ({ root: "/repo", commonDir: "/repo/.git" }),
		lddStatus: async () => undefined,
		changes: { read: async () => { reads++; return session.trees ?? TREES; }, setTimeout: (fn, ms) => { const timer = { fn, ms, live: true }; timers.push(timer); return timer; }, clearTimeout: (timer) => { (timer as { live: boolean }).live = false; } },
		...deps,
	});
	let footer: ((tui: unknown, theme: unknown, data: unknown) => { render(width: number): string[]; dispose(): void }) | undefined;
	const ctx = {
		hasUI: true, mode: "tui", cwd: "/repo",
		model: { id: "opus-5-5", provider: "anthropic", reasoning: true, contextWindow: 200_000 },
		hasPendingMessages: () => false, isIdle: () => true, abort() {},
		sessionManager: { getCwd: () => "/repo", getEntries: () => session.entries ?? [], getEntryCount: () => (session.entries ?? []).length, getBranch: () => [], getSessionId: () => "rail-session" },
		modelRegistry: { isUsingOAuth: () => false, getApiKeyForProvider: async () => undefined, getAll: () => [], ...session.registry },
		getContextUsage: () => (session.context === undefined ? { tokens: 20_000, contextWindow: 200_000, percent: 10 } : session.context),
		ui: { theme: plainTheme, setFooter(factory: never) { footer = factory; }, setWidget() {}, setEditorComponent() {}, getEditorComponent: () => undefined, setWorkingVisible() {}, notify() {} },
	} as unknown as ExtensionContext;
	const fire = async (name: string, payload: unknown = {}) => { for (const handler of handlers.get(name) ?? []) await handler(payload, ctx); };
	await fire("session_start");
	const tui = { terminal: { rows: 40, columns: 180 }, requestRender() {} };
	const drawn = footer!(tui, plainTheme, { getGitBranch: () => "main", getExtensionStatuses: () => new Map(), onBranchChange: () => () => {} });
	const parts = paneState(tui as unknown as TUI).parts;
	const part = (key: string) => parts.get(key) as PanePart & { handleMouse(event: unknown): unknown };
	const rows = (key: string) => (part(key)?.render(42) ?? []).map(stripAnsi);
	const settle = () => new Promise((resolve) => setImmediate(resolve));
	// The burst's timer, never the slow poll's.
	const tick = async () => { for (const timer of timers.filter((x) => x.live && x.ms === CHANGES_DEBOUNCE_MS)) { timer.live = false; timer.fn(); } await settle(); await settle(); };
	return { fire, rows, part, tick, settle, reads: () => reads, dispose: async () => { drawn.dispose(); await fire("session_shutdown"); } };
}

test("CHANGES reads git at the session's start and after a tool ends, coalesced; fifty frames of every section read nothing (S5)", async (t) => {
	useMemorySettings(t, {});
	const c = await column({});
	t.after(c.dispose);
	assert.equal(c.reads(), 0, "the start asks for a read; it waits for the burst to settle");
	await c.tick();
	assert.equal(c.reads(), 1);
	assert.match(c.rows("changes")[0]!, /^▾ FILES +1 uncommitted$/);
	assert.match(c.rows("changes")[1]!, /^ {2}\+3 −1 +\/jhon:changes$/);
	for (let i = 0; i < 50; i++) for (const key of ["ldd", "todo", "changes", "agents", "jobs", "session"]) c.part(key)?.render(42);
	assert.equal(c.reads(), 1, "fifty frames: no git read");
	for (let i = 0; i < 5; i++) await c.fire("tool_execution_end", { toolCallId: `t${i}`, toolName: "edit" });
	await c.tick();
	assert.equal(c.reads(), 2, "five tools ended in a burst: one read");
});

test("SESSION sits at the bottom and folds itself to its header while a change is live; with none it opens", async (t) => {
	useMemorySettings(t, {});
	let ldd: LddStatus | undefined = CHANGE;
	const c = await column({ lddStatus: async () => ldd });
	t.after(c.dispose);
	await c.settle(); await c.settle();
	assert.deepEqual(c.rows("session"), [`▸ SESSION${" ".repeat(33)}`], "a change is live: SESSION is its header");
	ldd = undefined;
	await c.fire("agent_end", { messages: [] });
	await c.settle(); await c.settle();
	assert.deepEqual(c.rows("session").map((row) => row.trimEnd()), ["▾ SESSION", "  nothing spent yet"], "nothing live: open");
});

test("a fold the owner makes is kept for the next session; status's idle answer makes CHANGE's empty state", async (t) => {
	useMemorySettings(t, {});
	const first = await column({ lddIdle: () => ({ next: "select-change", active: ["beta", "alpha"], umbrellas: [] }) });
	await first.fire("agent_end", { messages: [] });
	await first.settle(); await first.settle();
	assert.deepEqual(first.rows("ldd").map((row) => row.trimEnd()), ["▾ CHANGE                          2 active", "  next name one: /jhon:status beta"], "the count once (T303 b)");
	await first.tick();
	assert.deepEqual(first.part("changes").handleMouse({ type: "click", button: "left", x: 2, y: 0, width: 42, height: 3 }), { handled: true, render: true });
	assert.match(first.rows("changes")[0]!, /^▸ FILES/);
	await first.dispose();
	const next = await column({});
	t.after(next.dispose);
	await next.tick();
	assert.match(next.rows("changes")[0]!, /^▸ FILES/, "the next session starts with the owner's fold (its key, changes, kept)");
	assert.equal(next.rows("changes").length, 2, "folded: the header and its summary");
});

// ---------------------------------------------------------------- T303

const assistant = (provider: string, model: string, cost: number, at?: string) => ({ type: "message", ...(at ? { timestamp: at } : {}), message: { role: "assistant", provider, model, usage: { input: 1_000, output: 100, cacheRead: 9_000, cacheWrite: 0, totalTokens: 10_100, cost: { total: cost } } } });

test("T303 e: the footer's cost and SESSION's spend are one figure with one kind; each model's kind is pi's registry's", async (t) => {
	useMemorySettings(t, {});
	const entries = [assistant("anthropic", "opus-5-5", 1.2, "2026-11-30T10:00:00.000Z"), assistant("openai", "gpt-6", 0.3), assistant("anthropic", "opus-5-5", 0.25, "2026-11-30T10:40:00.000Z")];
	const registry = { isUsingOAuth: (model: { provider?: string }) => model?.provider === "anthropic", find: (provider: string, id: string) => ({ provider, id }) };
	const c = await column({}, { entries, registry });
	t.after(c.dispose);
	const bar = stripAnsi(c.part("statusbar").render(180)[0]!);
	assert.match(bar, /│ \$1\.75 sub $/, bar);
	const rows = c.rows("session").map((row) => row.trim().replace(/ +/g, " "));
	assert.equal(rows[1], "spent $1.75 sub over 40m00s", "the footer's figure and kind, the session's span");
	assert.ok(rows.includes("2 turns · 20k tok $1.45 sub"), rows.join("\n"));
	assert.ok(rows.includes("1 turn · 10k tok $0.300 API"), rows.join("\n"));
});

test("T303 a: the footer says the files the session's own writes edited, FILES the tree's uncommitted ones: committed edits read as two different things", async (t) => {
	useMemorySettings(t, {});
	const change = (id: string, path: string) => ({ type: "custom", customType: SESSION_CHANGE_ENTRY, data: { sessionId: "rail-session", evidence: { id, root: "/repo", path, before: { kind: "text", text: "a\n" }, after: { kind: "text", text: "b\n" } } } });
	const c = await column({}, { entries: [change("w1", "a.ts"), change("w2", "b.ts")], trees: [{ root: "/repo", name: "repo", added: 0, removed: 0, files: [] }] });
	t.after(c.dispose);
	await c.tick();
	const bar = stripAnsi(c.part("statusbar").render(180)[0]!);
	assert.match(bar, /^ ⎇ main · 2 edited +opus-5-5/, bar);
	assert.doesNotMatch(bar, /±/);
	assert.match(c.rows("changes")[0]!, /^▾ FILES +all committed$/);
});

test("T303 f: right after a compaction pi gives no context figure: the footer says ctx — after compaction until it does", async (t) => {
	useMemorySettings(t, {});
	const c = await column({}, { context: { tokens: null, contextWindow: 200_000, percent: null } });
	t.after(c.dispose);
	const bar = stripAnsi(c.part("statusbar").render(180)[0]!);
	assert.match(bar, /│ ctx — after compaction │/, bar);
	assert.doesNotMatch(bar, /\?%/);
});
