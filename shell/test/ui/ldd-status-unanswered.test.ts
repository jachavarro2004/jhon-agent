/**
 * P42 E5: when `jhon status` does not answer for the session's registered or
 * chosen root (a timeout, a crash), the CHANGE card says so in one line
 * instead of vanishing or claiming "No change", with todos too; the next
 * read that answers replaces it. Through extensions/ui.ts and its pane.
 *
 *   cd shell && node --experimental-strip-types --test test/ui/ldd-status-unanswered.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { join } from "node:path";
import { Text, VStack, type TUI } from "@earendil-works/pi-tui";
import { renderLayoutFrame } from "@earendil-works/pi-tui/dist/layout.js";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import jhonShellUi, { type ShellDeps } from "../../extensions/ui.ts";
import jhonTodo from "../../extensions/todo.ts";
import { PANE_BREAKPOINT, paneState, type PanePart } from "../../lib/ui/panels/pane.ts";
import { stripAnsi } from "../../lib/ui/primitives/index.ts";
import { refreshSelection, type LddStatus } from "../../lib/ui/conversation/ldd-status.ts";
import { clearSessionChangeChoice, rememberSessionChangeChoice } from "../../lib/ui/session-change-choice.ts";
import { ISOLATED_ROOT } from "../support/isolated-env.ts";
import { plainTheme } from "../support/rows.ts";
import { useMemorySettings } from "../support/fake-jhon-settings.ts";

const SESSION = "unanswered-session";
const NAME = "bia-hu-010-014";
const CHANGE: LddStatus = { change: NAME, slices: ["current"], detail: [{ name: "Slice 1: a", total: 1, completed: 0 }], next: "apply" };
const LINKED = join(ISOLATED_ROOT, NAME);
const resolveWorktree: ShellDeps["resolveWorktree"] = (target) => target === LINKED || target === "/repo" ? { root: target, commonDir: "/repo/.git" } : undefined;
const UNANSWERED = `status did not answer · ${NAME}`;
/** What readLddStatus rejects with when execFile's 15 s deadline kills `jhon status`. */
const timedOut = () => Promise.reject(new Error(`jhon status --json in ${LINKED} gave no status: Command failed: jhon status --json`));

/** The UI and todo extensions on a stand-in pi, the footer mounted in a full-screen terminal of its own. */
async function column(deps: Partial<ShellDeps>) {
	const entries: unknown[] = [];
	const handlers = new Map<string, Array<(event: unknown, ctx: ExtensionContext) => unknown>>();
	const events = new Map<string, (data: unknown) => void>();
	const tools = new Map<string, { execute: (...args: unknown[]) => Promise<unknown> }>();
	const pi = {
		on(event: string, handler: never) { handlers.set(event, [...(handlers.get(event) ?? []), handler]); },
		appendEntry(customType: string, data: unknown) { entries.push({ type: "custom", customType, data }); },
		registerTool(tool: { name: string; execute: (...args: unknown[]) => Promise<unknown> }) { tools.set(tool.name, tool); },
		registerMessageRenderer() {}, sendMessage() {}, registerCommand() {}, registerShortcut() {},
		events: { on(name: string, fn: (data: unknown) => void) { events.set(name, fn); return () => events.delete(name); }, emit(name: string, data: unknown) { events.get(name)?.(data); } },
		getThinkingLevel: () => "high",
	} as unknown as ExtensionAPI;
	jhonShellUi(pi, { JHON_SHELL: "1" }, {
		now: () => 1_000, rootExists: () => true, resolveWorktree, lddStatus: async () => undefined,
		changes: { read: async () => [], setTimeout: () => ({}), clearTimeout: () => {} },
		...deps,
	});
	jhonTodo(pi, {});
	let footer: ((tui: unknown, theme: unknown, data: unknown) => { render(width: number): string[]; dispose(): void }) | undefined;
	const layoutRoot = new VStack([{ component: new Text("transcript", 0, 0), basis: 0, grow: 1 }]);
	const tui = { terminal: { rows: 40, columns: PANE_BREAKPOINT }, mode: "fullscreen", layoutRoot, requestRender() {} };
	const widgets = new Map<string, { dispose?: () => void }>();
	const ctx = {
		hasUI: true, mode: "tui", cwd: "/repo",
		model: { id: "opus-5-5", provider: "anthropic", reasoning: true, contextWindow: 200_000 },
		hasPendingMessages: () => false, isIdle: () => true, abort() {},
		sessionManager: { getCwd: () => "/repo", getEntries: () => entries, getEntryCount: () => entries.length, getBranch: () => [], getSessionId: () => SESSION },
		modelRegistry: { isUsingOAuth: () => false, getApiKeyForProvider: async () => undefined, getAll: () => [] },
		getContextUsage: () => ({ tokens: 20_000, contextWindow: 200_000, percent: 10 }),
		ui: { theme: plainTheme, setFooter(factory: never) { footer = factory; },
			setWidget(name: string, factory?: (tui: unknown, theme: unknown) => { dispose?: () => void }) {
				widgets.get(name)?.dispose?.();
				if (factory) widgets.set(name, factory(tui, plainTheme));
				else widgets.delete(name);
			},
			setEditorComponent() {}, getEditorComponent: () => undefined, setWorkingVisible() {}, notify() {},
		},
	} as unknown as ExtensionContext;
	const fire = async (name: string, payload: unknown = {}) => { for (const handler of handlers.get(name) ?? []) await handler(payload, ctx); };
	await fire("session_start");
	const drawn = footer!(tui, plainTheme, { getGitBranch: () => "main", getExtensionStatuses: () => new Map(), onBranchChange: () => () => {} });
	const dispose = async () => { for (const widget of widgets.values()) widget.dispose?.(); widgets.clear(); drawn.dispose(); await fire("session_shutdown"); };
	const part = (key: string) => paneState(tui as unknown as TUI).parts.get(key) as PanePart | undefined;
	return {
		/** The CHANGE slot's rows, as the pane draws them at 42 columns. */
		ldd: () => (part("ldd")?.render(42) ?? []).map(stripAnsi),
		frame: () => renderLayoutFrame(layoutRoot, tui.terminal.columns, tui.terminal.rows, () => {}).lines.map(stripAnsi).join("\n"),
		register: () => tools.get("session_worktree_register")!.execute("register-linked", { path: LINKED }, undefined, undefined, ctx),
		todos: async (params: unknown) => { await tools.get("todo")!.execute("todo-call", params, undefined, undefined, ctx); await fire("tool_execution_end", { toolName: "todo" }); },
		refresh: () => refreshSelection(SESSION),
		dispose,
	};
}

