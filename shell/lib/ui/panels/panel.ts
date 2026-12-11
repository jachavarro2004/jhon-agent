/**
 * shell/lib/ui/panels/panel.ts — what the right pane shows (design/shell-tui 01, 02
 * and 04; T174-S5).
 *
 * Every section opens with the same header row (shell-panel.ts
 * renderPanelHeader: the fold glyph, its name in capitals, a count at the
 * right edge; T288) and its rows sit two cells in under it.
 *
 * The CHANGE section: the change, its route, the next step; its slices, the
 * open one's tasks under it; the last run; then the other worktrees' changes,
 * folded to a count. With neither a change nor todos, one dim line names
 * the command to start or continue a change (T348).
 * Agents and Jobs are sections of their own, drawn
 * only while something runs: one row each, its state glyph, its name, what it
 * does and its elapsed time at the right edge. In the narrow form (04) the
 * same rows sit above the prompt as the Running block, under one labelled
 * rule. Every row is at most width cells; the pane host (pane.ts) places them.
 */
import { visibleWidth } from "@earendil-works/pi-tui";
import { clip, glyph, renderRule, spread, stateGlyph, STATES, themePainter, type Painter, type Role, type StateName, type ThemeLike } from "../primitives/index.ts";
import { sanitizeTerminalText } from "../components/terminal-theme.ts";
import { PANEL_ROW_INDENT, renderPanelHeader, type PanelTheme } from "./shell-panel.ts";
import type { LddStatus, Lane } from "../conversation/ldd-status.ts";
import { listWindow } from "../components/todo-section.ts";
import { ago as shortAgo } from "./pane.ts";
import { formatTokens } from "../components/bars.ts";

/** A running background task (a job or a sub-agent) as lib/agents/background-tasks-tools.ts reports it. */
export type RunningJobDisplay = {
	id: string;
	/** What runs: a shell command, a monitor, or a sub-agent. */
	kind?: "command" | "monitor" | "agent";
	/** A sub-agent's is `<agent>: <what it does>` (its short label, lib/agents/background-tasks.ts agentLabel); a job's, its command or its label. */
	label: string;
	startedAt: number;
	/** A sub-agent's latest step. */
	step?: string;
	/** A sub-agent's tokens so far, and its cost when it has one. */
	tokens?: number;
	cost?: number;
	/** A finished task: when it ended, how, and its exit code. */
	endedAt?: number;
	status?: "exited" | "completed" | "failed" | "stopped";
	exitCode?: number | null;
};

/** How long a finished job is reported after it ends (lib/agents/background-tasks-tools.ts). */
export const JOBS_FINISHED_TTL_MS = 60 * 1000;

/** The shell draws its chrome unless JHON_SHELL turns it off; never in a jhon child session. */
const SHELL_OFF = new Set(["0", "false", "off"]);
export const shellEnabled = (env: NodeJS.ProcessEnv = process.env): boolean =>
	env.JHON_PI_CHILD !== "1" && !SHELL_OFF.has(env.JHON_SHELL?.trim().toLowerCase() ?? "");

/** `⧗ N jobs`: the regular terminal's footer while Status is hidden. */
export const shellJobsCount = (count: number): string => `${glyph("job")} ${count} ${count === 1 ? "job" : "jobs"}`;

/** `18s`, `1m03s`, `4m12s`, `1h02m`. */
export function elapsed(ms: number): string {
	const seconds = Math.floor(Math.max(0, ms) / 1000);
	if (seconds < 60) return `${seconds}s`;
	const minutes = Math.floor(seconds / 60);
	if (minutes < 60) return `${minutes}m${String(seconds % 60).padStart(2, "0")}s`;
	return `${Math.floor(minutes / 60)}h${String(minutes % 60).padStart(2, "0")}m`;
}

export interface PanelOptions {
	now: number;
	/** shell.appearance.ascii: every glyph in its one-cell form. */
	ascii?: boolean;
}

