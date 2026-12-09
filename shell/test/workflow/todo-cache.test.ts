/**
 * Todo context is kept out of the system prompt. Tool results carry changes;
 * Pi gets a persisted snapshot at compaction, and the existing nudges remain
 * persisted steer messages rather than request-local injections.
 */
import "../support/isolated-env.ts";
import { test } from "node:test";
import assert from "node:assert/strict";
import { convertToLlm, SessionManager, type ExtensionAPI, type ExtensionContext } from "@earendil-works/pi-coding-agent";
import jhonTodo from "../../extensions/todo.ts";

type Handler = (event: unknown, ctx: ExtensionContext) => unknown;

function setup(branch: unknown[] = [], manager?: SessionManager) {
	const handlers = new Map<string, Handler[]>();
	const tools = new Map<string, any>();
	const sent: Array<{ message: any; options: any }> = [];
	const pi = {
		on: (n: string, h: Handler) => handlers.set(n, [...(handlers.get(n) ?? []), h]),
		registerTool: (t: any) => tools.set(t.name, t),
		registerShortcut: () => {},
		sendMessage: (message: any, options: any) => {
			sent.push({ message, options });
			manager?.appendCustomMessageEntry(message.customType, message.content, message.display, message.details);
		},
	} as unknown as ExtensionAPI;
	jhonTodo(pi, {});
	const ctx = { hasUI: false, sessionManager: manager ?? { getSessionId: () => "s1", getBranch: () => branch } } as unknown as ExtensionContext;
	const fire = async (n: string, e: unknown = {}) => { let r: unknown; for (const h of handlers.get(n) ?? []) r = (await h(e, ctx)) ?? r; return r; };
	const turn = async () => {
		const systemPromptOptions = { appendSystemPrompt: "", sections: {} as Record<string, string> };
		const result = await fire("before_agent_start", { systemPrompt: "base", systemPromptOptions }) as { message?: any } | undefined;
		return { prompt: JSON.stringify(systemPromptOptions), message: result?.message };
	};
	const call = async (params: Record<string, unknown>) => {
		const result = await tools.get("todo").execute("todo", params, undefined, undefined, ctx);
		manager?.appendMessage({ role: "toolResult", toolName: "todo", toolCallId: "todo", ...result, isError: Boolean(result.details.error), timestamp: 1 });
		return result;
	};
	return { tools, sent, ctx, fire, turn, call, handlers };
}

const toolTurn = { message: { role: "assistant", content: [{ type: "toolCall", id: "c", name: "read", arguments: {} }] }, toolResults: [] };

const FRAME = "[From the Jhon shell, not the owner; it does not set the reply language] ";
const textOf = (result: { content: Array<{ text: string }> }) => result.content[0]?.text;

