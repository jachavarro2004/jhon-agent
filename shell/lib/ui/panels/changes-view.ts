/**
 * shell/lib/ui/panels/changes-view.ts — the changes view, /jhon:changes (T288 T5,
 * S7, S5), the command the side column's FILES names.
 *
 *    Changes  5 files · +5 −1                                    2 worktrees
 *   ────────────────────────────────────────────────────────────────────────
 *    ▾ acme_app            4 files │ lib/bars.ts  modified
 *    ▸ M bars.ts  +2 −1  lib       │ @@ -10,4 +10,5 @@
 *      ? notes.md  +2              │  ctx
 *      D old.go  −3                │ -old line
 *    ▾ wt-rates             1 file │ +new line
 *   ────────────────────────────────────────────────────────────────────────
 *    ↑↓ choose · space fold · PgUp/PgDn scroll · enter open · r refresh · …
 *
 * On the left the changed files of the session's worktrees, grouped by
 * worktree: each its state letter (M, A, D, R, U, `?` untracked), its name,
 * its added and removed lines and its folder; on the right the chosen file's
 * diff against HEAD (an untracked file's lines all added; a binary file says
 * it has none). Keys: ↑/↓ (j/k) choose, space (←/→) folds the chosen
 * worktree, PgUp/PgDn (ctrl+u/ctrl+d) scroll the diff, enter opens the chosen
 * file in the owner's editor at its first changed line (an untracked one at
 * its first line; a removed one has nothing to open, and says so), r reads
 * again, d shows the diff alone, esc (q) closes.
 *
 * git runs when the view opens, on r, and when the editor returns, ended
 * well or not (loadChanges: one status, one numstat and one diff per
 * worktree), never per frame: a frame draws what the last load read. What a
 * load does not hold is read when its file is chosen, once (loadDiff): an
 * untracked file's text, off the event loop and its first MAX_COUNT_BYTES
 * (T288 L10 A1, A3: counted from there, `+N…`, and its header says so), and,
 * when a worktree's whole diff was over the buffer, each file's own diff (one
 * still over it says DIFF_TOO_LARGE; L10 A2). A path git quotes or ends with
 * a tab keeps its diff (L10 B1, A4: unquoteGitPath); a folder (a submodule,
 * an untracked repository inside) has nothing to open.
 */
import { statSync } from "node:fs";
import { lstat, open as openFile, readlink } from "node:fs/promises";
import { join } from "node:path";
import { Key, matchesKey, visibleWidth } from "@earendil-works/pi-tui";
import { asciiText, clip } from "../primitives/index.ts";
import { firstChangedLine, gitRun, inexact, overBuffer, readChanges, unquoteGitPath, MAX_COUNT_BYTES, type ChangedPath, type GitRun, type ReadOptions, type TreeChanges } from "../conversation/changes-data.ts";
import { NO_EDITOR } from "./jhon-panel-editor.ts";
import { sanitizeTerminalText } from "../components/terminal-theme.ts";

/** What one load read: each worktree's changed files, and each file's diff by `<root>\0<path>`. */
export interface ChangesSnapshot {
	trees: TreeChanges[];
	diffs: Map<string, string>;
}

const key = (root: string, path: string) => `${root}\0${path}`;
/** The most lines of an untracked file the view shows. */
const UNTRACKED_LINES = 2000;
/** What a file whose diff is over the read's buffer says. */
export const DIFF_TOO_LARGE = "diff too large to show";
/** Where a count from a file's first MAX_COUNT_BYTES says so. */
export const PARTIAL_NOTE = "lines counted from its first 1 MiB";
/** The flags every diff is read with: the owner's diff settings (a mnemonic prefix, colour, an external diff) never shape what is parsed. */
const DIFF_FLAGS = ["-c", "core.quotePath=false", "diff", "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/"];

/** The path a `diff --git` section is about, as its `+++` line names it (the `---` one for a removal), unquoted. */
export function sectionPath(section: string): string | undefined {
	const side = (mark: "+++" | "---", prefix: string): string | undefined => {
		const line = section.split("\n").find((l) => l.startsWith(`${mark} `));
		if (!line) return undefined;
		const path = unquoteGitPath(line.slice(4));
		return path.startsWith(prefix) ? path.slice(prefix.length) : undefined;
	};
	return side("+++", "b/") ?? side("---", "a/");
}