interface Run { text: string; role: Role; bold?: boolean }
const run = (text: string, role: Role, bold = false): Run => ({ text, role, bold });

/** Runs painted one after another. */
function painted(paint: Painter, runs: readonly Run[]): string {
	return runs.map(({ text, role, bold }) => {
		if (!text.trim()) return text;
		const coloured = paint.fg(role, text);
		return bold ? paint.bold(coloured) : coloured;
	}).join("");
}

const cells = (runs: readonly Run[]) => runs.reduce((sum, r) => sum + visibleWidth(r.text), 0);

/** `left`, a gap, then `right` ending at width; the left's last run is cut first. */
function row(paint: Painter, left: Run[], right: Run[], width: number, gap = 1, ascii = false): string {
	const rightCells = cells(right);
	const shownRight = right.length && rightCells + gap <= width ? right : [];
	const room = width - (shownRight.length ? rightCells + gap : 0);
	const kept = fitRuns(left, room, ascii);
	const pad = shownRight.length ? width - cells(kept) - rightCells : 0;
	return `${painted(paint, kept)}${" ".repeat(Math.max(0, pad))}${painted(paint, shownRight)}`;
}

/** Runs cut to width cells, the cut one ending in `…`. */
function fitRuns(runs: readonly Run[], width: number, ascii = false): Run[] {
	const out: Run[] = [];
	let used = 0;
	for (const r of runs) {
		const n = visibleWidth(r.text);
		if (used + n <= width) { out.push(r); used += n; continue; }
		const cut = clip(r.text, width - used, { ascii });
		if (cut) out.push({ ...r, text: cut });
		break;
	}
	return out;
}

const clean = (text: string) => sanitizeTerminalText(text.replace(/[\r\n\t]/g, " ")).replace(/ +/g, " ").trim();
/** A slice's name without its «Slice N: » lead. */
const sliceName = (name: string) => name.replace(/^Slice \d+:\s*/i, "");
const stateRun = (state: StateName, ascii = false) => run(`${stateGlyph(state, ascii)} `, STATES[state].role);
/** The separator between facts: ` · `, ` - ` in ASCII. */
const dot = (ascii = false) => (ascii ? " - " : " · ");

/** The next step: the open slice's number after apply, and verify after it on the verified route. */
function nextText(ldd: LddStatus, ascii = false): string | undefined {
	if (!ldd.next) return undefined;
	const at = ldd.slices.indexOf("current");
	const step = ldd.next === "apply" && at >= 0 ? `apply slice ${at + 1}` : ldd.next;
	return ldd.next === "apply" && ldd.route === "verified" ? `${step} ${ascii ? "->" : "→"} verify` : step;
}

/** How long ago the run was: `6m ago`, `now`. */
function runAgo(at: string, now: number): string | undefined {
	const when = shortAgo(at, now);
	return when === undefined ? undefined : when === "now" ? "now" : `${when} ago`;
}

/** `11.8s`, `2m05s`. */
function runTime(seconds: number): string {
	return seconds < 60 ? `${Math.round(seconds * 10) / 10}s` : elapsed(seconds * 1000);
}

/** A section's header row (shell-panel.ts): open or folded, lit under the pointer. */
export function sectionHeader(theme: ThemeLike, width: number, title: string, count: string | undefined, view: SectionView, ascii = false, countRole?: string): string {
	return renderPanelHeader(theme as unknown as PanelTheme, width, { title, ...(count ? { count } : {}), ...(countRole ? { countRole } : {}), open: !view.folded, hovered: view.hover === 0, ascii });
}

/** A section's rows, drawn PANEL_ROW_INDENT narrower and set in under its header. */
export function indented(width: number, draw: (inner: number) => string[]): string[] {
	const inner = Math.max(1, width - PANEL_ROW_INDENT);
	const lead = " ".repeat(Math.min(PANEL_ROW_INDENT, Math.max(0, width - 1)));
	return draw(inner).map((line) => (line === "" ? "" : lead + line));
}