for (const withTodos of [false, true]) test(`E5: a registered root whose status read times out shows one line saying so${withTodos ? ", beside the todos" : ""}; the next answer replaces it`, async (t) => {
	useMemorySettings(t, {});
	let read: () => Promise<LddStatus | undefined> = timedOut;
	const c = await column({ lddStatus: async (root) => root === LINKED ? read() : undefined });
	t.after(c.dispose);
	if (withTodos) await c.todos({ action: "write", tasks: [{ title: "Keep my task", status: "in_progress" }] });
	await c.register();
	await c.refresh();
	assert.deepEqual(c.ldd(), [UNANSWERED], "one line, never nothing and never \"No change\"");
	assert.doesNotMatch(c.frame(), /No change/);
	if (withTodos) assert.match(c.frame(), /TODOS[\s\S]*Keep my task/, "the todos stay");
	read = async () => CHANGE;
	await c.refresh();
	assert.match(c.ldd()[0]!, /^▾ CHANGE/, "an answer with a change: the card as today");
	assert.ok(c.ldd().some((row) => row.includes(`◆ ${NAME}`)));
	assert.doesNotMatch(c.frame(), /status did not answer/);
	read = timedOut;
	await c.refresh();
	assert.deepEqual(c.ldd(), [UNANSWERED], "a change shown before is not kept as if status had answered");
	read = async () => undefined;
	await c.refresh();
	assert.doesNotMatch(c.frame(), /status did not answer/, "an answer with no change replaces it");
	assert.deepEqual(c.ldd(), withTodos ? [] : ["No change · /jhon-ldd new <name>"], "status answered and selected nothing: as today");
});

test("E5: status answers and selects nothing: \"No change\" exactly as today", async (t) => {
	useMemorySettings(t, {});
	const c = await column({ lddStatus: async () => undefined });
	t.after(c.dispose);
	await c.register();
	await c.refresh();
	assert.deepEqual(c.ldd(), ["No change · /jhon-ldd new <name>"]);
	assert.doesNotMatch(c.frame(), /status did not answer/);
});

test("E5: the change the owner chose, whose named status read times out, shows the same line", async (t) => {
	useMemorySettings(t, {});
	rememberSessionChangeChoice(SESSION, { root: LINKED, commonDir: "/repo/.git", name: NAME });
	t.after(() => clearSessionChangeChoice(SESSION));
	let named: () => Promise<LddStatus | undefined> = timedOut;
	const c = await column({ lddNamedStatus: async () => named() });
	t.after(c.dispose);
	await c.refresh();
	assert.deepEqual(c.ldd(), [UNANSWERED]);
	named = async () => ({ ...CHANGE, root: LINKED });
	await c.refresh();
	assert.match(c.ldd()[0]!, /^▾ CHANGE/);
	assert.ok(c.ldd().some((row) => row.includes(`◆ ${NAME}`)));
});