/** A file's diff, read when it is chosen: its text, and for an untracked file what counting it found. */
export interface FileDiff {
	text: string;
	tooLarge?: true;
	/** An untracked file's lines, and whether they are of its first MAX_COUNT_BYTES only. */
	lines?: number;
	partial?: true;
}

/** An untracked file as a diff, every line added, from its first MAX_COUNT_BYTES, off the event loop; a symlink's own text. */
async function untrackedDiff(file: string): Promise<FileDiff> {
	let text: string;
	let partial = false;
	try {
		const info = await lstat(file);
		if (info.isSymbolicLink()) text = `${await readlink(file)}\n`;
		else {
			const handle = await openFile(file, "r");
			try {
				const buffer = Buffer.alloc(Math.min(MAX_COUNT_BYTES, Math.max(1, info.size)));
				const { bytesRead } = await handle.read(buffer, 0, buffer.length, 0);
				text = buffer.subarray(0, bytesRead).toString("utf8");
				partial = info.size > MAX_COUNT_BYTES;
			} finally { await handle.close(); }
		}
	} catch { return { text: "" }; }
	const lines = text.split("\n");
	if (lines.at(-1) === "") lines.pop();
	const shown = lines.slice(0, UNTRACKED_LINES);
	return { text: `@@ -0,0 +1,${lines.length} @@\n${shown.map((line) => `+${line}`).join("\n")}\n`, lines: lines.length, ...(partial ? { partial: true as const } : {}) };
}

/** One file's diff: an untracked file's text, or its own `git diff`; DIFF_TOO_LARGE past the read's buffer. */
export async function loadDiff(root: string, file: ChangedPath, run: GitRun = gitRun): Promise<FileDiff> {
	if (file.state === "?") return untrackedDiff(join(root, file.path));
	try {
		return { text: await run([...DIFF_FLAGS, "HEAD", "--", ...(file.from ? [file.from] : []), file.path], root) };
	} catch (error) {
		return overBuffer(error) ? { text: "", tooLarge: true } : { text: "" };
	}
}

/**
 * The session's worktrees' changes and their tracked files' diffs: git once
 * per worktree for each of status, numstat and diff. A worktree whose whole
 * diff is over the buffer holds none; its files are read one by one when
 * chosen (loadDiff). Untracked files' text is read when chosen too.
 */
export async function loadChanges(roots: readonly string[], run: GitRun = gitRun, options: ReadOptions = {}): Promise<ChangesSnapshot> {
	const trees = await readChanges(roots, run, options);
	const diffs = new Map<string, string>();
	await Promise.all(trees.map(async (tree) => {
		if (!tree.files.some((file) => file.state !== "?" && !file.binary)) return;
		const out = await run([...DIFF_FLAGS, "HEAD", "--"], tree.root).catch(() => "");
		for (const section of out.split(/^(?=diff --git )/m)) {
			const path = sectionPath(section);
			if (path) diffs.set(key(tree.root, path), section);
		}
	}));
	return { trees, diffs };
}

/** The view's keys, as its hint row names them. */
export const CHANGES_VIEW_HINTS = ["↑↓ choose", "space fold", "PgUp/PgDn scroll", "enter open", "r refresh", "d diff only", "esc close"] as const;

export interface ChangesViewTheme {
	fg(role: string, text: string): string;
	bold?(text: string): string;
}

export interface ChangesViewDeps {
	theme: ChangesViewTheme;
	/** The terminal's rows: the view's height. */
	rows: () => number;
	/** Reads git: when the view opens, on r, and when the editor returns. */
	load: () => Promise<ChangesSnapshot>;
	/** Opens a file in the owner's editor at a line; why it could not, or undefined. */
	open: (file: string, line: number) => string | undefined;
	/** Reads a chosen file's diff a load did not hold (loadDiff); without it, such a file shows none. */
	diff?: (root: string, file: ChangedPath) => Promise<FileDiff>;
	onClose: () => void;
	requestRender: () => void;
	ascii?: boolean;
}

type Item = { tree: TreeChanges; file?: ChangedPath };

const STATE_ROLE: Record<string, string> = { M: "warning", A: "success", "?": "success", D: "error", R: "accent", U: "error" };
const STATE_WORD: Record<string, string> = { M: "modified", A: "added", "?": "untracked", D: "removed", R: "renamed", U: "unmerged" };
const clean = (text: string) => sanitizeTerminalText(text.replace(/[\r\t]/g, " "));