/** What `jhon status --json` said when it selected no change (ldd-status.ts idleAt). */
export interface LddIdle {
	/** Its next step: select-change among several, start-change with none. */
	next?: string;
	/** The active changes it could not choose between, by pending work. */
	active: string[];
	umbrellas: string[];
	/** False in a folder that is no git repository (status's vcs state none): no branch to start a change on. */
	git?: boolean;
}

/** The selected change's slice count; no count before the change has slices. */
function lddCount(ldd: LddStatus): string | undefined {
	const n = ldd.slices.length;
	if (!n) return undefined;
	const at = ldd.slices.indexOf("current");
	return at >= 0 ? `slice ${at + 1}/${n}` : "done";
}

type SliceViewport = { height: number; top: number; maxTop: number };

/**
 * The CHANGE card: the change and its worktree, route, next step, slices,
 * last run and other changes. Folded: just the header, change and next
 * step. With no change, leave room for TODOS or show one quiet hint; when
 * status did not answer for the session's worktree (unanswered, its name),
 * one line says so, todos or not (P42 E5).
 */
export function renderLddPanel(ldd: LddStatus | undefined, theme: ThemeLike, width: number, { now, ascii, folded = false, hover, idle, sliceView, hasTodos = false, unanswered }: PanelOptions & SectionView & { idle?: LddIdle; hasTodos?: boolean; sliceView?: SliceViewport; unanswered?: string }): string[] {
	const paint = themePainter(theme);
	if (sliceView) sliceView.maxTop = 0;
	if (!ldd) {
		if (unanswered !== undefined) return [painted(paint, fitRuns([run(`status did not answer${dot(ascii)}${clean(unanswered)}`, "warn")], width, ascii))];
		if (hasTodos) return [];
		const action = idle?.next === "select-change" && idle.active.length > 0 ? "continue" : "new";
		const command = `/jhon-ldd ${action} <name>`;
		const hint = `No change${dot(ascii)}${command}`;
		return [painted(paint, fitRuns([run(visibleWidth(hint) <= width ? hint : command, "dim")], width, ascii))];
	}
	const header = sectionHeader(theme, width, "Change", lddCount(ldd), { folded, hover }, ascii);
	return [header, ...indented(width, (inner) => lddRows(paint, ldd, inner, { now, ascii, folded, sliceView }))];
}

