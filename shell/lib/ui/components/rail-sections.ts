/**
 * shell/lib/ui/components/rail-sections.ts — the side column's FILES and SESSION
 * sections (T288, S3, S6, S7; T303), in the header style every section
 * shares (panel.ts sectionHeader).
 *
 *   ▾ FILES                    5 uncommitted
 *     +120 −34                 /jhon:changes
 *     M bars.ts  shell/lib/ui        +12 −3
 *     ? notes.md                        +40
 *
 *   ▾ SESSION                      851 turns
 *     spent $30.27 sub over 226h22m
 *     in 2.6M · out 485k
 *     cache 98% hit · 201M read
 *     tools 1050 · 38 failed
 *     agents 3 runs · 126k tok         $0.400
 *     claude-fable-5-2
 *       688 turns · 373M tok      $187.46 sub
 *
 * FILES (named CHANGES before T303: CHANGE above is LDD's unit of work, this
 * is the tree's uncommitted files) draws what lib/ui/conversation/changes-data.ts last
 * read of the session's worktrees; `all committed` when nothing is left to
 * commit. Its command, /jhon:changes, keeps its name.
 *
 * SESSION draws the stats model's totals (lib/ui/session-stats.ts) and only
 * what pi gives: the spend the footer shows (one figure, bars.ts
 * sessionSpend) with its kind, `sub` or `API`, over the span between the
 * session's first and last entries; `in` the input tokens the cache did not
 * serve (its writes included) and the cache's reads apart, so in + read is
 * every input token; the cache's hit rate; tool calls and failures; the
 * sub-agents' runs, tokens and cost (the shell's tasks event gives no
 * more); the model work outside the conversation (summaries, cache warming)
 * as `other calls`, apart from the spend; then two rows per model, its
 * turns, tokens and cost with its kind (pi's registry), the dearest
 * MAX_MODEL_ROWS and `+N more models` with their cost. Nothing where pi
 * gives no number: no span without two timestamps, no kind without one.
 * Pure: data and a width in, rows of exactly that width out. A row of facts
 * gives way from its last fact; a name is cut before its number goes.
 */
import { visibleWidth } from "@earendil-works/pi-tui";
import { clip, glyph, themePainter, type Painter, type Role, type ThemeLike } from "../primitives/index.ts";
import { formatCost, formatTokens } from "./bars.ts";
import { elapsed, indented, sectionHeader, type SectionView } from "../panels/panel.ts";
import { cacheHitPercent, type SessionStats, type UsageTotals } from "../session-stats.ts";
import { inexact, type TreeChanges } from "../conversation/changes-data.ts";
import { sanitizeTerminalText } from "./terminal-theme.ts";

/** The command the FILES section names: the changes view (T288, S7), its name kept (T303). */
export const CHANGES_COMMAND = "/jhon:changes";
/** The file rows FILES shows open, its `… N more` row included. */
export const CHANGES_FILE_ROWS = 4;
/** The models SESSION names, the dearest first; the rest are one `+N more models` row. */
export const MAX_MODEL_ROWS = 3;

interface Run { text: string; role: Role; bold?: boolean }
const run = (text: string, role: Role, bold = false): Run => ({ text, role, bold });
const width = (runs: readonly Run[]) => runs.reduce((n, r) => n + visibleWidth(r.text), 0);
const clean = (text: string) => sanitizeTerminalText(text.replace(/[\r\n\t]/g, " ")).replace(/ +/g, " ").trim();

function paint(p: Painter, runs: readonly Run[]): string {
	return runs.map(({ text, role, bold }) => (!text.trim() ? text : bold ? p.bold(p.fg(role, text)) : p.fg(role, text))).join("");
}

/** Runs cut to cells, the cut run ending in an ellipsis. */
function cut(runs: readonly Run[], cells: number, ascii: boolean): Run[] {
	const out: Run[] = [];
	let used = 0;
	for (const r of runs) {
		const n = visibleWidth(r.text);
		if (used + n <= cells) { out.push(r); used += n; continue; }
		const text = clip(r.text, cells - used, { ascii });
		if (text) out.push({ ...r, text });
		break;
	}
	return out;
}

/** One row of exactly cells: left at the start, right at the end; left is cut before right is dropped. */
function line(p: Painter, left: readonly Run[], right: readonly Run[], cells: number, ascii: boolean): string {
	const r = right.length && width(right) + 1 <= cells ? right : [];
	const room = cells - (r.length ? width(r) + 1 : 0);
	const l = cut(left, room, ascii);
	return paint(p, l) + " ".repeat(Math.max(0, cells - width(l) - width(r))) + paint(p, r);
}

/** Facts joined by dots: as many as fit, from the first; the first is cut when even it does not. */
function facts(p: Painter, parts: readonly Run[][], cells: number, ascii: boolean, right: readonly Run[] = [], sep: Run = run(ascii ? " - " : " · ", "dim")): string {
	const room = cells - (right.length ? width(right) + 1 : 0);
	let shown: Run[] = [];
	for (const part of parts) {
		const next = shown.length ? [...shown, sep, ...part] : [...part];
		if (width(next) > room && shown.length) break;
		shown = next;
	}
	return line(p, shown, right, cells, ascii);
}