export class ChangesView {
	private snapshot: ChangesSnapshot | undefined;
	private failed: string | undefined;
	private readonly folded = new Set<string>();
	private selected = 0;
	private listTop = 0;
	private diffTop = 0;
	private diffOnly = false;
	private message: string | undefined;
	private readonly deps: ChangesViewDeps;
	private loading = 0;
	/** The diffs read one by one since the last load, and those being read. */
	private readonly fetched = new Map<string, FileDiff>();
	private readonly fetching = new Set<string>();

	constructor(deps: ChangesViewDeps) {
		this.deps = deps;
		this.reload();
	}

	/** Reads git again, keeping the chosen file where it still is. */
	private reload(): void {
		const chosen = this.items()[this.selected];
		const was = chosen ? key(chosen.tree.root, chosen.file?.path ?? "") : undefined;
		const seq = ++this.loading;
		void this.deps.load().then((snapshot) => {
			if (seq !== this.loading) return;
			this.snapshot = snapshot;
			this.failed = undefined;
			this.fetched.clear();
			const items = this.items();
			const again = was === undefined ? -1 : items.findIndex((item) => key(item.tree.root, item.file?.path ?? "") === was);
			this.selected = again >= 0 ? again : Math.max(0, items.findIndex((item) => item.file !== undefined));
			if (again < 0) this.diffTop = 0;
			this.fetchChosen();
			this.deps.requestRender();
		}, (error: unknown) => {
			if (seq !== this.loading) return;
			this.failed = `git could not say: ${error instanceof Error ? error.message : String(error)}`;
			this.deps.requestRender();
		});
	}

	private items(): Item[] {
		const items: Item[] = [];
		for (const tree of this.snapshot?.trees ?? []) {
			if (!tree.files.length) continue;
			items.push({ tree });
			if (!this.folded.has(tree.root)) for (const file of tree.files) items.push({ tree, file });
		}
		return items;
	}

	private text(value: string): string { return this.deps.ascii ? asciiText(value) : value; }

	/** `+2 −1`; `+10382…` counted from a file's start; nothing for a file not counted yet or a folder. */
	private lines(added: number, removed: number, binary = false, inexactCount = false): string {
		if (binary) return "bin";
		const more = inexactCount ? (this.deps.ascii ? "~" : "…") : "";
		return [added || !removed ? `+${added}${more}` : "", removed ? `${this.deps.ascii ? "-" : "−"}${removed}` : ""].filter(Boolean).join(" ");
	}

	/** A file's diff: the load's, else the one read for it, else none yet. Never reads: a frame calls it. */
	private diffOf(item: Item): FileDiff | undefined {
		const k = key(item.tree.root, item.file!.path);
		const whole = this.snapshot?.diffs.get(k);
		return whole !== undefined ? { text: whole } : this.fetched.get(k);
	}

	/** Reads the chosen file's diff when the load did not hold it, once: on a choice or a load, never in a frame. */
	private fetchChosen(): void {
		const item = this.items()[this.selected];
		const file = item?.file;
		if (!item || !file || !this.deps.diff || file.binary || file.folder || this.diffOf(item)) return;
		const k = key(item.tree.root, file.path);
		if (!this.fetching.has(k)) {
			this.fetching.add(k);
			const seq = this.loading;
			void this.deps.diff(item.tree.root, file).then((diff) => {
				this.fetching.delete(k);
				if (seq !== this.loading) return;
				this.fetched.set(k, diff);
				// Read now: an uncounted file's lines are known.
				if (diff.lines !== undefined && file.state === "?") {
					delete file.uncounted;
					file.added = diff.lines;
					if (diff.partial) file.partial = true;
				}
				this.deps.requestRender();
			}, () => { this.fetching.delete(k); });
		}
	}

	invalidate(): void {}

