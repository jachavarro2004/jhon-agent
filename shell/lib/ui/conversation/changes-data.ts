/**
 * shell/lib/ui/conversation/changes-data.ts — what changed in the session's worktrees, as
 * git says it (T288, S6, S7): the side column's FILES and the changes view
 * (/jhon:changes) read it.
 *
 * Per worktree, two git reads (`git status --porcelain=v1 -z
 * --untracked-files=all` and `git diff --numstat -z HEAD`), with optional
 * locks off (lib/platform/git-read.ts): each changed file with its state letter (M, A,
 * D, R, U, `?` untracked), its added and removed lines, and whether it is
 * binary. Both name files with `-z`, so a path is taken as it is, quotes,
 * spaces and newlines in it included. An untracked folder (a repository
 * inside, which git lists with its trailing `/`) is a folder, with no lines.
 *
 * An untracked file's lines are counted from the file itself, off the event
 * loop (fs/promises, COUNT_AT_ONCE at a time) and bounded (T288, L10 A1):
 * its first MAX_COUNT_BYTES (a NUL makes it binary; a larger file is marked
 * partial), and at most MAX_COUNTED_FILES files per worktree; the rest are
 * uncounted until a reader asks for one. A symlink is counted as its own
 * text, the path it points to, never the file it points at.
 *
 * These run when a reader asks: the feed below asks at pi's events and on a
 * slow timer, coalesced, and the view when it opens and on refresh; never a
 * frame. Pure parsing apart from `run`, which tests replace and count.
 */
import { execFile } from "node:child_process";
import { lstat, open, readlink } from "node:fs/promises";
import { basename, join } from "node:path";
import { gitCallAsync } from "../../platform/git-read.ts";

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
	/** Its lines were counted from its first MAX_COUNT_BYTES only. */
	partial?: true;
	/** An untracked file past MAX_COUNTED_FILES: its lines are not counted yet. */
	uncounted?: true;
	/** A folder git lists as one entry (an untracked repository inside the worktree). */
	folder?: true;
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

/** Runs git in a folder and resolves with its stdout; rejects when git fails (code ERR_CHILD_PROCESS_STDIO_MAXBUFFER past the buffer). */
export type GitRun = (args: string[], cwd: string) => Promise<string>;

/** The largest part of an untracked file that is read to count its lines. */
export const MAX_COUNT_BYTES = 1 << 20;
/**
 * The most untracked files of a worktree counted when it is read; the rest
 * wait until one is chosen. Measured on a repository with 5,000 untracked
 * files of 5 to 400 lines and one of 3 MB (T288 L11): read whole and on the
 * loop, a load stalled it 0.9-1.4 s in one block; read off the loop the
 * longest stall is 12-20 ms whatever the count, and a load takes 100-120 ms
 * with 500 counted, 650-840 ms with all 5,001.
 */
export const MAX_COUNTED_FILES = 500;
/** How many untracked files are read at once. */
export const COUNT_AT_ONCE = 16;
/** The most one git read may print. */
export const GIT_MAX_BUFFER = 32 << 20;
const GIT_TIMEOUT_MS = 10_000;

/** One git read of the view, neutral (lib/platform/git-read.ts): a program the repository's configuration names never runs. */
export const gitRun: GitRun = (args, cwd) => gitCallAsync(args, cwd).then((call) => new Promise((resolve, reject) => {
	execFile("git", call.args, { cwd, env: call.env, timeout: GIT_TIMEOUT_MS, maxBuffer: GIT_MAX_BUFFER, encoding: "utf8" }, (error, stdout) => (error ? reject(error) : resolve(stdout)));
}));

/** Whether a git read failed because it printed more than its buffer. */
export const overBuffer = (error: unknown): boolean => (error as { code?: unknown } | undefined)?.code === "ERR_CHILD_PROCESS_STDIO_MAXBUFFER";

/** The state letter of a porcelain v1 entry's two columns. */
function stateOf(xy: string): ChangedPath["state"] {
	if (xy === "??") return "?";
	if (xy.includes("U") || xy === "AA" || xy === "DD") return "U";
	const c = xy[1] !== " " ? xy[1]! : xy[0]!;
	return c === "A" ? "A" : c === "D" ? "D" : c === "R" || c === "C" ? "R" : "M";
}

/** `git status --porcelain=v1 -z` entries: path, state, a rename's old path, a folder (its trailing `/`). */
export function parseStatus(out: string): Array<Pick<ChangedPath, "path" | "state" | "from" | "folder">> {
	const parts = out.split("\0");
	const files: Array<Pick<ChangedPath, "path" | "state" | "from" | "folder">> = [];
	for (let i = 0; i < parts.length; i++) {
		const entry = parts[i]!;
		if (entry.length < 4) continue;
		const xy = entry.slice(0, 2);
		const path = entry.slice(3);
		const state = stateOf(xy);
		if (xy[0] === "R" || xy[0] === "C") { files.push({ path, state, from: parts[++i] ?? "" }); continue; }
		files.push({ path, state, ...(path.endsWith("/") ? { folder: true as const } : {}) });
	}
	return files;
}

/**
 * A path as git prints it in a patch's `---`/`+++` lines, unquoted: C-style
 * quoting (`"b/quo\"te.ts"`, octal bytes as UTF-8) undone, and the tab git
 * puts after a name that holds a space dropped.
 */