/** Facts that read as one sentence (`spent $1.75 API over 2h05m`): joined by a space, giving way from the last. */
const words = (p: Painter, parts: readonly Run[][], cells: number, ascii: boolean): string => facts(p, parts, cells, ascii, [], run(" ", "ink"));

const plural = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

// ---------------------------------------------------------------- FILES

/** `+120 −34`, `+40`, `−3`: the lines, the added ok and the removed bad; `+10382…` when counted from a file's start (L10 A3). */
function lines(added: number, removed: number, ascii: boolean, binary = false, inexactCount = false): Run[] {
	if (binary) return [run("bin", "dim")];
	const out: Run[] = [];
	if (added || !removed) out.push(run(`+${added}${inexactCount ? (ascii ? "~" : "…") : ""}`, "ok"));
	if (removed) out.push(...(out.length ? [run(" ", "ink")] : []), run(`${ascii ? "-" : "−"}${removed}`, "bad"));
	return out;
}

const STATE_ROLE: Record<string, Role> = { M: "warn", A: "ok", "?": "ok", D: "bad", R: "accent", U: "bad" };

/** The FILES section: none outside a worktree; `all committed` with nothing left to commit. */
export function renderChangesSection(trees: readonly TreeChanges[] | undefined, theme: ThemeLike, cells: number, { ascii = false, folded = false, hover }: SectionView & { ascii?: boolean } = {}): string[] {
	if (!trees || !trees.length) return [];
	const p = themePainter(theme);
	const changed = trees.filter((tree) => tree.files.length);
	const files = changed.reduce((n, tree) => n + tree.files.length, 0);
	const header = sectionHeader(theme, cells, "Files", files ? `${files} uncommitted` : "all committed", { folded, hover }, ascii);
	if (!files) return [header];
	const added = changed.reduce((n, tree) => n + tree.added, 0);
	const removed = changed.reduce((n, tree) => n + tree.removed, 0);
	const body = indented(cells, (inner) => {
		const rows = [line(p, lines(added, removed, ascii, false, changed.some((tree) => inexact(tree.files))), [run(CHANGES_COMMAND, "soft")], inner, ascii)];
		if (folded) return rows;
		const listed: Array<{ tree?: TreeChanges; file?: TreeChanges["files"][number] }> = [];
		for (const tree of changed) {
			if (changed.length > 1) listed.push({ tree });
			for (const file of tree.files) listed.push({ file });
		}
		const kept = listed.length <= CHANGES_FILE_ROWS ? listed : listed.slice(0, CHANGES_FILE_ROWS - 1);
		for (const item of kept) {
			if (item.tree) { rows.push(line(p, [run(`${glyph("branch", ascii)} ${clean(item.tree.name)}`, "dim")], [], inner, ascii)); continue; }
			const file = item.file!;
			const shown = file.path.replace(/\/+$/, "");
			const at = shown.lastIndexOf("/");
			const name = clean(at >= 0 ? shown.slice(at + 1) : shown) + (file.folder ? "/" : "");
			const dir = at >= 0 ? clean(shown.slice(0, at)) : "";
			const label = [run(`${file.state} `, STATE_ROLE[file.state] ?? "dim"), run(name, "ink")];
			// The dim binary marker gives way to the filename, unlike line counts.
			// A file not counted yet, or a folder, still shows no count.
			const count = file.uncounted || file.folder ? [] : lines(file.added, file.removed, ascii, file.binary, file.partial);
			const tail = file.binary && width(label) + 1 + width(count) > inner ? [] : count;
			rows.push(line(p, [...label, ...(dir ? [run(`  ${dir}`, "dim")] : [])], tail, inner, ascii));
		}
		if (kept.length < listed.length) rows.push(line(p, [run(`${glyph("ellipsis", ascii)} ${listed.filter((i) => i.file).length - kept.filter((i) => i.file).length} more`, "dim")], [], inner, ascii));
		return rows;
	});
	return [header, ...body];
}

// ---------------------------------------------------------------- SESSION

const sum = (all: Iterable<Readonly<UsageTotals>>): UsageTotals => {
	const t: UsageTotals = { requests: 0, input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cost: 0 };
	for (const u of all) { t.requests += u.requests; t.input += u.input; t.output += u.output; t.cacheRead += u.cacheRead; t.cacheWrite += u.cacheWrite; t.cost += u.cost; }
	return t;
};

/** A model's name as a row says it: its id alone, unless two providers serve the same id. */
function modelNames(keys: readonly string[]): Map<string, string> {
	const id = (key: string) => key.slice(key.indexOf("/") + 1);
	const counts = new Map<string, number>();
	for (const key of keys) counts.set(id(key), (counts.get(id(key)) ?? 0) + 1);
	return new Map(keys.map((key) => [key, (counts.get(id(key)) ?? 0) > 1 ? key : id(key)]));
}