	handleInput(data: string): void {
		const items = this.items();
		const page = Math.max(1, this.deps.rows() - 6);
		this.message = undefined;
		if (matchesKey(data, Key.escape) || data === "q") { this.deps.onClose(); return; }
		if (data === "j" || matchesKey(data, Key.down)) this.choose(Math.min(items.length - 1, this.selected + 1));
		else if (data === "k" || matchesKey(data, Key.up)) this.choose(Math.max(0, this.selected - 1));
		else if (data === " " || matchesKey(data, Key.left) || matchesKey(data, Key.right)) this.fold();
		else if (matchesKey(data, Key.pageDown) || matchesKey(data, Key.ctrl("d"))) this.diffTop += page;
		else if (matchesKey(data, Key.pageUp) || matchesKey(data, Key.ctrl("u"))) this.diffTop = Math.max(0, this.diffTop - page);
		else if (data === "d") this.diffOnly = !this.diffOnly;
		else if (data === "r") this.reload();
		else if (matchesKey(data, Key.enter)) this.openChosen();
		else return;
		this.deps.requestRender();
	}

	private choose(index: number): void {
		if (index === this.selected || index < 0) return;
		this.selected = index;
		this.diffTop = 0;
		this.fetchChosen();
	}

	/** Folds or unfolds the chosen row's worktree; the choice moves to it. */
	private fold(): void {
		const item = this.items()[this.selected];
		if (!item) return;
		if (this.folded.has(item.tree.root)) this.folded.delete(item.tree.root);
		else this.folded.add(item.tree.root);
		this.selected = Math.max(0, this.items().findIndex((x) => x.tree.root === item.tree.root && !x.file));
		this.diffTop = 0;
	}

	private openChosen(): void {
		const item = this.items()[this.selected];
		if (!item?.file) return;
		const path = join(item.tree.root, item.file.path);
		if (item.file.state === "D") { this.message = `${item.file.path} was removed: nothing to open`; return; }
		if (item.file.folder || isFolder(path)) { this.message = `${item.file.path} is a folder: nothing to open`; return; }
		const diff = this.diffOf(item)?.text ?? "";
		const line = item.file.state === "?" ? 1 : firstChangedLine(diff);
		const problem = this.deps.open(path, line);
		if (problem) this.message = `${problem} ${path}`;
		// Back from the editor, ended well or not: the file may have moved. No editor ran: nothing moved.
		if (problem !== NO_EDITOR) this.reload();
	}

	/** The theme's fg, called on the theme: pi's reads its own fields, and taken off it bare it throws. */
	private readonly fg = (role: string, text: string): string => this.deps.theme.fg(role, text);

	render(width: number): string[] {
		const w = Math.max(20, Math.floor(width));
		const h = Math.max(6, this.deps.rows());
		const fg = this.fg;
		const bold = (text: string) => (this.deps.theme.bold ? this.deps.theme.bold(text) : text);
		const fit = (text: string, cells: number) => {
			const cut = visibleWidth(text) > cells ? clip(text, cells, { ascii: this.deps.ascii ?? false }) : text;
			return cut + " ".repeat(Math.max(0, cells - visibleWidth(cut)));
		};
		const rule = fg("border", (this.deps.ascii ? "-" : "─").repeat(w));
		const trees = (this.snapshot?.trees ?? []).filter((tree) => tree.files.length);
		const files = trees.reduce((n, tree) => n + tree.files.length, 0);
		const totals = this.lines(trees.reduce((n, t) => n + t.added, 0), trees.reduce((n, t) => n + t.removed, 0), false, trees.some((tree) => inexact(tree.files)));
		const said = !this.snapshot ? (this.failed ?? "reading git…") : files ? `${files} ${files === 1 ? "file" : "files"} · ${totals}` : "nothing changed";
		const right = trees.length > 1 ? `${trees.length} worktrees` : "";
		const head = ` ${bold(fg("text", "Changes"))}  ${fg("muted", this.text(said))}`;
		const title = fit(head, w - visibleWidth(right) - 1) + fg("dim", right) + " ";
		const body = h - 5;
		const items = this.items();
		const listW = this.diffOnly ? 0 : Math.max(24, Math.min(56, Math.round(w * 0.4)));
		const diffW = this.diffOnly ? w - 2 : w - listW - 3;
		// The list, scrolled so the chosen row shows.
		if (this.selected < this.listTop) this.listTop = this.selected;
		if (this.selected >= this.listTop + body) this.listTop = this.selected - body + 1;
		const list = items.slice(this.listTop, this.listTop + body).map((item, i) => this.itemRow(item, this.listTop + i === this.selected, listW));
		const diff = this.diffRows(items[this.selected], diffW, body);
		const rows = [title, rule];
		for (let i = 0; i < body; i++) {
			const left = this.diffOnly ? "" : `${fit(list[i] ?? "", listW)} ${fg("border", this.deps.ascii ? "|" : "│")} `;
			rows.push(this.diffOnly ? ` ${fit(diff[i] ?? "", diffW)} ` : `${left}${fit(diff[i] ?? "", diffW)}`);
		}
		rows.push(rule);
		rows.push(fit(this.message ? ` ${fg("warning", this.text(clean(this.message)))}` : "", w));
		rows.push(fit(` ${fg("dim", this.text(CHANGES_VIEW_HINTS.join(" · ")))}`, w));
		return rows;
	}