function lddRows(paint: Painter, ldd: LddStatus, width: number, { now, ascii, folded, sliceView }: { now: number; ascii?: boolean; folded: boolean; sliceView?: SliceViewport }): string[] {
	const rows: string[] = [];
	const line = (left: Run[], right: Run[] = [], gap = 1) => rows.push(row(paint, left, right, width, gap, ascii));
	const sep = run(dot(ascii), "dim");
	const state = (name: StateName) => stateRun(name, ascii);
	const joined = (parts: Run[][]) => parts.flatMap((part, i) => (i ? [sep, ...part] : part));

	const change = clean(ldd.change);
	const name = [run(`${glyph("change", ascii)} `, "accent", true), run(change, "ink", true)];
	const worktree = ldd.worktree ? clean(ldd.worktree) : "";
	// The bright label gets the whole row before any dim worktree metadata.
	const room = width - cells(name) - 1;
	const mark = glyph("branch", ascii);
	const tail = worktree !== change && room > 2 ? ` ${clip(worktree, room - 2, { ascii })}` : "";
	line(name, worktree && room >= 1 ? [run(mark + tail, "dim")] : []);
	const next = nextText(ldd, ascii);
	// T347: a change the default branch holds archived has no next step here.
	const step = ldd.archived ? [run("archived ", "dim"), run(`on the default branch (${clean(ldd.archived)})`, "ink", true)] : next ? [run("next ", "dim"), run(clean(next), "ink", true)] : undefined;
	if (folded) {
		if (step) line(step);
		return rows;
	}
	const facts: Run[][] = [];
	if (ldd.route) facts.push([run(clean(ldd.route), "dim")]);
	if (ldd.strictTdd) facts.push([run("strict TDD", "dim")]);
	if (ldd.risk) facts.push([run(`risk ${clean(ldd.risk)}`, ldd.risk === "high" ? "bad" : ldd.risk === "medium" ? "warn" : "dim")]);
	if (facts.length) line(joined(facts));
	if (step) line(step);

	const n = ldd.slices.length;
	if (n) {
		rows.push("");
		const done = ldd.slices.filter((s) => s === "done").length;
		line([run("Slices", "soft", true), run(`  ${done}/${n}${ldd.tasks ? `${dot(ascii)}tasks ${ldd.tasks.completed}/${ldd.tasks.total}` : ""}`, "dim")]);
		const start = rows.length;
		ldd.slices.forEach((slice, i) => {
			const detail = ldd.detail?.[i];
			const open = slice === "current";
			const started = open && (detail?.completed ?? 0) > 0;
			const name = clip(`${i + 1} ${clean(sliceName(detail?.name || (open ? ldd.slice ?? "" : "")))}`.trimEnd(), width - 8, { ascii });
			line([state(slice === "done" ? "done" : started ? "working" : "pending"), run(name, "ink", open)], detail && detail.total > 0 ? [run(`${detail.completed}/${detail.total}`, "dim")] : []);
			if (!open) return;
			let working = started;
			for (const t of detail?.tasks ?? []) {
				const tState: StateName = t.done ? "done" : working ? "working" : "pending";
				if (!t.done) working = false;
				line([run("  ", "ink"), state(tState), run(clip(clean(t.text), width - 4, { ascii }), t.done ? "dim" : "ink")]);
			}
		});
		if (sliceView) {
			const w = listWindow(rows.splice(start), sliceView.top, sliceView.height - 1, !!ascii);
			sliceView.top = w.top;
			sliceView.maxTop = w.maxTop;
			rows.push(...w.shown);
			if (w.position) line([run(w.position, "dim")]);
		}
	}

	rows.push("");
	line([run("Last run", "soft", true)]);
	const t = ldd.tests;
	if (!t) line([state("pending"), run("none yet", "dim")]);
	else {
		const verdict = t.passed ? [state("done"), run("passed", "ok")] : [state("failed"), run(t.failed ? `${t.failed} failed` : "failed", "bad")];
		const when = runAgo(t.at, now);
		line([...verdict, ...[t.scope, when].filter((x): x is string => Boolean(x)).flatMap((x) => [sep, run(clean(x), "dim")])]);
		const facts = [t.count !== undefined ? `${t.count} tests` : "", t.seconds !== undefined ? runTime(t.seconds) : ""].filter(Boolean);
		const commit = t.commit ? clean(t.commit).slice(0, 7) : "";
		if (facts.length || commit) line([run(`  ${facts.join(dot(ascii))}${facts.length && commit ? dot(ascii) : ""}`, "dim"), ...(commit ? [run(commit, "soft")] : [])]);
	}

	// The other worktrees' changes, folded to a count (S6): /jhon:status lists them.
	const lanes = ldd.lanes ?? [];
	if (lanes.length) {
		rows.push("");
		const umbrellas = lanes.filter((lane: Lane) => lane.umbrella).length;
		const changes = lanes.length - umbrellas;
		const said = [changes ? `${changes} other ${changes === 1 ? "change" : "changes"}` : "", umbrellas ? `${umbrellas} ${umbrellas === 1 ? "umbrella" : "umbrellas"}` : ""].filter(Boolean).join(dot(ascii));
		line([run(`${glyph("radioOff", ascii)} `, "dim"), run(said, "dim")], [run("/jhon:status", "soft")]);
	}
	return rows;
}

