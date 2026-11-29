/**
 * shell/lib/ui/changes-view.ts — the changes view, /jhon:changes (T288 T5,
 * S7, S5), the command the side column's CHANGES names.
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
 * git runs when the view opens, on r, and when the editor returns
 * (loadChanges: one status, one numstat and one diff per worktree), never
 * per frame: a frame draws what the last load read.
 */
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { Key, matchesKey, visibleWidth } from "@earendil-works/pi-tui";
import { asciiText, clip } from "./primitives/index.ts";
import { firstChangedLine, gitRun, readChanges, MAX_COUNT_BYTES, type ChangedPath, type GitRun, type TreeChanges } from "./changes-data.ts";
import { sanitizeTerminalText } from "./terminal-theme.ts";

/** What one load read: each worktree's changed files, and each file's diff by `<root>\0<path>`. */
export interface ChangesSnapshot {
	trees: TreeChanges[];
	diffs: Map<string, string>;
}

const key = (root: string, path: string) => `${root}\0${path}`;
/** The most lines of an untracked file the view shows. */
const UNTRACKED_LINES = 2000;

/** The path a `diff --git` section is about: the new file's, or the old one's for a removal. */
function sectionPath(section: string): string | undefined {
	const plus = /^\+\+\+ b\/(.*)$/m.exec(section);
	if (plus) return plus[1];
	const minus = /^--- a\/(.*)$/m.exec(section);
	if (minus) return minus[1];
	return /^diff --git a\/.* b\/(.*)$/m.exec(section)?.[1];
}

/** An untracked text file as a diff: every line added. */
function untrackedDiff(file: string): string {
	let text: string;
	try { text = readFileSync(file).subarray(0, MAX_COUNT_BYTES).toString("utf8"); } catch { return ""; }
	const lines = text.split("\n");
	if (lines.at(-1) === "") lines.pop();
	const shown = lines.slice(0, UNTRACKED_LINES);
	return `@@ -0,0 +1,${lines.length} @@\n${shown.map((line) => `+${line}`).join("\n")}\n`;
}