	private itemRow(item: Item, chosen: boolean, cells: number): string {
		const fg = this.fg;
		const mark = chosen ? fg("accent", this.deps.ascii ? ">" : "▸") : " ";
		if (!item.file) {
			const folded = this.folded.has(item.tree.root);
			const count = `${item.tree.files.length} ${item.tree.files.length === 1 ? "file" : "files"}`;
			const name = `${mark}${fg("muted", this.deps.ascii ? (folded ? ">" : "v") : folded ? "▸" : "▾")} ${fg("text", clean(item.tree.name))}`;
			const left = clip(name, Math.max(1, cells - count.length - 1), { ascii: this.deps.ascii ?? false });
			return `${left}${" ".repeat(Math.max(1, cells - visibleWidth(left) - count.length))}${fg("dim", count)}`;
		}
		const file = item.file;
		const shown = file.path.replace(/\/+$/, "");
		const at = shown.lastIndexOf("/");
		const name = clean(at >= 0 ? shown.slice(at + 1) : shown);
		const folder = at >= 0 ? clean(shown.slice(0, at)) : "";
		const lines = file.uncounted || file.folder ? "" : this.lines(file.added, file.removed, file.binary, file.partial);
		const role = (chosen ? "accent" : "text");
		return `${mark}  ${fg(STATE_ROLE[file.state] ?? "dim", file.state)} ${fg(role, `${name}${file.folder ? "/" : ""}`)}${lines ? `  ${fg("muted", this.text(lines))}` : ""}${folder ? `  ${fg("dim", folder)}` : ""}`;
	}

	private diffRows(item: Item | undefined, cells: number, body: number): string[] {
		const fg = this.fg;
		if (!item) return [];
		if (!item.file) {
			return [fg("text", clean(item.tree.name)), fg("dim", clean(item.tree.root)), fg("muted", this.text(`${item.tree.files.length} files · ${this.lines(item.tree.added, item.tree.removed)}`))];
		}
		const file = item.file;
		const header = `${fg("text", clean(file.path))}  ${fg("dim", file.folder ? "a folder" : STATE_WORD[file.state] ?? file.state)}${file.from ? fg("dim", ` from ${clean(file.from)}`) : ""}${file.partial ? fg("dim", ` · ${PARTIAL_NOTE}`) : ""}`;
		if (file.binary) return [header, "", fg("muted", "binary file: no diff to show")];
		if (file.folder) return [header, "", fg("muted", "a folder: nothing to show")];
		const diff = this.diffOf(item);
		if (diff?.tooLarge) return [header, "", fg("muted", DIFF_TOO_LARGE)];
		if (!diff && this.deps.diff) return [header, "", fg("muted", "reading…")];
		const text = diff?.text ?? "";
		const lines = text.split("\n").filter((line) => line !== "" && !/^(diff --git |index |--- |\+\+\+ |new file mode|deleted file mode|similarity index|rename (from|to) )/.test(line));
		if (!lines.length) return [header, "", fg("muted", "no diff to show")];
		const room = Math.max(1, body - 1);
		this.diffTop = Math.max(0, Math.min(this.diffTop, Math.max(0, lines.length - room)));
		const paint = (line: string) => fg(line.startsWith("+") ? "success" : line.startsWith("-") ? "error" : line.startsWith("@@") ? "accent" : "dim", clip(clean(line), cells, { ascii: this.deps.ascii ?? false }));
		return [header, ...lines.slice(this.diffTop, this.diffTop + room).map(paint)];
	}
}

/** Whether a path is a folder (a submodule): asked on enter, never in a frame. */
function isFolder(path: string): boolean {
	try { return statSync(path).isDirectory(); } catch { return false; }
}