// ---------------------------------------------------------------- Agents and Jobs

/** How many finished tasks of a kind stay after they end, the newest first. */
const FINISHED_SHOWN = 3;
/** The rows Agents keeps under its title, its `… N more` and summary rows included. */
export const AGENTS_ROWS = 8;
/** The view the agents' rows open and name. */
const AGENTS_VIEW = "/jhon:agents";

/** How a task ended, or that it runs. */
type Outcome = "running" | "failed" | "done" | "cancelled";

function outcome(job: RunningJobDisplay): Outcome {
	if (job.endedAt === undefined) return "running";
	if (job.status === "stopped") return "cancelled";
	return job.status === "failed" || (job.exitCode ?? 0) !== 0 ? "failed" : "done";
}

/** Each outcome's glyph and role: a cancelled task is a dim dash. */
function outcomeRun(state: Outcome, ascii = false): Run {
	if (state === "cancelled") return run(ascii ? "- " : "– ", "dim");
	return stateRun(state === "running" ? "working" : state, ascii);
}

/** The tasks that ended in the last JOBS_FINISHED_TTL_MS, newest first, FINISHED_SHOWN at most. */
function lingering(jobs: readonly RunningJobDisplay[], now: number): RunningJobDisplay[] {
	return jobs.filter((job) => job.endedAt !== undefined && now - job.endedAt < JOBS_FINISHED_TTL_MS)
		.sort((a, b) => b.endedAt! - a.endedAt!).slice(0, FINISHED_SHOWN);
}

/** The sub-agents a section shows: those running and those that ended in the last minute, oldest first. */
function shownAgents(jobs: readonly RunningJobDisplay[] | undefined, now: number): RunningJobDisplay[] {
	const agents = (jobs ?? []).filter((job) => job.kind === "agent");
	return [...agents.filter((job) => job.endedAt === undefined), ...lingering(agents, now)].sort((a, b) => a.startedAt - b.startedAt);
}

/** The commands and monitors a section shows: those running, oldest first, then the newest that ended in the last minute. */
function shownJobs(jobs: readonly RunningJobDisplay[] | undefined, now: number): RunningJobDisplay[] {
	const list = (jobs ?? []).filter((job) => job.kind !== "agent");
	return [...list.filter((job) => job.endedAt === undefined).sort((a, b) => a.startedAt - b.startedAt), ...lingering(list, now)];
}

/** A sub-agent's name and what it does from its label, `<agent>: <what it does>`. */
function agentParts(job: RunningJobDisplay): { name: string; what: string } {
	const label = clean(job.label);
	const split = label.indexOf(": ");
	return split > 0 ? { name: label.slice(0, split), what: label.slice(split + 2) } : { name: label, what: "" };
}

/** `12k · 4m12s` while it runs, `failed 1m03s` once it failed. */
function agentTime(job: RunningJobDisplay, now: number, ascii = false): string {
	const time = elapsed((job.endedAt ?? now) - job.startedAt);
	if (outcome(job) === "failed") return `failed ${time}`;
	return job.tokens ? `${formatTokens(job.tokens)}${dot(ascii)}${time}` : time;
}

/** A hovered row: its text in the hover role, its glyph as it was. */
function hovered(runs: Run[], on: boolean): Run[] {
	return on ? runs.map((r, i) => (i === 0 ? r : { ...r, role: "warn" })) : runs;
}

/** What a section's owner did to it: folded it; the row the pointer is over, 0 its title. */
export interface SectionView {
	folded?: boolean;
	hover?: number;
}

/**
 * The Agents rows under the title: one per sub-agent running or failed in the
 * last minute, `◐ <name padded to the longest>  <task>` with its tokens and
 * time at the right edge; then one row each for those done and cancelled
 * (`✓ 2 done · /jhon:agents`, `– 1 cancelled`). Past AGENTS_ROWS the first
 * rows stay and `… N more · /jhon:agents` stands for the rest.
 */
