/**
 * shell/lib/ui/session-stats.ts — what the session spent and how its last
 * answer ran (T288 S1, S5, S6).
 *
 *    力 ready for you      38s · 4 requests · 61 tok/s · first 1.4s · cache 91% · $0.041
 *
 * Two readings, each kept in memory and moved only at pi's events, never per
 * frame (S5: no process and no file read per render):
 *
 * - The session's totals fold its entries (sync, at message_end, turn_end,
 *   agent_end and session_start): per model its requests, tokens in, out,
 *   read from and written to the cache, and cost (each assistant message's
 *   usage); the model work outside the conversation (pi's usage entries such
 *   as cache warming, the summaries of a compaction or a branch, a tool's own
 *   model calls); the tool calls and how many failed. Entries are appended,
 *   so a sync folds only those it has not seen, and reads nothing when their
 *   count has not moved.
 * - The last answer, from agent_start to agent_end, from the events: its
 *   time, its requests and their usage, the first request's time to its
 *   first streamed token (the message's timestamp is the request's start; the
 *   first text, thinking or tool-call delta its first token), and the output
 *   tokens over the time they streamed (first token to the response's end,
 *   pi's durationMs), for the requests where both were measured.
 *
 * The session's span (T303): the time from its first entry to its last, by
 * the timestamps pi writes on each entry (the header's when the manager
 * gives it), idle time included; none without two of them.
 *
 * Sub-agents add theirs through the shell's tasks event (each run once, its
 * latest tokens and cost). Answers and their active time are this shell's:
 * a resumed session's earlier answers were not timed here.
 *
 * No number where pi does not measure it: tok/s only from a measured stream
 * of at least MIN_STREAM_MS, the first token only from the answer's first
 * request, the cache share only when something was read or written, the
 * cost only when not zero; nothing at all when the last answer has no usage.
 * pi 1.5.2's and 1.7.0's messages both carry usage, timestamp and (an
 * optional) durationMs; each is read as optional all the same.
 */
import { formatCost } from "./components/bars.ts";
import { elapsed } from "./panels/panel.ts";

/** What some model work spent: its requests, the tokens in, out, read from and written to the cache, and its cost. */
export interface UsageTotals {
	requests: number;
	input: number;
	output: number;
	cacheRead: number;
	cacheWrite: number;
	cost: number;
}

/** The last answer: its time, what its requests spent, its first token and how fast it streamed. */
export interface AnswerStats extends UsageTotals {
	durationMs: number;
	/** The answer's first request's time to its first streamed token, when measured. */
	firstTokenMs?: number;
	/** Output tokens, and the ms they streamed in, over the requests where both are measured. */
	streamedOutput: number;
	streamMs: number;
}

export interface SessionStats {
	/** Per model (`provider/model`), in the order of first use: the assistant requests. */
	readonly models: ReadonlyMap<string, Readonly<UsageTotals>>;
	/** The model work outside the conversation: usage entries (cache warming), the summaries, a tool's own model calls. */
	readonly other: Readonly<UsageTotals>;
	readonly toolCalls: number;
	readonly toolFailures: number;
	/** The answers this shell saw end, and the time they ran. */
	readonly answers: number;
	readonly activeMs: number;
	/** The session's first and last entry times, ms since the epoch (its header's start when given); none without both. */
	readonly span?: Readonly<{ from: number; to: number }>;
	/** The session's sub-agent runs, their tokens and their cost. */
	readonly subagents: Readonly<{ runs: number; tokens: number; cost: number }>;
	/** The last answer that ended. */
	readonly last?: Readonly<AnswerStats>;
}

/** A stream shorter than this after its first token gives no rate. */
export const MIN_STREAM_MS = 250;

const finite = (value: unknown): value is number => typeof value === "number" && Number.isFinite(value);
const count = (value: unknown): number => (finite(value) && value > 0 ? value : 0);
const empty = (): UsageTotals => ({ requests: 0, input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cost: 0 });
type Usage = { input?: unknown; output?: unknown; cacheRead?: unknown; cacheWrite?: unknown; cost?: { total?: unknown } };

/** A usage that holds some tokens; undefined for none (an aborted or failed request). */
function measured(value: unknown): Usage | undefined {
	if (!value || typeof value !== "object") return undefined;
	const usage = value as Usage;
	return count(usage.input) + count(usage.output) + count(usage.cacheRead) + count(usage.cacheWrite) > 0 ? usage : undefined;
}

function add(into: UsageTotals, usage: Usage): void {
	into.requests += 1;
	into.input += count(usage.input);
	into.output += count(usage.output);
	into.cacheRead += count(usage.cacheRead);
	into.cacheWrite += count(usage.cacheWrite);
	into.cost += count(usage.cost?.total);
}