export function unquoteGitPath(text: string): string {
	if (!text.startsWith('"')) return text.endsWith("\t") ? text.slice(0, -1) : text;
	const end = text.lastIndexOf('"');
	const body = text.slice(1, end > 0 ? end : undefined);
	const bytes: number[] = [];
	const escapes: Record<string, number> = { n: 10, t: 9, r: 13, a: 7, b: 8, f: 12, v: 11, "\\": 92, '"': 34 };
	for (let i = 0; i < body.length; i++) {
		const c = body[i]!;
		if (c !== "\\") { bytes.push(...Buffer.from(c, "utf8")); continue; }
		const next = body[i + 1] ?? "";
		if (/[0-7]/.test(next)) { bytes.push(parseInt(body.slice(i + 1, i + 4), 8)); i += 3; continue; }
		bytes.push(escapes[next] ?? next.charCodeAt(0));
		i += 1;
	}
	return Buffer.from(bytes).toString("utf8");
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

/** What counting an untracked file found. */
export interface FileCount { lines: number; binary: boolean; partial?: true; folder?: true }

/** An untracked file's lines, from its first MAX_COUNT_BYTES, off the event loop; a symlink's own text; a folder's none. */
export async function countFileLines(file: string): Promise<FileCount> {
	try {
		const info = await lstat(file);
		if (info.isDirectory()) return { lines: 0, binary: false, folder: true };
		if (info.isSymbolicLink()) return { lines: (await readlink(file)) ? 1 : 0, binary: false };
		const handle = await open(file, "r");
		try {
			const buffer = Buffer.alloc(Math.min(MAX_COUNT_BYTES, Math.max(1, info.size)));
			const { bytesRead } = await handle.read(buffer, 0, buffer.length, 0);
			const bytes = buffer.subarray(0, bytesRead);
			if (bytes.includes(0)) return { lines: 0, binary: true };
			let lines = 0;
			for (const byte of bytes) if (byte === 10) lines++;
			if (bytesRead > 0 && bytes[bytesRead - 1] !== 10) lines++;
			return { lines, binary: false, ...(info.size > MAX_COUNT_BYTES ? { partial: true as const } : {}) };
		} finally { await handle.close(); }
	} catch {
		return { lines: 0, binary: false };
	}
}

/** Runs each job, at most `width` at once, in order of their results. */
async function pool<T, R>(items: readonly T[], width: number, job: (item: T) => Promise<R>): Promise<R[]> {
	const out = new Array<R>(items.length);
	let next = 0;
	const lane = async () => { while (next < items.length) { const at = next++; out[at] = await job(items[at]!); } };
	await Promise.all(Array.from({ length: Math.min(width, items.length) }, lane));
	return out;
}

export interface ReadOptions {
	/** The most untracked files counted; MAX_COUNTED_FILES by default. */
	maxCounted?: number;
	count?: (file: string) => Promise<FileCount>;
}

/** What changed in the worktree at root, by path; undefined when it is no git worktree. */
export async function readTreeChanges(root: string, run: GitRun = gitRun, options: ReadOptions = {}): Promise<TreeChanges | undefined> {
	const count = options.count ?? countFileLines;
	const maxCounted = options.maxCounted ?? MAX_COUNTED_FILES;
	let status: string;
	try { status = await run(["status", "--porcelain=v1", "-z", "--untracked-files=all"], root); } catch { return undefined; }
	const entries = parseStatus(status);
	// A repository with no commit yet has no HEAD to compare with: its files are all added.
	const numstat = entries.some((e) => e.state !== "?") ? await run(["diff", "--no-ext-diff", "--numstat", "-z", "HEAD", "--"], root).catch(() => "") : "";
	const counts = parseNumstat(numstat);
	const untracked = entries.filter((e) => e.state === "?" && !e.folder);
	const counted = new Map<string, FileCount>();
	const read = await pool(untracked.slice(0, maxCounted), COUNT_AT_ONCE, (entry) => count(join(root, entry.path)));
	untracked.slice(0, maxCounted).forEach((entry, i) => counted.set(entry.path, read[i]!));
	const files = entries.map((entry): ChangedPath => {
		if (entry.folder) return { ...entry, added: 0, removed: 0 };
		if (entry.state === "?") {
			const c = counted.get(entry.path);
			if (!c) return { ...entry, added: 0, removed: 0, uncounted: true };
			return { ...entry, added: c.lines, removed: 0, ...(c.binary ? { binary: true } : {}), ...(c.partial ? { partial: true as const } : {}), ...(c.folder ? { folder: true as const } : {}) };
		}
		const c = counts.get(entry.path);
		return { ...entry, added: c?.added ?? 0, removed: c?.removed ?? 0, ...(c?.binary ? { binary: true } : {}) };
	}).sort((a, b) => a.path.localeCompare(b.path));
	return { root, name: basename(root) || root, files, added: files.reduce((n, f) => n + f.added, 0), removed: files.reduce((n, f) => n + f.removed, 0) };
}

/** The changes of each root, in order; roots that are no worktree are left out. */
export async function readChanges(roots: readonly string[], run: GitRun = gitRun, options: ReadOptions = {}): Promise<TreeChanges[]> {
	const read = await Promise.all([...new Set(roots)].map((root) => readTreeChanges(root, run, options)));
	return read.filter((tree): tree is TreeChanges => tree !== undefined);
}

/** Whether a tree's line totals are short of the truth: a file counted by its start, or not counted yet. */
export const inexact = (files: readonly ChangedPath[]): boolean => files.some((file) => file.partial || file.uncounted);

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
