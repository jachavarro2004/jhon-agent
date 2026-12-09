/**
 * The session's stats and the last answer's rates (T288 S1, S5, S6;
 * lib/ui/session-stats.ts): what the session spent, by model, outside the
 * conversation and on its sub-agents; its tool calls and failures; and the
 * right end of the idle line, each part only when pi measured it.
 *
 *   cd shell && node --experimental-strip-types --test test/ui/session-stats.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { answerRates, cacheHitPercent, createSessionStats } from "../../lib/ui/session-stats.ts";

const usage = (input: number, output: number, cacheRead: number, cacheWrite: number, cost: number) => ({ input, output, cacheRead, cacheWrite, totalTokens: input + output + cacheRead + cacheWrite, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: cost } });
const assistant = (timestamp: number, extra: Record<string, unknown> = {}) => ({ role: "assistant", provider: "anthropic", model: "claude-opus-5-5", content: [], stopReason: "stop", timestamp, usage: usage(900, 610, 9100, 0, 0.01025), ...extra });
const near = (value: number, expected: number) => assert.ok(Math.abs(value - expected) < 1e-9, `${value} is not ${expected}`);
const delta = (timestamp: number) => ({ message: { role: "assistant", timestamp, content: [] }, assistantMessageEvent: { type: "text_delta", contentIndex: 0, delta: "x" } });

/** One request of an answer: it starts at `at`, its first token comes `first` ms later, it ends `duration` ms after its start. */
function request(stats: ReturnType<typeof createSessionStats>, clock: { now: number }, at: number, first: number | undefined, duration: number | undefined, extra: Record<string, unknown> = {}) {
	clock.now = at;
	stats.messageStart({ role: "assistant", timestamp: at, content: [] });
	if (first !== undefined) {
		clock.now = at + first;
		stats.messageUpdate(delta(at));
		clock.now = at + first + 5;
		stats.messageUpdate(delta(at));
	}
	clock.now = at + (duration ?? 0);
	stats.messageEnd(assistant(at, { ...(duration !== undefined ? { durationMs: duration } : {}), ...extra }));
}

test("the last answer's rates read as S6 quotes them: time, requests, tok/s, first token, cache and cost", () => {
	const clock = { now: 0 };
	const stats = createSessionStats({ now: () => clock.now });
	stats.agentStart();
	// Four requests: each streams 610 tokens over 10 s after its first token; the first one's came 1.4 s after it started.
	request(stats, clock, 0, 1400, 11_400);
	request(stats, clock, 12_000, 2000, 12_000);
	request(stats, clock, 25_000, 500, 10_500);
	request(stats, clock, 26_000, 1000, 11_000);
	clock.now = 38_000;
	stats.agentEnd();
	assert.deepEqual(stats.rates(), ["38s", "4 requests", "61 tok/s", "first 1.4s", "cache 91%", "$0.041"]);
	assert.equal(stats.current().last?.requests, 4);
});

test("each part shows only when pi measured it", () => {
	const clock = { now: 0 };
	const stats = createSessionStats({ now: () => clock.now });
	const answer = (run: () => void, end: number) => { clock.now = 0; stats.agentStart(); run(); clock.now = end; stats.agentEnd(); return stats.rates(); };
	// No durationMs (a legacy or deferred message) and no streamed token: no tok/s, no first token.
	assert.deepEqual(answer(() => request(stats, clock, 0, undefined, undefined), 3000), ["3s", "1 request", "cache 91%", "$0.010"]);
	// No cache read or written: no cache share; no cost: no money.
	assert.deepEqual(answer(() => request(stats, clock, 0, 300, 2300, { usage: usage(1000, 400, 0, 0, 0) }), 2500), ["2s", "1 request", "200 tok/s", "first 0.3s"]);
	// A first token the answer's first request did not measure is not taken from a later one.
	assert.deepEqual(answer(() => { request(stats, clock, 0, undefined, 2000); request(stats, clock, 2000, 700, 3000); }, 5000).filter((part) => part.startsWith("first")), []);
	// A stream too short to time (under 250 ms after the first token) gives no rate.
	assert.deepEqual(answer(() => request(stats, clock, 0, 900, 1000), 1000).filter((part) => part.endsWith("tok/s")), []);
	// A first token at or after the message's end, or before its start, is no measurement.
	assert.deepEqual(answer(() => request(stats, clock, 5000, 2000, 1000), 8000).filter((part) => part.startsWith("first") || part.endsWith("tok/s")), []);
});

test("nothing when the last answer has no usage, whatever came before it", () => {
	const clock = { now: 0 };
	const stats = createSessionStats({ now: () => clock.now });
	stats.agentStart();
	request(stats, clock, 0, 400, 2400);
	clock.now = 3000;
	stats.agentEnd();
	assert.equal(stats.rates().length, 6);
	// Aborted before any reply: an assistant message with no tokens.
	stats.agentStart();
	clock.now = 4000;
	stats.messageEnd(assistant(3000, { usage: usage(0, 0, 0, 0, 0), stopReason: "aborted" }));
	stats.agentEnd();
	assert.deepEqual(stats.rates(), []);
	// And none before any answer ended.
	assert.deepEqual(createSessionStats().rates(), []);
	assert.deepEqual(answerRates(undefined), []);
});

