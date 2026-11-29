/**
 * shell/lib/ui/changes-data.ts — what changed in the session's worktrees, as
 * git says it (T288, S6, S7): the side column's CHANGES and the changes view
 * (/jhon:changes) read it.
 *
 * Per worktree, two git reads (`git status --porcelain=v1 -z
 * --untracked-files=all` and `git diff --numstat -z HEAD`), with optional
 * locks off (lib/git-read.ts): each changed file with its state letter (M, A,
 * D, R, U, `?` untracked), its added and removed lines, and whether it is
 * binary. An untracked file's lines are counted from the file itself (the
 * first MAX_COUNT_BYTES; a NUL makes it binary). A diff is one more read,
 * `git diff HEAD -- <file>` (an untracked file's is its lines, all added).
 *
 * These run when a reader asks: the feed below asks at pi's events and on a
 * slow timer, coalesced, and the view when it opens and on refresh; never a
 * frame. Pure parsing apart from `run`, which tests replace and count.
 */
import { execFile } from "node:child_process";
import { closeSync, openSync, readSync } from "node:fs";
import { basename, join } from "node:path";
import { gitReadEnv } from "../git-read.ts";

/** One changed file: its path from the worktree's top, its state, its lines. */
export interface ChangedPath {
	path: string;
	/** M modified, A added, D deleted, R renamed, U unmerged, ? untracked. */
	state: "M" | "A" | "D" | "R" | "U" | "?";
	added: number;
	removed: number;
	binary?: boolean;
	/** A renamed file's old path. */
	from?: string;
}

/** A worktree and what changed in it. */
export interface TreeChanges {
	root: string;
	/** Its folder's name. */
	name: string;
	files: ChangedPath[];
	added: number;
	removed: number;
}

/** Runs git in a folder and resolves with its stdout; rejects when git fails. */
export type GitRun = (args: string[], cwd: string) => Promise<string>;

/** The largest part of an untracked file that is read to count its lines. */
export const MAX_COUNT_BYTES = 1 << 20;
const GIT_TIMEOUT_MS = 10_000;

export const gitRun: GitRun = (args, cwd) => new Promise((resolve, reject) => {
	execFile("git", args, { cwd, env: gitReadEnv(), timeout: GIT_TIMEOUT_MS, maxBuffer: 32 << 20, encoding: "utf8" }, (error, stdout) => (error ? reject(error) : resolve(stdout)));
});

/** The state letter of a porcelain v1 entry's two columns. */
function stateOf(xy: string): ChangedPath["state"] {
	if (xy === "??") return "?";
	if (xy.includes("U") || xy === "AA" || xy === "DD") return "U";
	const c = xy[1] !== " " ? xy[1]! : xy[0]!;
	return c === "A" ? "A" : c === "D" ? "D" : c === "R" || c === "C" ? "R" : "M";
}

/** `git status --porcelain=v1 -z` entries: path, state, a rename's old path. */
export function parseStatus(out: string): Array<Pick<ChangedPath, "path" | "state" | "from">> {
	const parts = out.split("\0");
	const files: Array<Pick<ChangedPath, "path" | "state" | "from">> = [];
	for (let i = 0; i < parts.length; i++) {
		const entry = parts[i]!;
		if (entry.length < 4) continue;
		const xy = entry.slice(0, 2);
		const path = entry.slice(3);
		const state = stateOf(xy);
		if (xy[0] === "R" || xy[0] === "C") { files.push({ path, state, from: parts[++i] ?? "" }); continue; }
		files.push({ path, state });
	}
	return files;
}

/** `git diff --numstat -z` lines by path (a rename by its new path): added, removed, binary. */
export function parseNumstat(out: string): Map<string, { added: number; removed: number; binary: boolean }> {
	const counts = new Map<string, { added: number; removed: number; binary: boolean }>();
	const parts = out.split("\0");
	for (let i = 0; i < parts.length; i++) {
		const m = /^(-|\d+)\t(-|\d+)\t(.*)$/s.exec(parts[i]!);
		if (!m) continue;
		// A rename's line ends with an empty path; its old and new paths follow.
		const path = m[3] === "" ? (i += 2, parts[i] ?? "") : m[3]!;
		const binary = m[1] === "-";
		counts.set(path, { added: binary ? 0 : Number(m[1]), removed: binary ? 0 : Number(m[2]), binary });
	}
	return counts;
}

/** An untracked file's lines, from its first MAX_COUNT_BYTES; binary when they hold a NUL. */
export function countFileLines(file: string): { lines: number; binary: boolean } {
	let fd: number | undefined;
	try {
		fd = openSync(file, "r");
		const buffer = Buffer.alloc(MAX_COUNT_BYTES);
		const read = readSync(fd, buffer, 0, MAX_COUNT_BYTES, 0);
		const bytes = buffer.subarray(0, read);
		if (bytes.includes(0)) return { lines: 0, binary: true };
		let lines = 0;
		for (const byte of bytes) if (byte === 10) lines++;
		if (read > 0 && bytes[read - 1] !== 10) lines++;
		return { lines, binary: false };
	} catch {
		return { lines: 0, binary: false };
	} finally {
		if (fd !== undefined) try { closeSync(fd); } catch { /* Closed. */ }
	}
}