function agentRows(paint: Painter, jobs: readonly RunningJobDisplay[] | undefined, width: number, now: number, ascii = false, hover?: number): string[] {
	const shown = shownAgents(jobs, now);
	const count = (state: Outcome) => shown.filter((job) => outcome(job) === state).length;
	const listed = shown.filter((job) => outcome(job) === "running" || outcome(job) === "failed");
	const summaries = (["done", "cancelled"] as const).filter((state) => count(state) > 0)
		.map((state, i) => [outcomeRun(state, ascii), run(`${count(state)} ${state}${i === 0 ? `${dot(ascii)}${AGENTS_VIEW}` : ""}`, "dim")]);
	const fits = listed.length + summaries.length <= AGENTS_ROWS;
	const kept = fits ? listed : listed.slice(0, Math.max(0, AGENTS_ROWS - 1 - summaries.length));
	const parts = kept.map(agentParts);
	// The longest name shown sets the column (L1475), never more than half the row.
	const column = Math.min(Math.max(0, ...parts.map((p) => visibleWidth(p.name))), Math.max(1, Math.floor((width - 2) / 2)));
	const rows: Run[][] = [];
	const rights: Run[][] = [];
	kept.forEach((job, i) => {
		const { name, what } = parts[i]!;
		const state = outcome(job);
		const shownName = clip(name, column, { ascii });
		rows.push([outcomeRun(state, ascii), run(shownName, state === "failed" ? "bad" : "ink"), run(" ".repeat(column - visibleWidth(shownName) + 2), "ink"), run(what, "dim")]);
		rights.push([run(agentTime(job, now, ascii), state === "failed" ? "bad" : "soft")]);
	});
	if (!fits) { rows.push([run(`${glyph("ellipsis", ascii)} ${listed.length - kept.length} more${dot(ascii)}${AGENTS_VIEW}`, "dim")]); rights.push([]); }
	for (const summary of summaries) { rows.push(summary); rights.push([]); }
	return rows.map((left, i) => row(paint, hovered(left, hover === i), rights[i]!, width, 2, ascii));
}

/** The Jobs rows: `⧗ <id> <command>` and its time, running first, then those ended in the last minute (✓, ✗, –). */
function jobRows(paint: Painter, jobs: readonly RunningJobDisplay[] | undefined, width: number, now: number, ascii = false, hover?: number): string[] {
	return shownJobs(jobs, now).map((job, i) => {
		const state = outcome(job);
		const mark = state === "running" ? run(`${glyph("job", ascii)} `, "warn") : outcomeRun(state, ascii);
		const left = [mark, run(`${clean(job.id)} `, "dim"), run(clean(job.label), "soft")];
		return row(paint, hovered(left, hover === i), [run(elapsed((job.endedAt ?? now) - job.startedAt), "soft")], width, 2, ascii);
	});
}


/** A folded section: its title and its first row; Jobs adds `… N more`. */
function folded(title: string, body: string[], view: SectionView, more?: (n: number) => string): string[] {
	if (!view.folded) return [title, ...body];
	return [title, ...body.slice(0, 1), ...(more && body.length > 1 ? [more(body.length - 1)] : [])];
}

/** The section view as the body sees it: the hovered row counted from the first body row. */
const bodyHover = (view: SectionView) => (view.hover !== undefined && view.hover > 0 ? view.hover - 1 : undefined);

