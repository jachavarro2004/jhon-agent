/**
 * The side column through extensions/ui.ts (T288, S5, S6; T303): the CHANGE
 * section's empty state from status's idle answer, FILES from the feed at
 * events (never a git read per frame), SESSION from the stats model, folding
 * itself while a change is live, and a fold the owner makes kept for the
 * next session; the footer's cost and SESSION's spend one figure, the
 * footer's edited files beside FILES' uncommitted ones, the footer after a
 * compaction.
 *
 *   cd shell && node --experimental-strip-types --test test/ui/rail-sections-shell.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { join } from "node:path";
import { Text, VStack, visibleWidth, type Component, type TUI } from "@earendil-works/pi-tui";
import { renderLayoutFrame } from "@earendil-works/pi-tui/dist/layout.js";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import jhonShellUi, { type ShellDeps } from "../../extensions/ui.ts";
import jhonTodo from "../../extensions/todo.ts";
import { PANE_BREAKPOINT, paneState, type PanePart } from "../../lib/ui/panels/pane.ts";
import { TASKS_EVENT } from "../../lib/platform/events.ts";
import { stripAnsi } from "../../lib/ui/primitives/index.ts";
import { refreshSelection, type LddStatus } from "../../lib/ui/conversation/ldd-status.ts";
import { ISOLATED_ROOT } from "../support/isolated-env.ts";
import { CHANGES_DEBOUNCE_MS, type TreeChanges } from "../../lib/ui/conversation/changes-data.ts";
import { SESSION_CHANGE_ENTRY } from "../../lib/ui/session-changes.ts";
import { plainTheme } from "../support/rows.ts";
import { useMemorySettings } from "../support/fake-jhon-settings.ts";

const TREES: TreeChanges[] = [{ root: "/repo", name: "repo", added: 3, removed: 1, files: [{ path: "a.ts", state: "M", added: 3, removed: 1 }] }];
const CHANGE: LddStatus = { change: "add-export", slices: ["current"], detail: [{ name: "Slice 1: a", total: 1, completed: 0 }], next: "apply" };
const LINKED = join(ISOLATED_ROOT, CHANGE.change);
const resolveWorktree: ShellDeps["resolveWorktree"] = (target) => target === LINKED || target === "/repo" ? { root: target, commonDir: "/repo/.git" } : undefined;

/** The UI extension on a stand-in pi, its footer drawn into a terminal of its own; `timers` fires the feed's. */
async function column(deps: Partial<ShellDeps>, session: { entries?: unknown[]; registry?: Record<string, unknown>; context?: unknown; trees?: TreeChanges[] } = {}) {
	let activeEntries: unknown[] = [...(session.entries ?? [])];
	const handlers = new Map<string, Array<(event: unknown, ctx: ExtensionContext) => unknown>>();
	const events = new Map<string, (data: unknown) => void>();
	type Tool = { name: string; execute: (...args: unknown[]) => Promise<unknown> };
	const tools = new Map<string, Tool>();
	const shortcuts = new Map<string, {handler(ctx: ExtensionContext): unknown}>();
	const pi = {
		on(event: string, handler: never) { handlers.set(event, [...(handlers.get(event) ?? []), handler]); },
		appendEntry(customType: string, data: unknown) { activeEntries.push({ type: "custom", customType, data }); }, registerTool(tool: Tool) { tools.set(tool.name, tool); },
		registerMessageRenderer() {}, sendMessage() {}, registerCommand() {}, registerShortcut(key: string, shortcut: never) { shortcuts.set(key, shortcut); },
		events: { on(name: string, fn: (data: unknown) => void) { events.set(name, fn); return () => events.delete(name); }, emit(name: string, data: unknown) { events.get(name)?.(data); } },
		getThinkingLevel: () => "high",
	} as unknown as ExtensionAPI;
	const timers: Array<{ fn: () => void; ms: number; live: boolean }> = [];
	let reads = 0;
	jhonShellUi(pi, { JHON_SHELL: "1" }, {
		now: () => 1_000, rootExists: () => true, resolveWorktree,
		lddStatus: async () => undefined,
		changes: { read: async () => { reads++; return session.trees ?? TREES; }, setTimeout: (fn, ms) => { const timer = { fn, ms, live: true }; timers.push(timer); return timer; }, clearTimeout: (timer) => { (timer as { live: boolean }).live = false; } },
		...deps,
	});
	jhonTodo(pi, {});
	type Widget = Component & { dispose?: () => void };
	let footer: ((tui: unknown, theme: unknown, data: unknown) => { render(width: number): string[]; dispose(): void }) | undefined;
	const layoutRoot = new VStack([{ component: new Text("transcript", 0, 0), basis: 0, grow: 1 }]);
	const tui = { terminal: { rows: 40, columns: PANE_BREAKPOINT }, mode: "fullscreen", layoutRoot, requestRender() {} };
	const widgets = new Map<string, Widget>();
	const context = (id: string, cwd: string, entries: unknown[]) => ({
		hasUI: true, mode: "tui", cwd,
		model: { id: "opus-5-5", provider: "anthropic", reasoning: true, contextWindow: 200_000 },
		hasPendingMessages: () => false, isIdle: () => true, abort() {},
		sessionManager: { getCwd: () => cwd, getEntries: () => entries, getEntryCount: () => entries.length, getBranch: () => [], getSessionId: () => id },
		modelRegistry: { isUsingOAuth: () => false, getApiKeyForProvider: async () => undefined, getAll: () => [], ...session.registry },
		getContextUsage: () => (session.context === undefined ? { tokens: 20_000, contextWindow: 200_000, percent: 10 } : session.context),
		ui: { theme: plainTheme, setFooter(factory: never) { footer = factory; },
			setWidget(name: string, factory?: (tui: unknown, theme: unknown) => Widget) {
				widgets.get(name)?.dispose?.();
				if (factory) widgets.set(name, factory(tui, plainTheme));
				else widgets.delete(name);
			},
			setEditorComponent() {}, getEditorComponent: () => undefined, setWorkingVisible() {}, notify() {},
		},
	} as unknown as ExtensionContext);
	let ctx = context("rail-session", "/repo", activeEntries);
	const fire = async (name: string, payload: unknown = {}) => { for (const handler of handlers.get(name) ?? []) await handler(payload, ctx); };
	await fire("session_start");
	const mount = () => footer!(tui, plainTheme, { getGitBranch: () => "main", getExtensionStatuses: () => new Map(), onBranchChange: () => () => {} });
	let drawn = mount();
	const dispose = async () => { for (const widget of widgets.values()) widget.dispose?.(); widgets.clear(); drawn.dispose(); await fire("session_shutdown"); };
	const switchSession = async (id: string, cwd = "/repo", entries: unknown[] = []) => {
		await dispose();
		activeEntries = [...entries];
		ctx = context(id, cwd, activeEntries);
		await fire("session_start");
		drawn = mount();
	};
	const parts = paneState(tui as unknown as TUI).parts;
	const part = (key: string) => parts.get(key) as PanePart & { handleMouse(event: unknown): unknown };
	const rows = (key: string) => (part(key)?.render(42) ?? []).map(stripAnsi);
	const settle = () => new Promise((resolve) => setImmediate(resolve));
	// The burst's timer, never the slow poll's.
	const tick = async () => { for (const timer of timers.filter((x) => x.live && x.ms === CHANGES_DEBOUNCE_MS)) { timer.live = false; timer.fn(); } await settle(); await settle(); };
	const frame = () => renderLayoutFrame(layoutRoot, tui.terminal.columns, tui.terminal.rows, () => {}).lines.map(stripAnsi);
	const todos = async (params: unknown) => {
		await tools.get("todo")!.execute("todo-call", params, undefined, undefined, ctx);
		await fire("tool_execution_end", { toolName: "todo" });
	};
	const tasks = (tasks: unknown[]) => pi.events.emit(TASKS_EVENT, { sessionId: ctx.sessionManager.getSessionId(), tasks, finished: [] });
	const register = () => tools.get("session_worktree_register")!.execute("register-linked", { path: LINKED }, undefined, undefined, ctx);
	return { fire, rows, part, tick, settle, frame, terminal: tui.terminal, todos, tasks, register, press: (key: string) => shortcuts.get(key)!.handler(ctx), switchSession, entries: () => activeEntries, reads: () => reads, dispose };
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

for (const density of ["compact", "comfortable"]) test(`T348 (${density}): the assembled pane switches between the hint, TODOS and CHANGE; active work comes before FILES`, async (t) => {
	useMemorySettings(t, { "shell.appearance.density": density });
	let ldd: LddStatus | undefined;
	const c = await column({ lddStatus: async () => ldd, lddIdle: () => ({ next: "select-change", active: ["one", "two"], umbrellas: [] }) });
	t.after(c.dispose);
	await c.tick();
	const frame = () => {
		const rows = c.frame();
		assert.ok(rows.every(row => visibleWidth(row) <= PANE_BREAKPOINT));
		return rows;
	};
	const headers = () => frame().flatMap((row) => row.match(/[▾▸] (CHANGE|TODOS|AGENTS|JOBS|FILES|SESSION)\b/)?.[1] ?? []);
	const assertIdle = () => {
		const rows = frame();
		const hint = rows.filter((row) => row.includes("/jhon-ldd"));
		assert.equal(hint.length, 1);
		assert.match(hint[0]!, /│ No change · \/jhon-ldd continue <name> +$/, "one quiet row, not inside a section box");
		assert.deepEqual(headers(), ["FILES", "SESSION"], "no empty CHANGE, TODOS, AGENTS or JOBS");
		assert.equal(rows.filter((row) => row.includes("╭")).length, density === "comfortable" ? 2 : 0, "only FILES and SESSION remain boxed");
		assert.equal(c.part("ldd").handleMouse({ type: "click", button: "left", x: 2, y: 0, width: 42, height: 1 }), undefined, "hint is not foldable");
	};
	assertIdle();
	await c.todos({ action: "write", tasks: [{ title: "Keep my task", status: "in_progress" }] });
	assert.deepEqual(headers(), ["TODOS", "FILES", "SESSION"]);
	assert.match(frame().join("\n"), /Keep my task/);
	assert.doesNotMatch(frame().join("\n"), /\/jhon-ldd/);
	ldd = CHANGE;
	await c.register();
	await c.fire("tool_execution_end", { toolName: "session_worktree_register", toolCallId: "register-linked", isError: false });
	await c.settle();
	c.tasks([{ id: "a1", kind: "agent", label: "scout: read", startedAt: 0 }, { id: "j1", kind: "command", label: "node --test", startedAt: 0 }]);
	assert.deepEqual(headers(), ["CHANGE", "AGENTS", "JOBS", "FILES", "SESSION"]);
	assert.doesNotMatch(frame().join("\n"), /\/jhon-ldd|Keep my task/);
	ldd = undefined;
	c.tasks([]);
	await c.fire("agent_end", { messages: [] });
	await c.settle();
	assert.deepEqual(headers(), ["TODOS", "FILES", "SESSION"]);
	assert.match(frame().join("\n"), /Keep my task/);
	await c.todos({ action: "clear" });
	assertIdle();
});

test("LB26: a second session does not inherit the first session's sidebar change or lose its own todos", async (t) => {
	useMemorySettings(t, {});
	const unrelated = { change: "repo-singleton", slices: [] };
	let defer: Promise<LddStatus> | undefined;
	const c = await column({ lddStatus: async (root) => root === LINKED ? await (defer ?? CHANGE) : unrelated });
	t.after(c.dispose);
	await c.register();
	assert.deepEqual(await refreshSelection("rail-session"), { status: unrelated }, "the shared detail still follows the original selection");
	assert.match(c.frame().join("\n"), /▾ CHANGE[\s\S]*add-export/);
	assert.doesNotMatch(c.frame().join("\n"), /repo-singleton/);
	// A's pending sidebar read must never paint into B on this same terminal.
	const pending = Promise.withResolvers<LddStatus>();
	defer = pending.promise;
	const finishing = refreshSelection("rail-session");
	await c.settle();
	await c.switchSession("second", "/repo", c.entries());
	assert.doesNotMatch(c.frame().join("\n"), /▾ CHANGE|add-export|repo-singleton/, "no stale change before B's refresh finishes");
	assert.deepEqual(await refreshSelection("second"), { status: unrelated });
	pending.resolve(CHANGE);
	await finishing;
	assert.match(c.frame().join("\n"), /No change · \/jhon-ldd new <name>/);
	await c.todos({ action: "write", tasks: [{ title: "Second session task" }] });
	assert.match(c.frame().join("\n"), /▾ TODOS[\s\S]*Second session task/);
	assert.doesNotMatch(c.frame().join("\n"), /▾ CHANGE|add-export|repo-singleton|\/jhon-ldd/);
});

test("the sidebar watches the bound tasks file even when unnamed status selects another change", async (t) => {
	useMemorySettings(t, {});
	const old = { change: "repo-singleton", slices: [], tasksFile: join("/repo", "openspec", "changes", "repo-singleton", "tasks.md") };
	const directory = join("ldd", "changes", CHANGE.change);
	const path = join(directory, "tasks.md");
	const boundDir = join("/repo", directory);
	const watches = new Map<string, (event: string, name: string) => void>();
	const namedReads: string[][] = [];
	const updated = Promise.withResolvers<void>();
	let next = "apply";
	const c = await column({ lddStatus: async () => old,
		lddNamedStatus: async (root: string, name: string, dir: string) => {
			namedReads.push([root, name, dir]);
			if (next === "verify") updated.resolve();
			return { ...CHANGE, next, tasksFile: join(root, dir, "tasks.md") };
		},
		watch: ((dir: string, _opts: unknown, callback: (event: string, name: string) => void) => {
			watches.set(dir, callback);
			return { on() {}, close() { if (watches.get(dir) === callback) watches.delete(dir); } };
		}) as ShellDeps["watch"],
	}, { entries: [{ type: "custom", customType: SESSION_CHANGE_ENTRY, data: { sessionId: "rail-session", evidence: {
		id: "change-write", root: "/repo", path, before: { kind: "text", text: "- [ ] Apply\n" }, after: { kind: "text", text: "- [x] Apply\n" },
	} } }] });
	t.after(c.dispose);
	assert.deepEqual(await refreshSelection("rail-session"), { status: old });
	assert.ok(watches.has(boundDir), "watch the directory of the sidebar's tasks.md");
	assert.ok(watches.has(join("/repo", "openspec", "changes", "repo-singleton")), "preserve the legacy watch too");
	assert.ok(namedReads.length > 0);
	assert.ok(namedReads.every(([root, name, dir]) => root === "/repo" && name === CHANGE.change && dir === directory));
	assert.match(c.frame().join("\n"), /add-export[\s\S]*next apply slice 1/);
	next = "verify";
	watches.get(boundDir)!("change", "tasks.md");
	await updated.promise;
	await c.settle();
	assert.match(c.frame().join("\n"), /add-export[\s\S]*next verify/);
	assert.doesNotMatch(c.frame().join("\n"), /repo-singleton/);
});

test("a FILES fold the owner makes is kept for the next session", async (t) => {
	useMemorySettings(t, {});
	const first = await column({});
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


test("CHANGE windows long slice and task lists; wheel and TODO paging keys reach the end", async (t) => {
	useMemorySettings(t, {});
	const long: LddStatus = {
		...CHANGE, slices: ["current", ...Array<"pending">(35).fill("pending")],
		detail: Array.from({ length: 36 }, (_, i) => ({ name: `Slice ${i + 1}: Item ${i + 1}`, total: 1, completed: 0,
			tasks: i === 0 ? [{ text: "task inside slice", done: false }] : [] })),
	};
	const c = await column({ lddStatus: async () => long });
	t.after(c.dispose);
	await c.register(); await refreshSelection("rail-session"); c.frame();
	const drawn = () => c.rows("ldd").join("\n");
	assert.match(drawn(), /1–11\/37/);
	assert.match(drawn(), /task inside slice/);
	assert.doesNotMatch(drawn(), /Item 36/);
	const height = c.rows("ldd").length;
	await c.press("alt+pageDown");
	assert.match(drawn(), /4–14\/37/);
	const wheel = (delta: number) => c.part("ldd").handleMouse({ type: "wheel", wheelDelta: delta, y: 7, x: 5 });
	c.terminal.columns = 100; c.frame();
	assert.equal(wheel(1), undefined, "the one-line strip must not scroll the hidden list");
	c.terminal.columns = PANE_BREAKPOINT; c.frame();
	assert.match(drawn(), /4–14\/37/, "resizing back preserves the last visible scroll position");
	assert.ok(wheel(100));
	assert.match(drawn(), /Item 36/);
	assert.match(drawn(), /Last run/);
	assert.equal(c.rows("ldd").length, height);
	assert.equal(wheel(1), undefined);
	assert.ok(wheel(-100));
	assert.match(drawn(), /1–11\/37/);
});
