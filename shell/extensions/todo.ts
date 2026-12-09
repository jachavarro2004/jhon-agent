import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { Text, type Component, type TUI } from "@earendil-works/pi-tui";
import { invalidatePane, paneSlot, paneState, setPaneHover } from "../lib/ui/panels/pane.ts";
import type { PanelTheme } from "../lib/ui/panels/shell-panel.ts";
import { asciiText } from "../lib/ui/primitives/glyphs.ts";
import { plainTodoRows, renderTodoBlock, renderTodoPane, todoHeight, TODO_SCROLL_KEYS, TODO_SCROLL_ROWS, type TodoView } from "../lib/ui/components/todo-section.ts";
import { selectedChange } from "../lib/ui/conversation/ldd-status.ts";
import { sectionFold, type SectionFold } from "../lib/ui/components/fold-store.ts";
import { contextLevel } from "../lib/conversation/lean-context.ts";
import {
	applyTodo,
	emptyTodo,
	replayTodo,
	staleTurns,
	TODO_DETAILS_KEY,
	TODO_GLYPH,
	TODO_TOOL_NAME,
	todoStartBlock,
	todoSummary,
	type TodoParams,
	type TodoState,
} from "../lib/workflow/todo.ts";
import { todoResultText } from "../lib/workflow/todo-context.ts";
import { counted } from "../lib/platform/ui-use.ts";
import { shellSettings } from "../lib/platform/settings.ts";
import { NOT_THE_OWNER, fromTheShell, withoutTheMark } from "../lib/conversation/from-the-shell.ts";

/*
 * The agent's todo list: the `todo` tool and where the list shows.
 *
 * On screen it is the right pane's TODOS section, or, where the pane is not
 * beside the conversation (a regular terminal, the narrow form), a block
 * above the prompt (lib/ui/components/todo-section.ts). The rail shows the list only
 * when there are tasks and no CHANGE card (T348). The prompt block still
 * shows while the list has tasks, folded by default during an LDD change. alt+t
 * (shell.keys.todos) or a click on its title folds and unfolds it, a fold
 * kept across sessions (lib/ui/components/fold-store.ts); alt+PgUp/PgDn scroll it
 * (T174-S5b, L1495).
 *
 * For the model, what a tool description alone cannot do: `write` replaces
 * the whole list in one call. Mutations return a single-line receipt; the
 * whole list goes to the model on request or after compaction. With nothing
 * open, the model gets the rule for when to start a list. A list left without
 * an update while work is open is stale in the panel; after several tool-use
 * turns with no update the model gets one
 * reminder, and work that changes something without a list gets one nudge
 * per owner message (S34). The list is the agent's own next steps, never the
 * change's tasks, which stay in `jhon status` (L1019), so the start rule and
 * the nudge hold inside a change too (T134).
 *
 * jhon-builder, jhon-scout and jhon-checker keep a list of their own (T134),
 * private to the child process: no section, no keys, no start rule, no nudge.
 */

const WIDGET_KEY = "jhon-todo";

// The compaction snapshot, start rule and nudges are persisted custom
// messages, never in the system prompt or injected on every request.
export const TODO_LIST_MESSAGE = "jhon-todo-list";
const COMPACTED_LIST_HEADING = "## Todo list after compaction\n";
export const TODO_REMINDER_MESSAGE = "jhon-todo-reminder";
export const TODO_START_MESSAGE = "jhon-todo-start";

/** Tool-use turns without an update before the reminder; tool-use turns that change something before the start nudge. */
const REMINDER_AFTER = 4;
const START_NUDGE_AFTER = 3;

// pi hands a custom message to the model as user text, so every nudge says
// who speaks first (T42d), and that it does not set the reply language (T194).
const FROM_THE_HARNESS = `${NOT_THE_OWNER} `;
const REMINDER_TEXT = `${FROM_THE_HARNESS}Several tool-use turns went by without a look at the todo list. Compare it with the work done so far and update any task that no longer matches. Mark nothing done until it is verified.`;
const START_TEXT = `${FROM_THE_HARNESS}This work has several steps and no todo list. Write your own next steps for this request with todo write and keep them current; the change's tasks stay in \`jhon status\`.`;