test("mutations return one delta, not another copy of the list; list returns every task once", async () => {
	const s = setup();
	await s.fire("session_start");
	const empty = await s.turn();
	assert.equal(empty.message?.customType, "jhon-todo-list");
	assert.match(empty.message.content, /^\[From the Jhon shell, not the owner; it does not set the reply language\] ## Todo list\nInside an LDD change/);
	assert.equal(empty.message.display, false);
	assert.ok(!("timestamp" in empty.message));
	assert.equal((await s.turn()).message, undefined, "an unchanged rule is not sent again");
	assert.equal(textOf(await s.call({ action: "write", tasks: [{ id: 4, title: "Fix the bug" }, { id: 7, title: "Unchanged task" }] })), "Todo list written: 2 tasks · 0 done · 0 in progress");
	assert.deepEqual(await s.turn(), { prompt: empty.prompt, message: undefined });
	assert.equal(textOf(await s.call({ action: "update", id: 4, status: "in-progress", note: "testing" })), 'Updated #4: status → in_progress; note → "testing"');
	assert.equal(textOf(await s.call({ action: "update", id: 4, status: "in_progress", note: " testing " })), "No todo tasks changed.");
	assert.equal(textOf(await s.call({ action: "update", id: 4, title: "Fix the parser", note: "" })), 'Updated #4: title → "Fix the parser"; note removed');
	assert.equal(textOf(await s.call({ action: "add", title: "Deploy", status: "blocked", note: "waiting for review" })), "Added #8 Deploy (blocked) — waiting for review");
	const list = "[in_progress] #4 Fix the parser\n[pending] #7 Unchanged task\n[blocked] #8 Deploy — waiting for review";
	assert.equal(textOf(await s.call({ action: "list" })), list);
	assert.deepEqual(await s.turn(), { prompt: empty.prompt, message: undefined });
	const rejected = await s.call({ action: "update", id: 9, status: "done" });
	assert.equal(textOf(rejected), "Error: no task #9");
	assert.equal(rejected.details.error, "no task #9");
	assert.equal(textOf(await s.call({ action: "list" })), list);
	assert.equal(textOf(await s.call({ action: "add", title: "Counter probe" })), "Added #9 Counter probe (pending)");
	assert.equal(textOf(await s.call({ action: "clear" })), "Cleared 4 tasks");
	assert.equal(textOf(await s.call({ action: "clear" })), "No todo tasks changed.");
	assert.equal(textOf(await s.call({ action: "list" })), "No tasks.");
	assert.deepEqual(s.sent, [], "tool results are the only mutation and list replies");
});

const user = (manager: SessionManager) => manager.appendMessage({ role: "user", content: [{ type: "text", text: "synthetic anchor" }], timestamp: 1 });
const compact = (manager: SessionManager) => {
	const anchor = user(manager);
	manager.appendCompaction("synthetic summary", anchor, 1_000);
	return { compactionEntry: manager.getBranch().at(-1), fromExtension: false };
};

test("Pi compaction removes old result text but sends the current authoritative list with real IDs", async () => {
	const manager = SessionManager.inMemory();
	const s = setup([], manager);
	await s.fire("session_start");
	await s.call({ action: "write", tasks: [{ id: 4, title: "Before", status: "done" }, { id: 7, title: "Wait", status: "blocked", note: "review" }] });
	await s.call({ action: "update", id: 4, title: "After" });
	const expected = "[done] #4 After\n[blocked] #7 Wait — review";
	assert.equal(textOf(await s.call({ action: "list" })), expected);
	const boundary = compact(manager);
	assert.ok(manager.getBranch().some(e => e.type === "message" && e.message.role === "toolResult"));
	assert.ok(!manager.buildSessionContext().messages.some(m => m.role === "toolResult"));
	await s.fire("session_compact", boundary);
	assert.deepEqual(s.sent.map(x => x.message), [{ customType: "jhon-todo-list", content: `${FRAME}## Todo list after compaction\n${expected}`, display: false }]);
	const visible = convertToLlm(manager.buildSessionContext().messages);
	assert.equal(JSON.stringify(visible).split(expected.replace("\n", "\\n")).length - 1, 1);
	assert.doesNotMatch(JSON.stringify(visible), /jhonTodo|Todo list written|Before/);
	assert.equal((await s.turn()).message, undefined);
	const resumed = setup([], manager);
	await resumed.fire("session_start", { reason: "switch" });
	assert.equal((await resumed.turn()).message, undefined, "the resumed model already carries the refresh");
	assert.equal(textOf(await resumed.call({ action: "list" })), expected);
	assert.equal(textOf(await resumed.call({ action: "add", title: "Next" })), "Added #8 Next (pending)");
	await resumed.call({ action: "clear" });
	await resumed.fire("session_compact", compact(manager));
	assert.equal(resumed.sent.at(-1)?.message.content, `${FRAME}## Todo list after compaction\nNo tasks.`);
});

test("switching into a previously compacted branch without a refresh restores that list once", async () => {
	const manager = SessionManager.inMemory();
	const old = setup([], manager);
	await old.fire("session_start");
	await old.call({ action: "add", title: "Needs restoration" });
	compact(manager);
	const resumed = setup([], manager);
	await resumed.fire("session_start", { reason: "switch" });
	assert.equal((await resumed.turn()).message?.content, `${FRAME}## Todo list after compaction\n[pending] #1 Needs restoration`);
	assert.equal((await resumed.turn()).message, undefined);
	assert.equal(textOf(await resumed.call({ action: "list" })), "[pending] #1 Needs restoration");
});

test("resuming an empty legacy compacted session keeps the next run's start rule", async () => {
	const manager = SessionManager.inMemory();
	compact(manager);
	const resumed = setup([], manager);
	await resumed.fire("session_start", { reason: "switch" });
	assert.match((await resumed.turn()).message?.content, /^\[From the Jhon shell, not the owner; it does not set the reply language\] ## Todo list\nInside an LDD change/);
	assert.equal((await resumed.turn()).message, undefined);
});

test("a resumed session does not resend the block its branch already carries", async () => {
	const first = setup();
	await first.fire("session_start");
	const { message } = await first.turn();
	const resumed = setup([{ type: "custom_message", customType: "jhon-todo-list", content: message.content, display: false }]);
	await resumed.fire("session_start");
	assert.equal((await resumed.turn()).message, undefined);
});

test("the reminder is a persisted steer message sent after the fourth tool-use turn, with no request-local injection", async () => {
	const s = setup();
	await s.fire("session_start");
	await s.turn();
	await s.tools.get("todo").execute("w", { action: "write", tasks: [{ title: "Implement" }] }, undefined, undefined, s.ctx);
	await s.fire("turn_end", { message: { role: "assistant", content: [{ type: "toolCall", id: "c", name: "todo", arguments: {} }] }, toolResults: [] });
	for (let i = 0; i < 3; i++) await s.fire("turn_end", toolTurn);
	assert.equal(s.sent.length, 0);
	await s.fire("turn_end", toolTurn);
	assert.equal(s.sent.length, 1);
	assert.equal(s.sent[0]!.message.customType, "jhon-todo-reminder");
	assert.equal(s.sent[0]!.message.display, false);
	assert.ok(!("timestamp" in s.sent[0]!.message));
	assert.deepEqual(s.sent[0]!.options, { deliverAs: "steer" });
	assert.equal(s.handlers.has("context"), false, "nothing is injected per request");
});