/** 01's Agents section: shown while a sub-agent runs or one ended in the last minute. */
export function renderAgentsSection(jobs: readonly RunningJobDisplay[] | undefined, theme: ThemeLike, width: number, { now, ascii, folded: isFolded, hover }: PanelOptions & SectionView): string[] {
	const shown = shownAgents(jobs, now);
	if (!shown.length) return [];
	const paint = themePainter(theme);
	const view = { folded: isFolded, hover };
	const count = (state: Outcome) => shown.filter((job) => outcome(job) === state).length;
	const running = count("running");
	const said = running ? `${running} running` : (["failed", "done", "cancelled"] as const).filter((s) => count(s)).map((s) => `${count(s)} ${s}`).join(dot(ascii));
	return folded(sectionHeader(theme, width, "Agents", said, view, ascii), indented(width, (inner) => agentRows(paint, jobs, inner, now, ascii, bodyHover(view))), view);
}

/** 01's Jobs section: shown while a command or monitor runs or one ended in the last minute. */
export function renderJobsSection(jobs: readonly RunningJobDisplay[] | undefined, theme: ThemeLike, width: number, { now, ascii, folded: isFolded, hover }: PanelOptions & SectionView): string[] {
	const shown = shownJobs(jobs, now);
	if (!shown.length) return [];
	const paint = themePainter(theme);
	const view = { folded: isFolded, hover };
	const running = shown.filter((job) => job.endedAt === undefined).length;
	const said = [running ? `${running} running` : "", shown.length - running ? `${shown.length - running} finished` : ""].filter(Boolean).join(dot(ascii));
	const more = (n: number) => indented(width, (inner) => [row(paint, [run(`${glyph("ellipsis", ascii)} ${n} more`, "dim")], [], inner, 1, ascii)])[0]!;
	return folded(sectionHeader(theme, width, "Jobs", said, view, ascii), indented(width, (inner) => jobRows(paint, jobs, inner, now, ascii, bodyHover(view))), view, more);
}

/** What a click on a row opens: the agents view or the jobs view. */
export type RunningView = "agents" | "jobs";

/** The widest the Running block's rows run (04: 64 columns, two in from the edge). */
const RUNNING_ROWS_MAX = 64;

/**
 * 04's Running block, above the prompt: `── Running  2 agents · 1 job ───`,
 * the Agents rows and the Jobs rows two columns in (the finished ones of the
 * last minute too), then a blank row; each row's view in opens (the rule
 * opens the agents view while any shows); the row under the pointer (hover,
 * an index into rows) in the hover role. Nothing to show, no block.
 */
export function renderRunningBlock(jobs: readonly RunningJobDisplay[] | undefined, theme: ThemeLike, width: number, { now, ascii, hover }: PanelOptions & { hover?: number }): { rows: string[]; opens: Array<RunningView | undefined> } {
	const paint = themePainter(theme);
	const total = Math.max(0, Math.floor(width));
	const inner = Math.max(1, Math.min(RUNNING_ROWS_MAX, total - 4));
	const at = (i: number) => (hover === undefined ? undefined : hover - 1 - i);
	const agents = agentRows(paint, jobs, inner, now, ascii, at(0));
	const list = jobRows(paint, jobs, inner, now, ascii, at(agents.length));
	if (!agents.length && !list.length) return { rows: [], opens: [] };
	const running = (jobs ?? []).filter((job) => job.endedAt === undefined);
	const a = running.filter((job) => job.kind === "agent").length;
	const j = running.length - a;
	const counts = [a ? `${a} agent${a === 1 ? "" : "s"}` : "", j ? `${j} job${j === 1 ? "" : "s"}` : ""].filter(Boolean).join(dot(ascii)) || "finished";
	const indent = (line: string) => `  ${line}${" ".repeat(Math.max(0, total - 2 - visibleWidth(line)))}`;
	const rows = [
		renderRule({ width: total, label: "Running", note: counts, paint, ascii, ...(hover === 0 ? { role: "warn" as const } : {}) }),
		...agents.map(indent),
		...list.map(indent),
		" ".repeat(total),
	];
	const opens: Array<RunningView | undefined> = [agents.length ? "agents" : "jobs", ...agents.map(() => "agents" as const), ...list.map(() => "jobs" as const), undefined];
	return { rows, opens };
}