/** Whether the session has spent anything yet. */
export function sessionSpent(stats: SessionStats): boolean {
	return stats.models.size > 0 || stats.toolCalls > 0 || stats.subagents.runs > 0 || stats.other.requests > 0;
}

/** How some model work is paid, as pi's registry says: `sub`, `API`, or undefined when it cannot say. */
export type SpendKind = "sub" | "API";

export interface SessionView extends SectionView {
	ascii?: boolean;
	/** The footer's figure and kind (bars.ts sessionSpend); without it, the models' costs summed and no kind. */
	spend?: { total: number; subscription: boolean };
	/** A model's kind by its `provider/model` key, from pi's registry. */
	kindOf?: (key: string) => SpendKind | undefined;
}

const tokensOf = (u: Readonly<UsageTotals>) => u.input + u.output + u.cacheRead + u.cacheWrite;
const costed = (total: number, kind: SpendKind | undefined) => `${formatCost(total)}${kind ? ` ${kind}` : ""}`;

/** The SESSION section: what the session spent, from what pi gives (T303 e). */
export function renderSessionSection(stats: SessionStats, theme: ThemeLike, cells: number, { ascii = false, folded = false, hover, spend, kindOf }: SessionView = {}): string[] {
	const p = themePainter(theme);
	const models = sum(stats.models.values());
	const header = sectionHeader(theme, cells, "Session", models.requests > 0 ? plural(models.requests, "turn") : undefined, { folded, hover }, ascii);
	if (folded) return [header];
	const body = indented(cells, (inner) => {
		if (!sessionSpent(stats)) return [line(p, [run("nothing spent yet", "dim")], [], inner, ascii)];
		const rows: string[] = [];
		const kind = (key: string): SpendKind | undefined => { try { return kindOf?.(key); } catch { return undefined; } };
		// The spend: the footer's figure and kind, over the span pi's timestamps give.
		const total = spend ? spend.total : models.cost;
		const spent: Run[] = [run("spent ", "dim"), run(costed(total, spend ? (spend.subscription ? "sub" : "API") : undefined), "ink")];
		const span = stats.span && stats.span.to > stats.span.from ? [[run("over ", "dim"), run(elapsed(stats.span.to - stats.span.from), "ink")]] : [];
		if (models.requests > 0 || total > 0) rows.push(words(p, [spent, ...span], inner, ascii));
		// Input the cache did not serve, and its reads apart: in + read is every input token.
		const fresh = models.input + models.cacheWrite;
		if (fresh || models.output) rows.push(facts(p, [[run("in ", "dim"), run(formatTokens(fresh), "ink")], [run("out ", "dim"), run(formatTokens(models.output), "ink")]], inner, ascii));
		const cache = cacheHitPercent(models);
		if (cache !== undefined) rows.push(facts(p, [[run("cache ", "dim"), run(`${cache}% hit`, "ink")], [run(formatTokens(models.cacheRead), "ink"), run(" read", "dim")]], inner, ascii));
		if (stats.toolCalls) rows.push(facts(p, [[run("tools ", "dim"), run(String(stats.toolCalls), "ink")], ...(stats.toolFailures ? [[run(`${stats.toolFailures} failed`, "bad")]] : [])], inner, ascii));
		const agents = stats.subagents;
		if (agents.runs > 0) rows.push(facts(p, [[run("agents ", "dim"), run(plural(agents.runs, "run"), "ink")], ...(agents.tokens ? [[run(formatTokens(agents.tokens), "ink"), run(" tok", "dim")]] : [])], inner, ascii, agents.cost > 0 ? [run(formatCost(agents.cost), "ink")] : []));
		const other = stats.other;
		if (other.requests > 0) rows.push(facts(p, [[run("other calls ", "dim"), run(String(other.requests), "ink")], [run(formatTokens(tokensOf(other)), "ink"), run(" tok", "dim")]], inner, ascii, other.cost > 0 ? [run(formatCost(other.cost), "ink")] : []));
		// Two rows per model, the dearest first (then the most tokens); the rest in one row.
		const names = modelNames([...stats.models.keys()]);
		const ranked = [...stats.models.entries()].sort((a, b) => b[1].cost - a[1].cost || tokensOf(b[1]) - tokensOf(a[1]));
		const shown = ranked.length <= MAX_MODEL_ROWS ? ranked : ranked.slice(0, MAX_MODEL_ROWS);
		for (const [key, u] of shown) {
			rows.push(line(p, [run(names.get(key)!, "soft")], [], inner, ascii));
			rows.push(facts(p, [[run("  ", "ink"), run(plural(u.requests, "turn"), "ink")], [run(formatTokens(tokensOf(u)), "ink"), run(" tok", "dim")]], inner, ascii, u.cost > 0 || kind(key) ? [run(costed(u.cost, kind(key)), "ink")] : []));
		}
		if (shown.length < ranked.length) {
			const rest = ranked.slice(shown.length);
			rows.push(line(p, [run(`+${rest.length} more models`, "dim")], [run(formatCost(rest.reduce((n, [, u]) => n + u.cost, 0)), "ink")], inner, ascii));
		}
		return rows;
	});
	return [header, ...body];
}