/*
 * A bash command that changes something: a writing command where a command
 * starts (also after sudo or xargs), sed -i, a git or package-manager command
 * that writes, or output redirected to a file other than /dev/null. Reads,
 * searches and test runs do not count.
 */
const AT_COMMAND = String.raw`(?:^|[;&|(]\s*|\b(?:sudo|xargs)\s+)`;
const WRITING_COMMAND = String.raw`${AT_COMMAND}(?:rm|rmdir|mv|cp|mkdir|touch|tee|chmod|chown|ln|truncate|patch|install)\b`;
const SED_IN_PLACE = String.raw`\bsed\s+(?:-\w*\s+)*-i`;
const GIT_WRITE = String.raw`\bgit\s+(?:add|commit|checkout|switch|reset|restore|merge|rebase|apply|stash|mv|rm|cherry-pick|revert|tag|push|pull)\b`;
const PACKAGE_WRITE = String.raw`\b(?:npm|pnpm|yarn|bun)\s+(?:i|install|add|remove|uninstall|update)\b`;
const REDIRECT_TO_FILE = String.raw`(?:^|[^0-9&>=])>>?\s*(?!&|/dev/null)[^\s>]`;
const CHANGING_COMMAND = new RegExp([WRITING_COMMAND, SED_IN_PLACE, GIT_WRITE, PACKAGE_WRITE, REDIRECT_TO_FILE].join("|"));

/** Whether a tool call changes something: an edit, a write, or a changing bash command. */
function changes(toolName: string, args: unknown): boolean {
	const name = toolName.toLowerCase();
	if (name === "edit" || name === "write") return true;
	if (name !== "bash") return false;
	const command = (args as { command?: unknown } | undefined)?.command;
	return typeof command === "string" && CHANGING_COMMAND.test(command);
}

const STATUSES = ["pending", "in_progress", "blocked", "done", "dropped"];

/** The tool's schema, as the model reads it. */
const PARAMETERS = {
	type: "object",
	additionalProperties: false,
	required: ["action"],
	properties: {
		action: { type: "string", enum: ["write", "add", "update", "clear", "list"], description: "write sets the whole list, add puts one task at the end, update edits a task by id, clear removes every task, list shows them." },
		tasks: {
			type: "array",
			description: "For write: every task, in order. Give a kept task its id back so its history stays; leave id out for new tasks.",
			items: {
				type: "object",
				additionalProperties: false,
				required: ["title"],
				properties: {
					id: { type: "integer", description: "Id of a task you keep." },
					title: { type: "string", description: "A short command as title, like 'Write the parser'." },
					status: { type: "string", enum: STATUSES, description: "pending when omitted. blocked: still open, held by something beyond the list; dropped: deliberately left undone." },
					note: { type: "string", description: "The current activity, shown during in_progress, like 'writing tests'. A blocked task needs one that says what it waits for, like 'waiting for an admin'." },
				},
			},
		},
		id: { type: "integer", description: "Id of the task to update." },
		title: { type: "string", description: "add: its title; update: a new title." },
		status: { type: "string", enum: STATUSES, description: "add or update: its status." },
		note: { type: "string", description: "add or update: its note; blocked needs one." },
	},
} as const;

const DESCRIPTION = "Plan and track your own next steps for this request; start the list yourself, without being asked, before the first edit of multi-step work. A change's tasks are in `jhon status`: never copy them here. Actions: write (whole list), update, add, clear, list.";
const GUIDELINES = [
	"Use todo for three or more steps or a list the user hands you; skip trivial requests. A small change keeps no list.",
	"Keep exactly one task in_progress; mark it done right after it is verified, never with failing tests or partial work (the blocker becomes a new task).",
	"When the plan changes, write the complete list and keep ids of existing tasks; mark obsolete tasks dropped, never done.",
	"Set blocked only for a wait outside the list (a person, an authorization), with a note that names it; a prerequisite inside the list keeps the task pending. When the condition is met, back to pending.",
];