/** The session's worktrees' changes and their diffs: git once per worktree for each of status, numstat and diff. */
export async function loadChanges(roots: readonly string[], run: GitRun = gitRun): Promise<ChangesSnapshot> {
	const trees = await readChanges(roots, run);
	const diffs = new Map<string, string>();
	await Promise.all(trees.map(async (tree) => {
		if (tree.files.some((file) => file.state !== "?" && !file.binary)) {
			// The owner's diff settings (a mnemonic prefix, colour, an external diff) never shape what is parsed.
			const out = await run(["-c", "core.quotePath=false", "diff", "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/", "HEAD", "--"], tree.root).catch(() => "");
			for (const section of out.split(/^(?=diff --git )/m)) {
				const path = sectionPath(section);
				if (path) diffs.set(key(tree.root, path), section);
			}
		}
		for (const file of tree.files) if (file.state === "?" && !file.binary) diffs.set(key(tree.root, file.path), untrackedDiff(join(tree.root, file.path)));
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
			const items = this.items();
			const again = was === undefined ? -1 : items.findIndex((item) => key(item.tree.root, item.file?.path ?? "") === was);
			this.selected = again >= 0 ? again : Math.max(0, items.findIndex((item) => item.file !== undefined));
			if (again < 0) this.diffTop = 0;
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

	private lines(added: number, removed: number, binary = false): string {
		if (binary) return "bin";
		return [added || !removed ? `+${added}` : "", removed ? `${this.deps.ascii ? "-" : "−"}${removed}` : ""].filter(Boolean).join(" ");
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
		const diff = this.snapshot?.diffs.get(key(item.tree.root, item.file.path)) ?? "";
		const line = item.file.state === "?" ? 1 : firstChangedLine(diff);
		const problem = this.deps.open(path, line);
		if (problem) { this.message = `${problem} ${path}`; return; }
		// Back from the editor: the file may have moved.
		this.reload();
	}

	render(width: number): string[] {
		const w = Math.max(20, Math.floor(width));
		const h = Math.max(6, this.deps.rows());
		const { fg } = this.deps.theme;
		const bold = (text: string) => (this.deps.theme.bold ? this.deps.theme.bold(text) : text);
		const fit = (text: string, cells: number) => {
			const cut = visibleWidth(text) > cells ? clip(text, cells, { ascii: this.deps.ascii ?? false }) : text;
			return cut + " ".repeat(Math.max(0, cells - visibleWidth(cut)));
		};
		const rule = fg("border", (this.deps.ascii ? "-" : "─").repeat(w));
		const trees = (this.snapshot?.trees ?? []).filter((tree) => tree.files.length);
		const files = trees.reduce((n, tree) => n + tree.files.length, 0);
		const totals = this.lines(trees.reduce((n, t) => n + t.added, 0), trees.reduce((n, t) => n + t.removed, 0));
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
		const { fg } = this.deps.theme;
		const mark = chosen ? fg("accent", this.deps.ascii ? ">" : "▸") : " ";
		if (!item.file) {
			const folded = this.folded.has(item.tree.root);
			const count = `${item.tree.files.length} ${item.tree.files.length === 1 ? "file" : "files"}`;
			const name = `${mark}${fg("muted", this.deps.ascii ? (folded ? ">" : "v") : folded ? "▸" : "▾")} ${fg("text", clean(item.tree.name))}`;
			const left = clip(name, Math.max(1, cells - count.length - 1), { ascii: this.deps.ascii ?? false });
			return `${left}${" ".repeat(Math.max(1, cells - visibleWidth(left) - count.length))}${fg("dim", count)}`;
		}
		const file = item.file;
		const at = file.path.lastIndexOf("/");
		const name = clean(at >= 0 ? file.path.slice(at + 1) : file.path);
		const folder = at >= 0 ? clean(file.path.slice(0, at)) : "";
		const lines = this.lines(file.added, file.removed, file.binary);
		const role = (chosen ? "accent" : "text");
		return `${mark}  ${fg(STATE_ROLE[file.state] ?? "dim", file.state)} ${fg(role, name)}  ${fg("muted", this.text(lines))}${folder ? `  ${fg("dim", folder)}` : ""}`;
	}

	private diffRows(item: Item | undefined, cells: number, body: number): string[] {
		const { fg } = this.deps.theme;
		if (!item) return [];
		if (!item.file) {
			return [fg("text", clean(item.tree.name)), fg("dim", clean(item.tree.root)), fg("muted", this.text(`${item.tree.files.length} files · ${this.lines(item.tree.added, item.tree.removed)}`))];
		}
		const file = item.file;
		const header = `${fg("text", clean(file.path))}  ${fg("dim", STATE_WORD[file.state] ?? file.state)}${file.from ? fg("dim", ` from ${clean(file.from)}`) : ""}`;
		if (file.binary) return [header, "", fg("muted", "binary file: no diff to show")];
		const text = this.snapshot?.diffs.get(key(item.tree.root, file.path)) ?? "";
		const lines = text.split("\n").filter((line) => line !== "" && !/^(diff --git |index |--- |\+\+\+ |new file mode|deleted file mode|similarity index|rename (from|to) )/.test(line));
		if (!lines.length) return [header, "", fg("muted", "no diff to show")];
		const room = Math.max(1, body - 1);
		this.diffTop = Math.max(0, Math.min(this.diffTop, Math.max(0, lines.length - room)));
		const paint = (line: string) => fg(line.startsWith("+") ? "success" : line.startsWith("-") ? "error" : line.startsWith("@@") ? "accent" : "dim", clip(clean(line), cells, { ascii: this.deps.ascii ?? false }));
		return [header, ...lines.slice(this.diffTop, this.diffTop + room).map(paint)];
	}
}