/** The share of the tokens in that the cache served, percent; undefined when nothing was read from it or written to it. */
export function cacheHitPercent(usage: Pick<UsageTotals, "input" | "cacheRead" | "cacheWrite">): number | undefined {
	const total = usage.input + usage.cacheRead + usage.cacheWrite;
	if (usage.cacheRead + usage.cacheWrite <= 0 || total <= 0) return undefined;
	return Math.round((100 * usage.cacheRead) / total);
}

/** `1.4s` under ten seconds, `12s` from there on. */
const seconds = (ms: number): string => (ms < 10_000 ? `${(ms / 1000).toFixed(1)}s` : `${Math.round(ms / 1000)}s`);

/** The idle line's parts for an answer, each only when measured; none when it has no usage. */
export function answerRates(answer: Readonly<AnswerStats> | undefined): string[] {
	if (!answer || answer.requests === 0) return [];
	const parts = [elapsed(answer.durationMs), `${answer.requests} ${answer.requests === 1 ? "request" : "requests"}`];
	if (answer.streamMs >= MIN_STREAM_MS && answer.streamedOutput > 0) parts.push(`${Math.round(answer.streamedOutput / (answer.streamMs / 1000))} tok/s`);
	if (answer.firstTokenMs !== undefined) parts.push(`first ${seconds(answer.firstTokenMs)}`);
	const cache = cacheHitPercent(answer);
	if (cache !== undefined) parts.push(`cache ${cache}%`);
	if (answer.cost > 0) parts.push(formatCost(answer.cost));
	return parts;
}

/** The slice of pi's session manager a sync reads. */
export interface StatsSession {
	getSessionId(): string;
	getEntries(): readonly unknown[];
	/** pi's count without a copy; without it, every sync copies the entries. */
	getEntryCount?(): number;
	/** pi's session header: its start time. */
	getHeader?(): unknown;
}

export interface SessionStatsTracker {
	/** Forgets everything: a new session. */
	reset(): void;
	/** Folds the entries the tracker has not seen; another session's id starts it over. */
	sync(manager: StatsSession): void;
	agentStart(): void;
	/** pi's message_start: an assistant message is a request starting to stream. */
	messageStart(message: unknown): void;
	/** pi's message_update: its first delta is the request's first token. */
	messageUpdate(event: unknown): void;
	/** pi's message_end: an assistant message's usage and timing join the answer. */
	messageEnd(message: unknown): void;
	agentEnd(): void;
	/** The shell's tasks event: each sub-agent's latest tokens and cost. */
	subagents(event: unknown): void;
	current(): SessionStats;
	/** The idle line's parts for the last answer, computed when it ended. */
	rates(): readonly string[];
	/** Moves whenever a total does: what a section's digest reads instead of the totals. */
	revision(): number;
}