/** A sub-agent's process: it has the tool only when its tools (its rendered `tools:`) name it. */
const isChild = (env: NodeJS.ProcessEnv): boolean => env.JHON_PI_CHILD === "1";

/** Whether this process gets the todo tool: the main session always, a sub-agent when its tools name it. */
export const todoEnabled = (env: NodeJS.ProcessEnv = process.env): boolean =>
	!isChild(env) || (env.JHON_PI_TOOLS ?? "").split(",").includes(TODO_TOOL_NAME);

/** The right pane's TODOS section unfolded, with no key and every task (lib/ui/components/todo-section.ts); nothing without tasks. */
export function renderTodoRail(state: TodoState, theme: PanelTheme, width: number, ascii = false): string[] {
	return plainTodoRows(state, theme, width, ascii);
}

/** One session's list and what the nudges count. */
interface ListSession {
	id: string;
	state: TodoState;
	/** Runs started in the session (owner messages). */
	turn: number;
	/** For the reminder: tool-use turns since the list last changed, and whether it was sent. */
	turnsWithoutUpdate: number;
	reminded: boolean;
	updatedThisTurn: boolean;
	/** For the start nudge, since the owner's last message: tool-use turns, whether one changed something, whether it was sent, whether the list was emptied on purpose. */
	ownerTurns: number;
	ownerChanged: boolean;
	startSent: boolean;
	emptiedThisMessage: boolean;
	/** A finished list stays for the turn it finished in and goes at the next. */
	clearAtNextRun: boolean;
	/** Its fold: the owner's (alt+t, kept across sessions), else folded beside a change; and the first task row shown (alt+PgUp/PgDn). */
	fold: SectionFold;
	readonly folded: boolean;
	top: number;
	ui: ExtensionContext["ui"] | undefined;
	tui: TUI | undefined;
	/** The last run-start rule the model got, without the shell mark. */
	lastBlock?: string;
	/** Resumed after a compaction that did not save a todo refresh. */
	needsCompactionList?: boolean;
}

function newSession(id: string): ListSession {
	// Automatic folding is for the prompt block only. The rail either shows
	// the owner-folded list as usual or gives its place to CHANGE.
	const autoFold = () => !(list.tui && paneState(list.tui).wide?.()) && selectedChange(id) !== undefined;
	const list: ListSession = { id, state: emptyTodo(), turn: 0, turnsWithoutUpdate: 0, reminded: false, updatedThisTurn: false, ownerTurns: 0, ownerChanged: false, startSent: false, emptiedThisMessage: false, clearAtNextRun: false, fold: sectionFold("todo", autoFold), get folded() { return this.fold.folded(); }, top: 0, ui: undefined, tui: undefined };
	return list;
}

/** A branch retains entries even if compaction removed them from model context. */
function todoMessagesOn(branch: readonly unknown[]): Pick<ListSession, "lastBlock" | "needsCompactionList"> {
	let lastBlock: string | undefined;
	let needsCompactionList = false;
	for (const item of branch) {
		const entry = item as { type?: string; customType?: string; content?: unknown };
		if (entry?.type === "compaction") needsCompactionList = true;
		if (entry?.type !== "custom_message" || entry.customType !== TODO_LIST_MESSAGE || typeof entry.content !== "string") continue;
		const content = withoutTheMark(entry.content);
		if (content.startsWith(COMPACTED_LIST_HEADING)) needsCompactionList = false;
		else lastBlock = content;
	}
	return { lastBlock, needsCompactionList };
}

