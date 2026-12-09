/**
 * The idle line's rates in the running shell (T288 S5, S6): pi's events feed
 * lib/ui/session-stats.ts, and the working line draws what it holds, with no
 * read of the session per frame.
 *
 *   cd shell && node --experimental-strip-types --test test/ui/session-stats-shell.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { prompt, session, shell } from "../support/shell-harness.ts";
import { stripAnsi } from "../../lib/ui/components/terminal-theme.ts";

const usage = (input: number, output: number, cacheRead: number, cacheWrite: number, cost: number) => ({ input, output, cacheRead, cacheWrite, totalTokens: input + output + cacheRead + cacheWrite, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: cost } });
const assistant = (timestamp: number, extra: Record<string, unknown> = {}) => ({ role: "assistant", provider: "anthropic", model: "claude-opus-5-5", content: [], stopReason: "stop", timestamp, usage: usage(900, 610, 9100, 0, 0.01025), ...extra });
const delta = (timestamp: number) => ({ message: { role: "assistant", timestamp, content: [] }, assistantMessageEvent: { type: "text_delta", contentIndex: 0, delta: "x" } });

test("the idle line's right end shows the last answer's rates, drawn from memory: no session read per frame (S5)", async () => {
	const clock = { now: 0 };
	const s = shell({}, { now: () => clock.now });
	let reads = 0;
	const entries: unknown[] = [];
	const { ctx, ui } = session({ entries });
	const manager = ctx.sessionManager as unknown as { getEntries(): unknown[]; getEntryCount(): number };
	manager.getEntries = () => { reads += 1; return [...entries]; };
	manager.getEntryCount = () => entries.length;
	const editor = prompt(s, ctx, ui);
	const line = () => stripAnsi(editor.render(120)[0]!);
	assert.match(line(), /^ 力 ready for you +$/, "before any answer: nothing at the right end");
	await s.fire("agent_start", ctx, {});
	await s.fire("message_start", ctx, { message: { role: "assistant", timestamp: 0, content: [] } });
	clock.now = 1400;
	await s.fire("message_update", ctx, delta(0));
	clock.now = 11_400;
	const message = assistant(0, { durationMs: 11_400 });
	await s.fire("message_end", ctx, { message });
	entries.push({ type: "message", message });
	assert.doesNotMatch(line(), /requests?|tok\/s/, "while it works, the line says what it does");
	clock.now = 38_000;
	await s.fire("agent_end", ctx, { messages: [] });
	await s.fire("agent_settled", ctx, { aborted: false });
	assert.match(line(), /^ 力 ready for you +38s · 1 request · 61 tok\/s · first 1\.4s · cache 91% · \$0\.010 $/);
	const before = reads;
	for (let i = 0; i < 50; i++) editor.render(120);
	assert.equal(reads, before, "fifty frames read the session no more");
	// A narrow line keeps what fits, from the left.
	assert.match(stripAnsi(editor.render(50)[0]!), /^ 力 ready for you +38s · 1 request · 61 tok\/s $/);
});