export function createSessionStats(options: { now?: () => number } = {}): SessionStatsTracker {
	const now = options.now ?? Date.now;
	let models = new Map<string, UsageTotals>();
	let other = empty();
	let toolCalls = 0;
	let toolFailures = 0;
	let answers = 0;
	let activeMs = 0;
	let agents = new Map<string, { tokens: number; cost: number }>();
	let last: AnswerStats | undefined;
	let shown: readonly string[] = [];
	let session: string | undefined;
	let seen = 0;
	let from: number | undefined;
	let to: number | undefined;
	// The answer under way, and the request streaming now.
	let run: (AnswerStats & { startedAt: number }) | undefined;
	let firstAt: number | undefined;
	let revision = 0;

	/** An entry's or the header's time: pi writes it as an ISO string. */
	const timeOf = (value: unknown): number | undefined => {
		const at = (value as { timestamp?: unknown } | undefined)?.timestamp;
		const ms = typeof at === "string" ? Date.parse(at) : Number.NaN;
		return Number.isFinite(ms) ? ms : undefined;
	};
	const fold = (entry: unknown) => {
		if (!entry || typeof entry !== "object") return;
		const at = timeOf(entry);
		if (at !== undefined) { from = from === undefined ? at : Math.min(from, at); to = to === undefined ? at : Math.max(to, at); }
		const e = entry as { type?: unknown; message?: { role?: unknown; provider?: unknown; model?: unknown; usage?: unknown; isError?: unknown }; usage?: unknown };
		if (e.type === "message" && e.message && typeof e.message === "object") {
			const message = e.message;
			if (message.role === "assistant") {
				const usage = measured(message.usage);
				if (!usage) return;
				const key = `${typeof message.provider === "string" ? message.provider : "?"}/${typeof message.model === "string" ? message.model : "?"}`;
				let totals = models.get(key);
				if (!totals) models.set(key, (totals = empty()));
				add(totals, usage);
			} else if (message.role === "toolResult") {
				toolCalls += 1;
				if (message.isError === true) toolFailures += 1;
				const usage = measured(message.usage);
				if (usage) add(other, usage);
			}
			return;
		}
		// pi's usage entries (cache warming) and the summaries' own model calls.
		if (e.type === "usage" || e.type === "compaction" || e.type === "branch_summary") {
			const usage = measured(e.usage);
			if (usage) add(other, usage);
		}
	};

	const totalsReset = () => {
		models = new Map();
		other = empty();
		toolCalls = 0;
		toolFailures = 0;
		seen = 0;
		from = undefined;
		to = undefined;
	};

	const reset = () => {
		totalsReset();
		answers = 0;
		activeMs = 0;
		agents = new Map();
		last = undefined;
		shown = [];
		session = undefined;
		run = undefined;
		firstAt = undefined;
		revision++;
	};

	return {
		reset,
		sync(manager) {
			let id: string;
			try { id = manager.getSessionId(); } catch { return; }
			if (session !== undefined && id !== session) reset();
			session = id;
			const known = typeof manager.getEntryCount === "function" ? manager.getEntryCount() : undefined;
			if (known !== undefined && known === seen) return;
			const entries = manager.getEntries();
			// Fewer than seen: not the same list any more; fold it again.
			if (entries.length < seen) totalsReset();
			if (seen === 0 && typeof manager.getHeader === "function") {
				try { const start = timeOf(manager.getHeader()); if (start !== undefined) from = from === undefined ? start : Math.min(from, start); } catch { /* No header: the first entry starts it. */ }
			}
			for (let i = seen; i < entries.length; i++) fold(entries[i]);
			if (entries.length !== seen) revision++;
			seen = entries.length;
		},
		agentStart() {
			run = { ...empty(), durationMs: 0, streamedOutput: 0, streamMs: 0, startedAt: now() };
			firstAt = undefined;
		},
		messageStart(message) {
			if ((message as { role?: unknown } | undefined)?.role === "assistant") firstAt = undefined;
		},
		messageUpdate(event) {
			const type = (event as { assistantMessageEvent?: { type?: unknown } } | undefined)?.assistantMessageEvent?.type;
			if (firstAt === undefined && typeof type === "string" && type.endsWith("_delta")) firstAt = now();
		},
		messageEnd(message) {
			const m = message as { role?: unknown; usage?: unknown; timestamp?: unknown; durationMs?: unknown } | undefined;
			if (m?.role !== "assistant") return;
			const first = firstAt;
			firstAt = undefined;
			const usage = run && measured(m.usage);
			if (!run || !usage) return;
			add(run, usage);
			// The first token, from the request's start; a time outside the request is no measurement.
			const ttft = first !== undefined && finite(m.timestamp) ? first - m.timestamp : undefined;
			const duration = finite(m.durationMs) ? m.durationMs : undefined;
			const valid = ttft !== undefined && ttft >= 0 && (duration === undefined || ttft < duration) ? ttft : undefined;
			if (run.requests === 1 && valid !== undefined) run.firstTokenMs = valid;
			if (valid !== undefined && duration !== undefined) {
				run.streamMs += duration - valid;
				run.streamedOutput += count(usage.output);
			}
		},
		agentEnd() {
			if (!run) return;
			const { startedAt, ...answer } = run;
			answer.durationMs = Math.max(0, now() - startedAt);
			// A stream under the floor is no rate; neither counts toward one.
			if (answer.streamMs < MIN_STREAM_MS) { answer.streamMs = 0; answer.streamedOutput = 0; }
			last = answer;
			shown = answerRates(answer);
			answers += 1;
			activeMs += answer.durationMs;
			revision++;
			run = undefined;
			firstAt = undefined;
		},
		subagents(event) {
			const e = event as { tasks?: unknown; finished?: unknown } | undefined;
			const list = [...(Array.isArray(e?.tasks) ? e.tasks : []), ...(Array.isArray(e?.finished) ? e.finished : [])];
			for (const task of list as Array<{ id?: unknown; kind?: unknown; tokens?: unknown; cost?: unknown }>) {
				if (task?.kind !== "agent" || typeof task.id !== "string") continue;
				const known = agents.get(task.id);
				const next = { tokens: Math.max(known?.tokens ?? 0, count(task.tokens)), cost: Math.max(known?.cost ?? 0, count(task.cost)) };
				if (known?.tokens === next.tokens && known.cost === next.cost) continue;
				agents.set(task.id, next);
				revision++;
			}
		},
		current() {
			let tokens = 0;
			let cost = 0;
			for (const agent of agents.values()) { tokens += agent.tokens; cost += agent.cost; }
			return { models, other, toolCalls, toolFailures, answers, activeMs, ...(from !== undefined && to !== undefined ? { span: { from, to } } : {}), subagents: { runs: agents.size, tokens, cost }, ...(last ? { last } : {}) };
		},
		rates: () => shown,
		revision: () => revision,
	};
}