/** Use the same list and IDs that an explicit todo list returns. */
function compactedListMessage(list: ListSession) {
	list.needsCompactionList = false;
	const { text } = applyTodo(list.state, { action: "list" }, list.turn);
	return { customType: TODO_LIST_MESSAGE, content: fromTheShell(COMPACTED_LIST_HEADING + text), display: false };
}

/** Owner messages on a branch: the session's turn count. */
const ownerMessages = (branch: readonly unknown[]) => branch.filter((entry) => {
	const item = entry as { type?: string; message?: { role?: string } };
	return item.type === "message" && item.message?.role === "user";
}).length;

const hasActionable = (state: TodoState) => state.tasks.some((task) => task.status === "pending" || task.status === "in_progress");

type MouseEvent = Parameters<NonNullable<Component["handleMouse"]>>[0];

export default function jhonTodo(pi: ExtensionAPI, env: NodeJS.ProcessEnv = process.env): void {
	// Its commands and shortcuts are counted (lib/platform/ui-use.ts).
	pi = counted(pi);
	if (!todoEnabled(env)) return;
	const child = isChild(env);
	const sessions = new Map<string, ListSession>();
	// A child's list is never on a screen: no keys.
	const foldKey = child ? undefined : shellSettings().key("todos");

	const sessionOf = (ctx: ExtensionContext): ListSession => {
		const id = ctx.sessionManager.getSessionId() ?? "";
		let found = sessions.get(id);
		if (!found) { found = newSession(id); sessions.set(id, found); }
		return found;
	};

	const repaint = (list: ListSession) => {
		if (!list.tui) return;
		invalidatePane(list.tui);
		list.tui.requestRender();
	};
	const fold = (list: ListSession) => {
		list.fold.toggle();
		list.top = 0;
		repaint(list);
	};
	const scrollBy = (list: ListSession, rows: number) => {
		const pane = list.tui && paneState(list.tui);
		const change = pane?.wide?.() && pane.parts.get("ldd");
		if (change && change.hasContent?.()) { change.scrollRows?.(rows); return; }
		if (list.folded) return;
		list.top = Math.max(0, list.top + rows);
		repaint(list);
	};

	/** The pane's TODOS section, and the block above the prompt where the pane is not beside the conversation. */
	const draw = (list: ListSession) => {
		if (list.tui) invalidatePane(list.tui);
		if (!list.ui || child) return;
		list.ui.setWidget(WIDGET_KEY, (tui, theme) => {
			list.tui = tui;
			const hasTasks = () => list.state.tasks.length > 0;
			const hasContent = () => hasTasks() && !paneState(tui).parts.get("ldd")?.hasContent?.();
			// Whether the pointer is on the section's title row, and how far the list scrolled as last drawn.
			let hovered = false;
			let maxTop = 0;
			const view = (): TodoView => ({
				collapsed: list.folded, top: list.top, staleTurns: staleTurns(list.state, list.turn),
				...(foldKey ? { key: foldKey } : {}), height: todoHeight(tui.terminal?.rows ?? 48), ascii: shellSettings().ascii(),
			});
			const unhover = () => { hovered = false; repaint(list); };
			const section = {
				hasContent,
				digest: () => JSON.stringify([list.state.tasks, hasContent(), view(), hovered]),
				render: (width: number) => {
					if (!hasContent()) return [];
					const drawn = renderTodoPane(list.state, theme, width, { ...view(), hover: hovered });
					list.top = drawn.top;
					maxTop = drawn.maxTop ?? 0;
					return drawn.rows;
				},
				// The title row folds on a click and lights under the pointer; the
				// wheel scrolls the list and, past either end, is left to the pane.
				handleMouse(event: MouseEvent) {
					switch (event.type) {
						case "wheel": {
							if (list.folded) return undefined;
							const top = Math.max(0, Math.min(maxTop, list.top + Math.trunc(event.wheelDelta ?? 0)));
							if (top === list.top) return undefined;
							list.top = top;
							repaint(list);
							return { handled: true, render: true };
						}
						case "move": {
							if (event.button !== "none") return undefined;
							if (event.y !== 0) { setPaneHover(tui); return undefined; }
							if (hovered) return undefined;
							hovered = true;
							setPaneHover(tui, section, unhover);
							repaint(list);
							return { handled: true, render: true };
						}
						// pi sends a click only to the component that took its press.
						case "press":
							return event.button === "left" && event.y === 0 ? { handled: true } : undefined;
						case "click":
							if (event.button !== "left" || event.y !== 0) return undefined;
							fold(list);
							return { handled: true, render: true };
						default:
							return undefined;
					}
				},
				invalidate() {},
			};
			const dispose = paneSlot(tui, "todo", section);
			return {
				render: (width: number) => {
					if (!hasTasks() || paneState(tui).wide?.()) return [];
					const drawn = renderTodoBlock(list.state, theme, width, view());
					list.top = drawn.top;
					return drawn.rows;
				},
				invalidate() {},
				dispose,
			};
		});
	};

	if (foldKey) {
		pi.registerShortcut(foldKey as Parameters<ExtensionAPI["registerShortcut"]>[0], { description: "Folds or unfolds the todo list", handler: async (ctx) => { fold(sessionOf(ctx)); } });
	}
	if (!child) {
		pi.registerShortcut(TODO_SCROLL_KEYS.up, { description: "Scrolls the todo list up", handler: async (ctx) => { scrollBy(sessionOf(ctx), -TODO_SCROLL_ROWS); } });
		pi.registerShortcut(TODO_SCROLL_KEYS.down, { description: "Scrolls the todo list down", handler: async (ctx) => { scrollBy(sessionOf(ctx), TODO_SCROLL_ROWS); } });
	}

	pi.registerTool({
		name: TODO_TOOL_NAME,
		renderShell: "self",
		label: "Todo",
		description: DESCRIPTION,
		promptSnippet: "Track a multi-step plan",
		promptGuidelines: GUIDELINES,
		parameters: PARAMETERS,
		executionMode: "sequential",
		renderCall(args, theme) {
			const title = `${TODO_GLYPH} todo · ${(args as TodoParams).action}`;
			return new Text(theme.fg("toolTitle", shellSettings().ascii() ? asciiText(title) : title), 0, 0);
		},
		renderResult(result, options, theme) {
			const text = result.content.map((part) => (part.type === "text" ? part.text : "")).join("\n");
			return new Text(options.expanded ? text : theme.fg("muted", text.split("\n")[0] ?? ""), 0, 0);
		},
		async execute(_toolCallId, params, _signal, _onUpdate, ctx) {
			const list = sessionOf(ctx);
			const before = list.state;
			const call = params as TodoParams;
			const result = applyTodo(before, call, list.turn);
			if (!result.error) {
				list.state = result.state;
				list.clearAtNextRun = false;
				// Listing reads the list: it does not count as keeping it current.
				if (params.action !== "list") {
					list.turnsWithoutUpdate = 0;
					list.reminded = false;
					list.updatedThisTurn = true;
					if (result.state.tasks.length === 0) list.emptiedThisMessage = true;
				}
				if (list.tui) invalidatePane(list.tui);
			}
			const details = { [TODO_DETAILS_KEY]: result.state, ...(result.error ? { error: result.error } : {}) };
			return { content: [{ type: "text", text: todoResultText(before, call, result) }], details };
		},
	});

	pi.on("session_start", (_event, ctx) => {
		const list = sessionOf(ctx);
		const branch = ctx.sessionManager.getBranch();
		// A list already finished when the session was left is history, not work.
		const replayed = replayTodo(branch);
		const finished = replayed.tasks.length > 0 && todoSummary(replayed).open === 0;
		list.state = finished ? { ...replayed, tasks: [] } : replayed;
		list.turn = ownerMessages(branch);
		list.turnsWithoutUpdate = 0;
		list.reminded = false;
		list.updatedThisTurn = false;
		list.ownerTurns = 0;
		list.ownerChanged = false;
		list.startSent = false;
		list.emptiedThisMessage = false;
		const { lastBlock, needsCompactionList } = todoMessagesOn(branch);
		list.lastBlock = lastBlock;
		// Do not displace an empty legacy session's normal start rule.
		list.needsCompactionList = needsCompactionList && list.state.tasks.length > 0;
		list.ui = ctx.hasUI ? ctx.ui : undefined;
		draw(list);
	});

	pi.on("session_shutdown", (_event, ctx) => {
		sessions.delete(ctx.sessionManager.getSessionId() ?? "");
	});

	pi.on("session_compact", (_event, ctx) => {
		// Pi has replaced its active context; persist one refresh without starting a turn.
		pi.sendMessage(compactedListMessage(sessionOf(ctx)), { triggerTurn: false, deliverAs: "steer" });
	});

	pi.on("before_agent_start", (_event, ctx) => {
		const list = sessionOf(ctx);
		list.turn += 1;
		if (list.tui) invalidatePane(list.tui);
		if (list.clearAtNextRun) {
			list.state = { ...list.state, tasks: [] };
			list.clearAtNextRun = false;
			draw(list);
		}
		// A new owner message: the start nudge counts from here.
		list.ownerTurns = 0;
		list.ownerChanged = false;
		list.startSent = false;
		list.emptiedThisMessage = false;
		if (list.needsCompactionList) return { message: compactedListMessage(list) };
		// Only the start rule on ordinary runs, never in a child or lean session.
		const block = todoStartBlock(list.state);
		if (!block) list.lastBlock = undefined;
		if (child || contextLevel() === "lean" || !block || block === list.lastBlock) return undefined;
		list.lastBlock = block;
		// pi hands it to the model as user text: it says it is not the owner (T194).
		return { message: { customType: TODO_LIST_MESSAGE, content: fromTheShell(block), display: false } };
	});

	pi.on("turn_end", (event, ctx) => {
		const list = sessionOf(ctx);
		const calls = event.message.role === "assistant" ? event.message.content.filter((part) => part.type === "toolCall") : [];
		// A turn with a todo change is up to date; a failed change or a list read is not.
		if (calls.length > 0 && !list.updatedThisTurn) list.turnsWithoutUpdate += 1;
		if (calls.length > 0) {
			list.ownerTurns += 1;
			if (calls.some((call) => changes(call.name, call.arguments))) list.ownerChanged = true;
		}
		list.updatedThisTurn = false;
		// The nudges follow a tool-use turn, persisted, ahead of the next request; a child gets none.
		if (calls.length === 0 || child) return;
		const nudge = (customType: string, content: string) => pi.sendMessage({ customType, content, display: false }, { deliverAs: "steer" });
		if (list.state.tasks.length === 0) {
			const due = !list.startSent && !list.emptiedThisMessage && list.ownerChanged && list.ownerTurns >= START_NUDGE_AFTER;
			if (contextLevel() === "lean" || !due) return;
			list.startSent = true;
			nudge(TODO_START_MESSAGE, START_TEXT);
			return;
		}
		if (list.reminded || list.turnsWithoutUpdate < REMINDER_AFTER || !hasActionable(list.state)) return;
		list.reminded = true;
		nudge(TODO_REMINDER_MESSAGE, REMINDER_TEXT);
	});

	pi.on("tool_execution_end", (event, ctx) => {
		if (event.toolName === TODO_TOOL_NAME) draw(sessionOf(ctx));
	});

	pi.on("agent_end", (_event, ctx) => {
		const list = sessionOf(ctx);
		if (list.state.tasks.length > 0 && todoSummary(list.state).open === 0) list.clearAtNextRun = true;
		draw(list);
	});
}