/** What changed in the worktree at root, by path; undefined when it is no git worktree. */
export async function readTreeChanges(root: string, run: GitRun = gitRun, count: (file: string) => { lines: number; binary: boolean } = countFileLines): Promise<TreeChanges | undefined> {
	let status: string;
	try { status = await run(["status", "--porcelain=v1", "-z", "--untracked-files=all"], root); } catch { return undefined; }
	const entries = parseStatus(status);
	// A repository with no commit yet has no HEAD to compare with: its files are all added.
	const numstat = entries.some((e) => e.state !== "?") ? await run(["diff", "--no-ext-diff", "--numstat", "-z", "HEAD", "--"], root).catch(() => "") : "";
	const counts = parseNumstat(numstat);
	const files = entries.map((entry): ChangedPath => {
		if (entry.state === "?") {
			const { lines, binary } = count(join(root, entry.path));
			return { ...entry, added: lines, removed: 0, ...(binary ? { binary } : {}) };
		}
		const c = counts.get(entry.path);
		return { ...entry, added: c?.added ?? 0, removed: c?.removed ?? 0, ...(c?.binary ? { binary: true } : {}) };
	}).sort((a, b) => a.path.localeCompare(b.path));
	return { root, name: basename(root) || root, files, added: files.reduce((n, f) => n + f.added, 0), removed: files.reduce((n, f) => n + f.removed, 0) };
}

/** The changes of each root, in order; roots that are no worktree are left out. */
export async function readChanges(roots: readonly string[], run: GitRun = gitRun): Promise<TreeChanges[]> {
	const read = await Promise.all([...new Set(roots)].map((root) => readTreeChanges(root, run)));
	return read.filter((tree): tree is TreeChanges => tree !== undefined);
}

/** A file's diff against HEAD; an untracked file's as all its lines added. */
export async function readFileDiff(root: string, file: ChangedPath, run: GitRun = gitRun): Promise<string> {
	const plain = ["--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/"];
	if (file.state === "?") return run(["diff", ...plain, "--no-index", "--", "/dev/null", file.path], root).catch((error: { stdout?: string }) => error?.stdout ?? "");
	return run(["diff", ...plain, "HEAD", "--", ...(file.from ? [file.from] : []), file.path], root).catch(() => "");
}

/** The first changed line of a diff, in the new file, past its hunk's context; 1 when it has none. */
export function firstChangedLine(diff: string): number {
	let at: number | undefined;
	for (const line of diff.split("\n")) {
		const m = /^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
		if (m) { at = Number(m[1]); continue; }
		if (at === undefined) continue;
		if (line.startsWith("+") || line.startsWith("-")) return Math.max(1, at);
		if (line.startsWith(" ")) at++;
	}
	return 1;
}

// ---------------------------------------------------------------- the feed

export interface ChangesFeedOptions {
	/** The session's worktrees, read when a refresh runs. */
	roots: () => string[];
	read?: (roots: readonly string[]) => Promise<TreeChanges[]>;
	/** Called with the new reading when it differs from the last. */
	changed: (trees: TreeChanges[]) => void;
	/** Coalesces the requests of a burst of events into one read. */
	debounceMs?: number;
	/** A read this often, for what no event saw (an edit in another terminal). */
	pollMs?: number;
	setTimeout?: (fn: () => void, ms: number) => unknown;
	clearTimeout?: (handle: unknown) => void;
}

/** The pace the side column reads git at: one read DEBOUNCE_MS after the last event of a burst, and one every POLL_MS. */
export const CHANGES_DEBOUNCE_MS = 1_000;
export const CHANGES_POLL_MS = 60_000;

export interface ChangesFeed {
	/** An event: read again soon. */
	request(): void;
	/** The last reading. */
	current(): TreeChanges[] | undefined;
	/** Moves with each reading that differs: what a section's digest reads instead of the files. */
	revision(): number;
	stop(): void;
}

export function createChangesFeed(options: ChangesFeedOptions): ChangesFeed {
	const read = options.read ?? ((roots) => readChanges(roots));
	const debounce = options.debounceMs ?? CHANGES_DEBOUNCE_MS;
	const poll = options.pollMs ?? CHANGES_POLL_MS;
	const set = options.setTimeout ?? ((fn, ms) => { const t = setTimeout(fn, ms); t.unref?.(); return t; });
	const clear = options.clearTimeout ?? ((t) => clearTimeout(t as ReturnType<typeof setTimeout>));
	let trees: TreeChanges[] | undefined;
	let revision = 0;
	let soon: unknown;
	let slow: unknown;
	let running = false;
	let again = false;
	let stopped = false;
	const arm = () => { if (!stopped) slow = set(() => { slow = undefined; run(); }, poll); };
	const run = () => {
		if (stopped) return;
		if (running) { again = true; return; }
		running = true;
		if (slow !== undefined) { clear(slow); slow = undefined; }
		void read(options.roots()).then((next) => {
			const moved = JSON.stringify(next) !== JSON.stringify(trees);
			trees = next;
			if (moved) revision++;
			if (moved && !stopped) options.changed(next);
		}, () => { /* A read that failed keeps the last one. */ }).finally(() => {
			running = false;
			if (again) { again = false; run(); return; }
			arm();
		});
	};
	return {
		request() {
			if (stopped) return;
			if (soon !== undefined) clear(soon);
			soon = set(() => { soon = undefined; run(); }, debounce);
		},
		current: () => trees,
		revision: () => revision,
		stop() {
			stopped = true;
			if (soon !== undefined) clear(soon);
			if (slow !== undefined) clear(slow);
		},
	};
}