test("the session's totals fold its entries once: per model, the model work outside the conversation, tool calls and failures", () => {
	const entries: unknown[] = [
		{ type: "message", message: { role: "user", content: "hi", timestamp: 1 } },
		{ type: "message", message: assistant(2, { usage: usage(1000, 200, 3000, 500, 0.5) }) },
		{ type: "message", message: { role: "toolResult", toolCallId: "a", toolName: "bash", content: [], isError: false, timestamp: 3 } },
		{ type: "message", message: { role: "toolResult", toolCallId: "b", toolName: "read", content: [], isError: true, timestamp: 4 } },
		{ type: "message", message: assistant(5, { provider: "openai", model: "gpt-6", usage: usage(100, 50, 0, 0, 0.25) }) },
		{ type: "usage", kind: "cache_warm", provider: "anthropic", model: "claude-opus-5-5", usage: usage(0, 0, 50_000, 0, 0.015) },
		{ type: "compaction", summary: "s", firstKeptEntryId: "x", tokensBefore: 9, usage: usage(4000, 300, 0, 0, 0.1) },
		{ type: "message", message: { role: "toolResult", toolCallId: "c", toolName: "codemode", content: [], isError: false, timestamp: 6, usage: usage(10, 5, 0, 0, 0.002) } },
	];
	let id = "s1";
	let reads = 0;
	const manager = { getSessionId: () => id, getEntryCount: () => entries.length, getEntries: () => { reads += 1; return [...entries]; } };
	const stats = createSessionStats();
	stats.sync(manager);
	const s = stats.current();
	assert.deepEqual([...s.models.entries()], [
		["anthropic/claude-opus-5-5", { requests: 1, input: 1000, output: 200, cacheRead: 3000, cacheWrite: 500, cost: 0.5 }],
		["openai/gpt-6", { requests: 1, input: 100, output: 50, cacheRead: 0, cacheWrite: 0, cost: 0.25 }],
	]);
	const { cost, ...other } = s.other;
	assert.deepEqual(other, { requests: 3, input: 4010, output: 305, cacheRead: 50_000, cacheWrite: 0 }, "cache warming, a compaction's summary and a tool's own model call");
	near(cost, 0.117);
	assert.deepEqual([s.toolCalls, s.toolFailures], [3, 1]);
	assert.equal(cacheHitPercent(s.models.get("anthropic/claude-opus-5-5")!), 67, "3000 read of 4500 in");
	assert.equal(cacheHitPercent(s.models.get("openai/gpt-6")!), undefined, "no cache read or written: not measured");
	// Unmoved, it reads nothing; new entries are added once.
	stats.sync(manager);
	assert.equal(reads, 1, "the count unchanged: no read");
	entries.push({ type: "message", message: { role: "toolResult", toolCallId: "d", toolName: "bash", content: [], isError: true, timestamp: 7 } });
	stats.sync(manager);
	stats.sync(manager);
	assert.deepEqual([stats.current().toolCalls, stats.current().toolFailures, reads], [4, 2, 2]);
	// Another session starts from nothing.
	id = "s2";
	entries.length = 0;
	stats.sync(manager);
	assert.deepEqual([stats.current().models.size, stats.current().toolCalls, stats.current().other.cost], [0, 0, 0]);
});

test("answers and their active time are this shell's, measured from start to end", () => {
	const clock = { now: 1000 };
	const stats = createSessionStats({ now: () => clock.now });
	stats.agentStart();
	clock.now = 4000;
	stats.agentEnd();
	stats.agentEnd();
	stats.agentStart();
	clock.now = 10_000;
	stats.agentEnd();
	assert.deepEqual([stats.current().answers, stats.current().activeMs], [2, 9000], "an end with no start counts nothing");
});

test("sub-agents: each run counted once, its tokens and cost the latest it reported, finished ones kept", () => {
	const stats = createSessionStats();
	stats.subagents({ tasks: [{ id: "agent-1", kind: "agent", tokens: 100, cost: 0.01 }, { id: "job-1", kind: "command", label: "npm test" }], finished: [] });
	stats.subagents({ tasks: [{ id: "agent-1", kind: "agent", tokens: 900, cost: 0.05 }, { id: "agent-2", kind: "agent", tokens: 50 }], finished: [] });
	// agent-1 ended a minute ago: the event no longer lists it, the session still spent it.
	stats.subagents({ tasks: [], finished: [{ id: "agent-2", kind: "agent", tokens: 70, cost: 0.002 }] });
	stats.subagents({ tasks: [], finished: [] });
	const { runs, tokens, cost } = stats.current().subagents;
	assert.deepEqual([runs, tokens], [2, 970]);
	near(cost, 0.052);
	stats.reset();
	assert.deepEqual(stats.current().subagents, { runs: 0, tokens: 0, cost: 0 });
});

test("T303: the session's span runs from its header's start (or its first entry) to its last entry, by pi's timestamps; none without two", () => {
	const stats = createSessionStats();
	const at = (iso: string | undefined) => ({ type: "custom", ...(iso ? { timestamp: iso } : {}) });
	const entries = [at("2026-11-30T10:05:00.000Z"), at(undefined), at("not a time"), at("2026-11-30T11:00:00.000Z")];
	stats.sync({ getSessionId: () => "s", getEntries: () => entries, getHeader: () => ({ type: "session", timestamp: "2026-11-30T10:00:00.000Z" }) });
	assert.deepEqual(stats.current().span, { from: Date.parse("2026-11-30T10:00:00.000Z"), to: Date.parse("2026-11-30T11:00:00.000Z") });
	const bare = createSessionStats();
	bare.sync({ getSessionId: () => "s", getEntries: () => [at(undefined)] });
	assert.equal(bare.current().span, undefined, "no timestamp: no span");
	// Another session starts it over.
	stats.sync({ getSessionId: () => "t", getEntries: () => [at("2026-12-01T09:00:00.000Z")] });
	assert.deepEqual(stats.current().span, { from: Date.parse("2026-12-01T09:00:00.000Z"), to: Date.parse("2026-12-01T09:00:00.000Z") });
});
