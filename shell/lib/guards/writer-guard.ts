/**
 * shell/lib/guards/writer-guard.ts — T117c (L720): in writer mode the main session
 * edits inline only a change cheaper than starting a builder, at most
 * WRITER_INLINE_LINES changed lines per owner request (T117e: summed over
 * its calls since the owner's last message); a larger edit or write is
 * routed to a jhon-builder with a self-contained brief. The answer is
 * routing, not a guard's refusal (T289 D1): it says so, so a model that
 * stops at a refusal delegates instead, and it names every call of the same
 * request that completed and every one still running, apart, so a parallel
 * batch is never left half applied unsaid. The plan doc, the Log, every file
 * under odd/ and a change's record under a layout's changes/ folder
 * (openspec/changes/, ldd/changes/; T289 D5) always pass, in any worktree of
 * the same repository (T3b, S7 R2). Never paths of another repository: the
 * worktree is resolved by git's common dir, and an unknown folder is not
 * exempt; the edited path's existing parent is realpath'd, as git answers
 * --show-toplevel through symlinks. With the current slice still an outline,
 * the routing says to write its tasks in tasks.md first (T3b, S7 R3), as the
 * route guard refuses the builder that message used to announce; the change
 * is the one `jhon status` selects in the session's folder, else the only one
 * a linked worktree of the same repository selects (L11 B2: the field keeps
 * the change in a worktree while the session is in the main checkout).
 * Inline mode and children never reach this check.
 */

import { spawnSync } from "node:child_process";
import { existsSync, readFileSync, realpathSync } from "node:fs";
import { dirname, isAbsolute, join, relative, resolve, sep } from "node:path";
import { LDD_LAYOUT_DIRS } from "../conversation/lean-context.ts";
import { gitSync } from "../platform/git-read.ts";

/** The most lines one inline edit or write may change in writer mode. */
export const WRITER_INLINE_LINES = 20;

const lines = (text: string) => (text === "" ? [] : text.replace(/\n$/, "").split("\n"));

/** The lines that differ between before and after: their common head and tail left out, the larger side counted. */
export function changedLines(before: string, after: string): number {
	const a = lines(before), b = lines(after);
	let head = 0;
	while (head < a.length && head < b.length && a[head] === b[head]) head++;
	let tail = 0;
	while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;
	return Math.max(a.length - head - tail, b.length - head - tail);
}

/** The changed lines of a pi edit or write call; undefined for any other tool. */
export function callChangedLines(toolName: string, input: Record<string, unknown>, file: string): number | undefined {
	const text = (v: unknown) => (typeof v === "string" ? v : "");
	if (toolName === "write") {
		let current = "";
		try { if (existsSync(file)) current = readFileSync(file, "utf8"); } catch { current = ""; }
		return changedLines(current, text(input.content));
	}
	if (toolName !== "edit") return undefined;
	const edits = Array.isArray(input.edits) ? input.edits as Record<string, unknown>[] : [{ oldText: input.oldText, newText: input.newText }];
	return edits.reduce((sum, e) => sum + changedLines(text(e?.oldText), text(e?.newText)), 0);
}

/** Whether path is under one of roots' odd/ or a layout's changes/ folder (openspec/changes/, ldd/changes/): the plan doc, the Log, a change's record. */
function exempt(path: string, roots: string[]): boolean {
	return roots.some((root) => {
		const rel = relative(root, path);
		if (!rel || rel.startsWith("..") || isAbsolute(rel)) return false;
		const parts = rel.split(sep);
		return parts[0] === "odd" || (LDD_LAYOUT_DIRS.includes(parts[0]!) && parts[1] === "changes" && parts.length > 2);
	});
}

/** A path as git named it: through symlinks, as cwd is; unchanged when it cannot be read. */
const real = (path: string) => { try { return realpathSync(path); } catch { return path; } };

/** The nearest folder of path that exists: git is asked there, a file not written yet included. */
function folderAbove(path: string): string {
	for (let dir = dirname(path); ; dir = dirname(dir)) if (existsSync(dir) || dirname(dir) === dir) return dir;
}

/** path as git names it: its existing parent through symlinks, the name below it kept. */
function throughLinks(path: string): string {
	const parent = folderAbove(path);
	return join(real(parent), relative(parent, path));
}

