/**
 * shell/lib/ui/rail-sections.ts — the side column's CHANGES and SESSION
 * sections (T288, S3, S6, S7), in the header style every section shares
 * (panel.ts sectionHeader).
 *
 *   ▾ CHANGES                        5 files
 *     +120 −34                 /jhon:changes
 *     M bars.ts  shell/lib/ui        +12 −3
 *     ? notes.md                        +40
 *
 *   ▾ SESSION                      14m active
 *     12 turns · 3 answers
 *     in 1.2M · out 34k
 *     cache 91% · read 980k
 *     tools 48 · 2 failed
 *     claude-opus-5-5                  $1.20
 *     sub-agents 3 · 120k              $0.40
 *
 * CHANGES draws what lib/ui/changes-data.ts last read of the session's
 * worktrees; SESSION the stats model's totals (lib/ui/session-stats.ts), with
 * nothing the footer already says (the total cost, the context, the model):
 * at most MAX_COST_ROWS rows of cost, per model and for the sub-agents.
 * Pure: data and a width in, rows of exactly that width out. A row of facts
 * gives way from its last fact; a name is cut before its number goes.
 */
import { visibleWidth } from "@earendil-works/pi-tui";
import { clip, glyph, themePainter, type Painter, type Role, type ThemeLike } from "./primitives/index.ts";
import { formatCost, formatTokens } from "./bars.ts";
import { elapsed, indented, sectionHeader, type SectionView } from "./panel.ts";
import { cacheHitPercent, type SessionStats, type UsageTotals } from "./session-stats.ts";
import { inexact, type TreeChanges } from "./changes-data.ts";
import { sanitizeTerminalText } from "./terminal-theme.ts";

/** The command the CHANGES section names: the changes view (T288, S7). */
export const CHANGES_COMMAND = "/jhon:changes";
/** The file rows CHANGES shows open, its `… N more` row included. */
export const CHANGES_FILE_ROWS = 4;
/** SESSION's rows of cost: per model, the sub-agents, the rest summed. */
export const MAX_COST_ROWS = 3;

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
function facts(p: Painter, parts: readonly Run[][], cells: number, ascii: boolean, right: readonly Run[] = []): string {
	const sep = run(ascii ? " - " : " · ", "dim");
	const room = cells - (right.length ? width(right) + 1 : 0);
	let shown: Run[] = [];
	for (const part of parts) {
		const next = shown.length ? [...shown, sep, ...part] : [...part];
		if (width(next) > room && shown.length) break;
		shown = next;
	}
	return line(p, shown, right, cells, ascii);
}

const plural = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

// ---------------------------------------------------------------- CHANGES

/** `+120 −34`, `+40`, `−3`: the lines, the added ok and the removed bad; `+10382…` when counted from a file's start (L10 A3). */
function lines(added: number, removed: number, ascii: boolean, binary = false, inexactCount = false): Run[] {
	if (binary) return [run("bin", "dim")];
	const out: Run[] = [];
	if (added || !removed) out.push(run(`+${added}${inexactCount ? (ascii ? "~" : "…") : ""}`, "ok"));
	if (removed) out.push(...(out.length ? [run(" ", "ink")] : []), run(`${ascii ? "-" : "−"}${removed}`, "bad"));
	return out;
}

const STATE_ROLE: Record<string, Role> = { M: "warn", A: "ok", "?": "ok", D: "bad", R: "accent", U: "bad" };

/** The CHANGES section: none outside a worktree; `clean` with nothing changed. */
export function renderChangesSection(trees: readonly TreeChanges[] | undefined, theme: ThemeLike, cells: number, { ascii = false, folded = false, hover }: SectionView & { ascii?: boolean } = {}): string[] {
	if (!trees || !trees.length) return [];
	const p = themePainter(theme);
	const changed = trees.filter((tree) => tree.files.length);
	const files = changed.reduce((n, tree) => n + tree.files.length, 0);
	const header = sectionHeader(theme, cells, "Changes", files ? plural(files, "file") : "clean", { folded, hover }, ascii);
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
			// A file not counted yet, or a folder, shows no count.
			const count = file.uncounted || file.folder ? [] : lines(file.added, file.removed, ascii, file.binary, file.partial);
			rows.push(line(p, [run(`${file.state} `, STATE_ROLE[file.state] ?? "dim"), run(name, "ink"), ...(dir ? [run(`  ${dir}`, "dim")] : [])], count, inner, ascii));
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

/** The SESSION section: the stats model's totals, none of the footer's. */
export function renderSessionSection(stats: SessionStats, theme: ThemeLike, cells: number, { ascii = false, folded = false, hover }: SectionView & { ascii?: boolean } = {}): string[] {
	const p = themePainter(theme);
	const header = sectionHeader(theme, cells, "Session", stats.activeMs > 0 ? `${elapsed(stats.activeMs)} active` : undefined, { folded, hover }, ascii);
	if (folded) return [header];
	const body = indented(cells, (inner) => {
		if (!sessionSpent(stats)) return [line(p, [run("nothing spent yet", "dim")], [], inner, ascii)];
		const all = sum([...stats.models.values(), stats.other]);
		const turns = sum(stats.models.values()).requests;
		const rows: string[] = [];
		rows.push(facts(p, [[run(plural(turns, "turn"), "ink")], ...(stats.answers ? [[run(plural(stats.answers, "answer"), "dim")]] : [])], inner, ascii));
		const tokensIn = all.input + all.cacheRead + all.cacheWrite;
		if (tokensIn || all.output) rows.push(facts(p, [[run("in ", "dim"), run(formatTokens(tokensIn), "ink")], [run("out ", "dim"), run(formatTokens(all.output), "ink")]], inner, ascii));
		const cache = cacheHitPercent(all);
		if (cache !== undefined) rows.push(facts(p, [[run("cache ", "dim"), run(`${cache}%`, "ink")], [run("read ", "dim"), run(formatTokens(all.cacheRead), "ink")]], inner, ascii));
		if (stats.toolCalls) rows.push(facts(p, [[run("tools ", "dim"), run(String(stats.toolCalls), "ink")], ...(stats.toolFailures ? [[run(`${stats.toolFailures} failed`, "bad")]] : [])], inner, ascii));
		// The cost rows: the dearest models first, then the sub-agents; the rest summed in one row.
		const names = modelNames([...stats.models.keys()]);
		const models = [...stats.models.entries()].filter(([, u]) => u.cost > 0).sort((a, b) => b[1].cost - a[1].cost);
		const agents = stats.subagents.runs > 0 ? 1 : 0;
		// One model and no sub-agents: its cost is the footer's total (L10 A10).
		if (models.length === 1 && !agents) return rows;
		const room = MAX_COST_ROWS - agents;
		const shown = models.length <= room ? models : models.slice(0, Math.max(0, room - 1));
		for (const [key, u] of shown) rows.push(line(p, [run(names.get(key)!, "soft")], [run(formatCost(u.cost), "ink")], inner, ascii));
		if (shown.length < models.length) {
			const rest = models.slice(shown.length);
			rows.push(line(p, [run(`${rest.length} more models`, "dim")], [run(formatCost(rest.reduce((n, [, u]) => n + u.cost, 0)), "ink")], inner, ascii));
		}
		if (agents) rows.push(facts(p, [[run(`sub-agents ${stats.subagents.runs}`, "soft")], ...(stats.subagents.tokens ? [[run(formatTokens(stats.subagents.tokens), "dim")]] : [])], inner, ascii, stats.subagents.cost > 0 ? [run(formatCost(stats.subagents.cost), "ink")] : []));
		return rows;
	});
	return [header, ...body];
}