/** The worktree top and the git common dir of folder, in one git run, both real paths; undefined when git cannot place it. */
function placeOf(folder: string): { top: string; common: string } | undefined {
	const r = gitSync(["-C", folder, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir"]);
	const [top, common] = r.status === 0 ? r.stdout.split("\n") : [];
	return top && common ? { top: real(top), common: real(common) } : undefined;
}

/**
 * S7 R2 (L5): a change's record in another worktree of the same repository
 * passes too. In the field the change lived in a sibling worktree the
 * session's cwd is not under, so relative() started with ".." and the
 * change's own tasks.md was counted. Same repository is git's common dir,
 * never a folder's name, and a folder git cannot place is not exempt. Git is
 * asked in the record's nearest folder that exists (R3-001: a new change's or
 * capability's own folder is not created yet), and answers --show-toplevel
 * through symlinks (L10 R3-003), so the edited path's own prefix is
 * realpath'd too: a folder alias to the worktree is the same record.
 */
function sameRepositoryRecord(path: string, roots: string[]): boolean {
	const place = placeOf(real(folderAbove(path)));
	if (!place || !exempt(throughLinks(path), [place.top])) return false;
	return roots.some((root) => placeOf(root)?.common === place.common);
}

/** The changed lines a writer-mode call counts, or undefined when it does not count (another tool, no path, odd/**, a change's record). */
export function writerCallLines(toolName: string, input: Record<string, unknown>, cwd: string, root: () => string): { lines: number; path: string } | undefined {
	if (toolName !== "edit" && toolName !== "write") return undefined;
	const raw = typeof input.path === "string" ? input.path.replace(/^@/, "") : "";
	if (!raw) return undefined;
	const file = resolve(cwd, raw);
	if (exempt(file, [cwd, root()]) || sameRepositoryRecord(file, [cwd, root()])) return undefined;
	return { lines: callChangedLines(toolName, input, file) ?? 0, path: raw };
}

/** A call let through in this request: its path and the lines it changes. */
export interface WrittenCall { path: string; lines: number }

/** The current slice a change still holds as an outline: its change and slice name. */
type Outline = { change: string; slice: string };

/** How long one status read may take: this guard runs synchronously, so a jhon that never answers must not freeze pi (guards.ts's HOOK_TIMEOUT_MS). */
const STATUS_TIMEOUT_MS = 5_000;

/** How long every linked worktree's status read may take together, the session's own read aside: same reason, and the field's answer is the first worktree's (L11 B2). */
const WORKTREES_TOTAL_MS = 5_000;

/** `jhon status --json` in folder, read within timeoutMs; undefined when it gives no answer. */
function statusIn(folder: string, timeoutMs: number, bin = process.env.JHON_BIN || "jhon"): any {
	try { return JSON.parse(spawnSync(bin, ["status", "--json"], { cwd: folder, encoding: "utf8", timeout: timeoutMs, killSignal: "SIGKILL", maxBuffer: 4 << 20 }).stdout); } catch { return undefined; }
}

/** The change a status selects and the slice of it that holds no task yet; undefined when the slice has tasks or none is current. */
function outlineIn(status: any): Outline | undefined {
	const tasks = status?.tasks;
	const slice = Array.isArray(tasks?.slices) ? tasks.slices.find((s: any) => s?.name === tasks.current) : undefined;
	return typeof status?.change === "string" && slice?.outline === true && typeof slice.name === "string" ? { change: status.change, slice: slice.name } : undefined;
}

/** The linked worktrees of the repository cwd is in, as git lists them, the main worktree and cwd's own left out (cwd was asked already); none when git cannot place it. */
function linkedWorktrees(cwd: string): string[] {
	const r = gitSync(["-C", cwd, "worktree", "list", "--porcelain"], { timeout: STATUS_TIMEOUT_MS });
	if (r.status !== 0) return [];
	const here = real(cwd);
	return r.stdout.split("\n").filter((l) => l.startsWith("worktree ")).map((l) => l.slice("worktree ".length))
		.filter((worktree, i) => i > 0 && real(worktree) !== here);
}

/**
 * S7 R3 (L5): the current slice, when it is only an outline, no task written
 * yet: `jhon status --json` picks it (`tasks.current`, with its `outline`) in
 * cwd, the source the side panel reads (ldd-status.ts). When cwd selects no
 * change, the repository's linked worktrees are asked too (L11 B2), as
 * route-guard's builderSlice does: the field keeps the change in its own
 * worktree while the session is in the main checkout. Two worktrees naming
 * two changes say nothing. Undefined when the slice has tasks, when the
 * change cannot be named, or when the read gives no answer, and then the
 * routing stands as before: the route guard still refuses the launch.
 */
function outlineSlice(cwd: string, bin = process.env.JHON_BIN || "jhon"): Outline | undefined {
	const own = statusIn(cwd, STATUS_TIMEOUT_MS, bin);
	if (typeof own?.change === "string") return outlineIn(own);
	const deadline = Date.now() + WORKTREES_TOTAL_MS;
	let found: Outline | undefined;
	const named = new Set<string>();
	for (const worktree of linkedWorktrees(cwd)) {
		const left = deadline - Date.now();
		if (left <= 0) break;
		const status = statusIn(worktree, Math.min(STATUS_TIMEOUT_MS, left), bin);
		if (typeof status?.change !== "string") continue;
		named.add(status.change);
		// Two worktrees name two changes: which one this write is for cannot be told.
		if (named.size > 1) return undefined;
		found = outlineIn(status) ?? found;
	}
	return found;
}

/** T289 D1: routing, not a refusal; S7 R3: an outline slice's tasks are written in tasks.md first, and the builder comes after. */
function routing(outline?: Outline): string {
	const brief = "with a self-contained brief: the spec lines, the exact files and line ranges, the decisions taken, and how to verify.";
	if (!outline) return `This is routing, not a guard's refusal: do not stop or ask the owner. Launch a jhon-builder (subagent) now ${brief}`;
	const slice = /^Slice \d+\b/.exec(outline.slice)?.[0] ?? outline.slice;
	return `This is routing, not a guard's refusal: do not stop or ask the owner. ${slice} of ${outline.change} has no tasks yet: write ${slice}'s tasks in tasks.md first, then launch a jhon-builder (subagent) ${brief}`;
}

/**
 * The answer to a call past the limit: routing, not a guard's refusal (T289
 * D1). applied: the calls of this request that completed successfully;
 * running: the ones let through whose result has not come back, which may
 * still fail, so they are said apart and never as applied. Both are named so
 * a parallel batch is never left half applied without saying so.
 */
function refusal(toolName: string, path: string, changed: number, prior: number, applied: WrittenCall[] = [], running: WrittenCall[] = [], outline?: Outline): string {
	const total = prior ? `, ${prior + changed} with the ${prior} already written inline since the owner's last message,` : ",";
	const lines = (n: number) => `${n} line${n === 1 ? "" : "s"}`;
	const byPath = new Map<string, number>();
	for (const c of applied) byPath.set(c.path, (byPath.get(c.path) ?? 0) + c.lines);
	const kept = byPath.size ? ` Already applied inline since the owner's last message, and left in place: ${[...byPath].map(([p, n]) => `${p} (${lines(n)})`).join(", ")}.` : "";
	const one = running.length === 1;
	const pending = running.length
		? ` ${running.length} other call${one ? "" : "s"} of this request ${one ? "is" : "are"} still running (${[...new Set(running.map((c) => c.path))].join(", ")}): read ${one ? "its result" : "their results"} before briefing the builder.`
		: "";
	const rest = kept || pending ? ` This ${toolName} was not applied: give the builder the rest of the change${kept ? ", the applied files included" : ""}.` : "";
	return `jhon: writer mode: this ${toolName} changes ${changed} lines of ${path}${total} more than the ${WRITER_INLINE_LINES} the orchestrator writes inline per request. ${routing(outline)}${kept}${pending}${rest} The plan doc, the Log (odd/**) and a change's record (${LDD_LAYOUT_DIRS.map((d) => `${d}/changes/**`).join(", ")}) stay yours.`;
}

/** Why writer mode refuses this call in the main session on its own; undefined when it passes. */
export function writerRefusal(toolName: string, input: Record<string, unknown>, cwd: string, root: () => string): string | undefined {
	const call = writerCallLines(toolName, input, cwd, root);
	return call && call.lines > WRITER_INLINE_LINES ? refusal(toolName, call.path, call.lines, 0, [], [], outlineSlice(cwd)) : undefined;
}

/**
 * T117e (L746): the lines the main session wrote inline since the owner's
 * last message, summed over its edit and write calls; the call that would
 * pass WRITER_INLINE_LINES is refused. A call counts when it is let through
 * and is taken back if it fails; an owner message starts a new count.
 */
export class WriterBudget {
	private used: WrittenCall[] = [];
	private readonly pending = new Map<string, WrittenCall>();

	/** The owner's new message: nothing written yet. */
	reset(): void {
		this.used = [];
		this.pending.clear();
	}

	/** The calls counted so far in this request, in order, the running ones included. */
	counted(): WrittenCall[] {
		return [...this.used, ...this.pending.values()];
	}

	/** The lines written so far in this request, pending calls included. */
	total(): number {
		return this.counted().reduce((n, c) => n + c.lines, 0);
	}

	/** The answer for this call past the limit, or undefined after counting it. */
	check(toolName: string, input: Record<string, unknown>, cwd: string, root: () => string, id?: string): string | undefined {
		const call = writerCallLines(toolName, input, cwd, root);
		if (!call) return undefined;
		const prior = this.total();
		if (prior + call.lines > WRITER_INLINE_LINES) return refusal(toolName, call.path, call.lines, prior, this.used.filter((c) => c.lines > 0), [...this.pending.values()].filter((c) => c.lines > 0), outlineSlice(cwd));
		if (id) this.pending.set(id, call);
		else this.used.push(call);
		return undefined;
	}

	/** A counted call's result: kept when it succeeded, taken back when it failed. */
	settle(id: string | undefined, failed: boolean): void {
		if (!id || !this.pending.has(id)) return;
		if (!failed) this.used.push(this.pending.get(id)!);
		this.pending.delete(id);
	}
}
