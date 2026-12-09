/**
 * The changes view, /jhon:changes (T288 T5, S7, S5; lib/ui/panels/changes-view.ts):
 * the changed files of the session's worktrees on the left, grouped by
 * worktree (state letter, name, added and removed lines, folder), the chosen
 * file's diff on the right; keys to choose, fold a worktree, scroll, refresh,
 * show the diff alone and close, named in a hint row; enter opens the file in
 * the owner's editor at its first changed line, the view suspended around it
 * and read again on return. git runs when the view opens and on refresh,
 * never per frame.
 *
 *   cd shell && node --experimental-strip-types --test test/ui/changes-view.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync, unlinkSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { visibleWidth } from "@earendil-works/pi-tui";
import { ChangesView, DIFF_TOO_LARGE, loadChanges, loadDiff, CHANGES_VIEW_HINTS, type ChangesSnapshot, type FileDiff } from "../../lib/ui/panels/changes-view.ts";
import { gitRun, MAX_COUNT_BYTES, unquoteGitPath, type ChangedPath, type GitRun } from "../../lib/ui/conversation/changes-data.ts";
import { stripAnsi } from "../../lib/ui/primitives/index.ts";

const plain = { fg: (_role: string, text: string) => text, bold: (text: string) => text };
const DOWN = "\x1b[B";
const ENTER = "\r";
const ESC = "\x1b";

const SNAPSHOT: ChangesSnapshot = {
	trees: [
		{ root: "/repo/acme_app", name: "acme_app", added: 4, removed: 1, files: [
			{ path: "lib/bars.ts", state: "M", added: 2, removed: 1 },
			{ path: "notes.md", state: "?", added: 2, removed: 0 },
			{ path: "old.go", state: "D", added: 0, removed: 3 },
			{ path: "logo.png", state: "A", added: 0, removed: 0, binary: true },
		] },
		{ root: "/repo/wt-rates", name: "wt-rates", added: 1, removed: 0, files: [{ path: "rates.go", state: "M", added: 1, removed: 0 }] },
	],
	diffs: new Map([
		["/repo/acme_app\0lib/bars.ts", "diff --git a/lib/bars.ts b/lib/bars.ts\n--- a/lib/bars.ts\n+++ b/lib/bars.ts\n@@ -10,4 +10,5 @@\n ctx\n-old line\n+new line\n+another\n tail\n"],
		["/repo/acme_app\0notes.md", "@@ -0,0 +1,2 @@\n+a\n+b\n"],
		["/repo/acme_app\0old.go", "@@ -1,3 +0,0 @@\n-package x\n-\n-func F() {}\n"],
		["/repo/wt-rates\0rates.go", "@@ -1,1 +1,2 @@\n package r\n+var R = 1\n"],
	]),
};

function view(options: { snapshot?: ChangesSnapshot; open?: (file: string, line: number) => string | undefined; rows?: number; diff?: (root: string, file: ChangedPath) => Promise<FileDiff>; load?: () => Promise<ChangesSnapshot>; theme?: { fg(role: string, text: string): string } } = {}) {
	let loads = 0;
	const opened: Array<[string, number]> = [];
	let closed = false;
	// The view's reads in flight (a load, a chosen file's diff): settle waits for them, not for a number of loop turns. An
	// untracked file's diff is four fs calls on libuv's pool, which a loaded machine can finish after one setImmediate.
	const inflight = new Set<Promise<unknown>>();
	const tracked = <T>(read: Promise<T>): Promise<T> => {
		inflight.add(read);
		void read.then(() => inflight.delete(read), () => inflight.delete(read));
		return read;
	};
	const v = new ChangesView({
		theme: options.theme ?? plain,
		rows: () => options.rows ?? 20,
		load: () => tracked((async () => { loads++; return options.load ? options.load() : options.snapshot ?? SNAPSHOT; })()),
		open: options.open ?? ((file, line) => { opened.push([file, line]); return undefined; }),
		...(options.diff ? { diff: (root: string, file: ChangedPath) => tracked(options.diff!(root, file)) } : {}),
		onClose: () => { closed = true; },
		requestRender: () => {},
	});
	const turn = () => new Promise((resolve) => setImmediate(resolve));
	const settle = async () => {
		await turn();
		while (inflight.size) { await Promise.allSettled([...inflight]); await turn(); }
	};
	const lines = (width = 120) => v.render(width).map(stripAnsi);
	const press = async (key: string) => { v.handleInput(key); await settle(); await settle(); };
	return { v, lines, press, settle, loads: () => loads, opened, closed: () => closed };
}

test("the list groups the changed files by worktree: state letter, name, added and removed lines, folder; the chosen file's diff beside it; the hint row names the keys", async () => {
	const c = view();
	await c.settle();
	const rows = c.lines(120);
	assert.match(rows[0]!, /Changes {2}5 files · \+5 −1/);
	const text = rows.join("\n");
	for (const re of [/▾ acme_app +4 files/, /M bars\.ts +\+2 −1 +lib/, /\? notes\.md +\+2/, /D old\.go +−3/, /A logo\.png +bin/, /▾ wt-rates +1 file/, /M rates\.go +\+1/]) assert.match(text, re);
	assert.match(text, /\+new line/, "the first file is chosen: its diff on the right");
	assert.match(rows.at(-1)!, new RegExp(CHANGES_VIEW_HINTS.map((hint) => hint.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join(".*")), "the keys in one row");
	for (const row of rows) assert.ok(visibleWidth(row) <= 120, row);
	for (const width of [60, 80, 200]) for (const row of c.lines(width)) assert.ok(visibleWidth(row) <= width, `${width}: ${row}`);
});

test("keys: ↓ chooses the next file and its diff; space folds a worktree; PgDn scrolls the diff; d shows the diff alone; r reads again; esc closes", async () => {
	const c = view({ rows: 10 });
	await c.settle();
	await c.press(DOWN);
	assert.match(c.lines().join("\n"), /\+a\n?[\s\S]*\+b/, "notes.md's diff");
	await c.press(DOWN);
	await c.press(DOWN);
	assert.match(c.lines().join("\n"), /binary file: no diff to show/, "a binary file says so");
	await c.press(" ");
	assert.doesNotMatch(c.lines().join("\n"), /bars\.ts|notes\.md/, "its worktree folded: its files hidden");
	assert.match(c.lines().join("\n"), /▸ acme_app/);
	await c.press(" ");
	assert.match(c.lines().join("\n"), /bars\.ts/, "and back");
	const long: ChangesSnapshot = { trees: [{ root: "/r", name: "r", added: 40, removed: 0, files: [{ path: "a.txt", state: "?", added: 40, removed: 0 }] }], diffs: new Map([["/r\0a.txt", `@@ -0,0 +1,40 @@\n${Array.from({ length: 40 }, (_, i) => `+line ${i + 1}`).join("\n")}\n`]]) };
	const s = view({ snapshot: long, rows: 12 });
	await s.settle();
	assert.match(s.lines().join("\n"), /\+line 1\b/);
	await s.press("\x1b[6~");
	assert.doesNotMatch(s.lines().join("\n"), /\+line 1\b/, "PgDn scrolled the diff");
	await s.press("d");
	assert.doesNotMatch(s.lines().join("\n"), /\? a\.txt/, "the diff alone: no list");
	await s.press("d");
	assert.match(s.lines().join("\n"), /\? a\.txt/);
	assert.equal(s.loads(), 1);
	await s.press("r");
	assert.equal(s.loads(), 2, "r reads again");
	await s.press(ESC);
	assert.equal(s.closed(), true);
});

test("enter opens the chosen file in the owner's editor at its first changed line, an untracked one at 1, and reads again on return; a removed file has nothing to open", async () => {
	const c = view();
	await c.settle();
	await c.press(ENTER);
	assert.deepEqual(c.opened, [["/repo/acme_app/lib/bars.ts", 11]], "bars.ts changed from line 11");
	assert.equal(c.loads(), 2, "back from the editor, read again");
	await c.press(DOWN);
	await c.press(ENTER);
	assert.deepEqual(c.opened.at(-1), ["/repo/acme_app/notes.md", 1]);
	await c.press(DOWN);
	await c.press(ENTER);
	assert.equal(c.opened.length, 2, "a removed file opens nothing");
	assert.match(c.lines().join("\n"), /old\.go was removed: nothing to open/);
	const none = view({ open: () => "No editor: set $VISUAL or $EDITOR." });
	await none.settle();
	await none.press(ENTER);
	assert.match(none.lines().join("\n"), /No editor: set \$VISUAL or \$EDITOR\. .*\/repo\/acme_app\/lib\/bars\.ts/, "no editor: it says so and names the path");
});

test("git runs when the view opens and on refresh, never per frame: fifty frames spawn nothing", async (t) => {
	const root = mkdtempSync(join(tmpdir(), "jhon-changes-view-"));
	t.after(() => rmSync(root, { recursive: true, force: true }));
	const git = (...args: string[]) => execFileSync("git", ["-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false", ...args], { cwd: root, encoding: "utf8" });
	git("init", "-q", "-b", "main");
	writeFileSync(join(root, "a.ts"), "one\ntwo\n");
	writeFileSync(join(root, "b.ts"), "x\n");
	git("add", ".");
	git("commit", "-q", "-m", "base");
	writeFileSync(join(root, "a.ts"), "one\nTWO\n");
	unlinkSync(join(root, "b.ts"));
	writeFileSync(join(root, "c.ts"), "new\n");
	let spawns = 0;
	const run: GitRun = (args, cwd) => { spawns++; return gitRun(args, cwd); };
	const snapshot = await loadChanges([root], run);
	const opened = spawns;
	assert.ok(opened > 0 && opened <= 3, `one status, one numstat, one diff per worktree: ${opened}`);
	assert.deepEqual(snapshot.trees[0]!.files.map((f) => `${f.state} ${f.path}`), ["M a.ts", "D b.ts", "? c.ts"]);
	assert.match(snapshot.diffs.get(`${root}\0a.ts`)!, /-two\n\+TWO/);
	// T288 L10 A1: an untracked file's text is read when it is chosen, off the loop, never by git.
	assert.equal(snapshot.diffs.has(`${root}\0c.ts`), false);
	assert.match((await loadDiff(root, snapshot.trees[0]!.files[2]!, run)).text, /^@@ -0,0 \+1,1 @@\n\+new\n$/, "an untracked file: its lines, all added");
	assert.equal(spawns, opened, "and no git for it");
	// The view's last load, awaited instead of a fixed wait: its three reads run one after another, which a loaded
	// machine can take past any fixed time.
	let loaded: Promise<unknown> = Promise.resolve();
	const c = new ChangesView({ theme: plain, rows: () => 20, load: () => (loaded = loadChanges([root], run)), open: () => undefined, onClose() {}, requestRender() {} });
	const read = async () => { await loaded; await new Promise((resolve) => setImmediate(resolve)); };
	await read();
	const afterOpen = spawns;
	assert.equal(afterOpen - opened, opened, "opening the view read once");
	for (let i = 0; i < 50; i++) c.render(120);
	assert.equal(spawns, afterOpen, "fifty frames: no spawn");
	c.handleInput("r");
	await read();
	assert.equal(spawns, afterOpen + opened, "r: one read");
});

/** A repository at a fresh folder; `git` runs in it. */
function repository(t: { after(fn: () => void): void }) {
	const root = mkdtempSync(join(tmpdir(), "jhon-changes-view-"));
	t.after(() => rmSync(root, { recursive: true, force: true }));
	const git = (...args: string[]) => execFileSync("git", ["-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always", ...args], { cwd: root, encoding: "utf8" });
	git("init", "-q", "-b", "main");
	return { root, git };
}

// L10 B1: git ends a path that holds a space with a tab on the ---/+++ lines.
test("a file whose name has a space keeps its diff and opens at its first changed line", async (t) => {
	const { root, git } = repository(t);
	writeFileSync(join(root, "my file.ts"), "one\ntwo\n3\nfour\n");
	git("add", ".");
	git("commit", "-q", "-m", "base");
	writeFileSync(join(root, "my file.ts"), "one\ntwo\nthree\nfour\n");
	const snapshot = await loadChanges([root]);
	assert.match(snapshot.diffs.get(`${root}\0my file.ts`) ?? "", /\+three/, "the diff under the file's own path");
	const c = view({ snapshot });
	await c.settle();
	assert.match(c.lines().join("\n"), /\+three/);
	await c.press(ENTER);
	assert.deepEqual(c.opened, [[join(root, "my file.ts"), 3]]);
});

// L10 A4: a path git quotes keeps its diff.
test("a path git quotes (a double quote, a backslash, a newline, non-ASCII) keeps its diff", async (t) => {
	assert.equal(unquoteGitPath('"b/quo\\"te.ts"'), 'b/quo"te.ts');
	assert.equal(unquoteGitPath('"b/back\\\\slash.ts"'), "b/back\\slash.ts");
	assert.equal(unquoteGitPath('"b/new\\nline.ts"'), "b/new\nline.ts");
	assert.equal(unquoteGitPath('"b/na\\303\\257ve.ts"'), "b/naïve.ts", "octal bytes, UTF-8");
	assert.equal(unquoteGitPath("b/plain name.ts\t"), "b/plain name.ts", "the tab after a name with a space");
	const { root, git } = repository(t);
	const names = ['quo"te.ts', "back\\slash.ts", "new\nline.ts", "naïve.ts", "tab\tname.ts"];
	for (const name of names) writeFileSync(join(root, name), "a\nb\n");
	git("add", ".");
	git("commit", "-q", "-m", "base");
	for (const name of names) writeFileSync(join(root, name), "a\nB\n");
	git("-c", "core.quotePath=true", "status");
	const snapshot = await loadChanges([root]);
	assert.deepEqual(snapshot.trees[0]!.files.map((f) => f.path).sort(), [...names].sort());
	for (const name of names) assert.match(snapshot.diffs.get(`${root}\0${name}`) ?? "", /-b\n\+B/, JSON.stringify(name));
});

test("a submodule or an untracked folder has nothing to open; an untracked symlink shows its target's text, not the target's content", async (t) => {
	const { root, git } = repository(t);
	writeFileSync(join(root, "a.ts"), "the target's own content\n");
	git("add", ".");
	git("commit", "-q", "-m", "base");
	// An untracked repository inside: git lists it as a folder.
	mkdirSync(join(root, "vendor", "lib"), { recursive: true });
	execFileSync("git", ["init", "-q"], { cwd: join(root, "vendor", "lib") });
	writeFileSync(join(root, "vendor", "lib", "x.go"), "package x\n");
	symlinkSync("a.ts", join(root, "link.ts"));
	const snapshot = await loadChanges([root]);
	const files = snapshot.trees[0]!.files;
	const folder = files.find((f) => f.path.startsWith("vendor/lib"))!;
	assert.equal(folder.folder, true, JSON.stringify(files));
	const link = files.find((f) => f.path === "link.ts")!;
	const diff = await loadDiff(root, link);
	assert.match(diff.text, /^\+a\.ts$/m, "the link's own text");
	assert.doesNotMatch(diff.text, /target's own content/);
	const c = view({ snapshot, diff: (r, f) => loadDiff(r, f) });
	await c.settle();
	const rows = () => c.lines().join("\n");
	// link.ts is chosen first; the folder is next.
	await c.press(DOWN);
	assert.match(rows(), /▸ {2}\? lib\/ +vendor/);
	await c.press(ENTER);
	assert.deepEqual(c.opened, [], "no editor on a folder");
	assert.match(rows(), /a folder: nothing to open/);
});

test("one file whose diff is over the read's buffer does not drop the others' diffs; it says the diff is too large", async () => {
	const tooBig = Object.assign(new Error("stdout maxBuffer length exceeded"), { code: "ERR_CHILD_PROCESS_STDIO_MAXBUFFER" });
	const run: GitRun = async (args) => {
		if (args[0] === "status") return " M a.ts\0 M big.ts\0";
		if (args.includes("--numstat")) return "1\t0\ta.ts\0" + "900000\t0\tbig.ts\0";
		const path = args.at(-1);
		if (path === "--") throw tooBig;
		if (path === "big.ts") throw tooBig;
		return "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1 +1,2 @@\n x\n+y\n";
	};
	const snapshot = await loadChanges(["/r"], run);
	assert.equal(snapshot.diffs.size, 0, "the whole diff failed");
	const c = view({ snapshot, diff: (root, file) => loadDiff(root, file, run) });
	await c.settle(); await c.settle();
	assert.match(c.lines().join("\n"), /\+y/, "a.ts read on its own");
	await c.press(DOWN);
	await c.settle();
	assert.match(c.lines().join("\n"), new RegExp(DIFF_TOO_LARGE));
	await c.press("k");
	assert.match(c.lines().join("\n"), /\+y/, "and a.ts's still there");
});

test("an untracked file over 1 MiB is counted by its first 1 MiB and says so: +N… and the diff header", async (t) => {
	const { root, git } = repository(t);
	git("commit", "-q", "--allow-empty", "-m", "base");
	writeFileSync(join(root, "big.log"), "x".repeat(99) + "\n".repeat(1) + ("y".repeat(99) + "\n").repeat(Math.ceil((2 * MAX_COUNT_BYTES) / 100)));
	const snapshot = await loadChanges([root]);
	const file = snapshot.trees[0]!.files[0]!;
	assert.equal(file.partial, true);
	assert.equal(file.added, 10486, "the lines of its first 1 MiB (10,485 whole and the one it cuts)");
	const c = view({ snapshot, diff: (r, f) => loadDiff(r, f) });
	await c.settle(); await c.settle();
	const rows = c.lines().join("\n");
	assert.match(rows, /\? big\.log {2}\+10486…/);
	assert.match(rows, /counted from its first 1 MiB/);
});

test("past MAX_COUNTED_FILES untracked files the rest are shown without a count until chosen; then their count shows", async (t) => {
	const { root, git } = repository(t);
	git("commit", "-q", "--allow-empty", "-m", "base");
	for (let i = 0; i < 30; i++) writeFileSync(join(root, `f${String(i).padStart(2, "0")}.txt`), "a\nb\nc\n");
	const snapshot = await loadChanges([root], gitRun, { maxCounted: 10 });
	const files = snapshot.trees[0]!.files;
	assert.equal(files.filter((f) => f.uncounted).length, 20);
	assert.equal(files.filter((f) => !f.uncounted && f.added === 3).length, 10);
	const c = view({ snapshot, diff: (r, f) => loadDiff(r, f), rows: 40 });
	await c.settle();
	assert.match(c.lines().join("\n"), /\? f29\.txt *(│|$)/m, "no count yet");
	for (let i = 0; i < 30; i++) await c.press(DOWN);
	await c.settle();
	assert.match(c.lines().join("\n"), /\? f29\.txt {2}\+3/, "chosen: its count");
});

test("after the editor exits, non-zero included, the view reads git again; with no editor it does not", async () => {
	const failed = view({ open: () => "The editor (vi) ended with code 1." });
	await failed.settle();
	await failed.press(ENTER);
	assert.equal(failed.loads(), 2, "the editor ran: read again");
	assert.match(failed.lines().join("\n"), /ended with code 1/);
	const none = view({ open: () => "No editor: set $VISUAL or $EDITOR." });
	await none.settle();
	await none.press(ENTER);
	assert.equal(none.loads(), 1, "no editor ran: nothing to read again");
});


// pi's theme is an object whose fg reads its own fields: a view that takes fg off it and calls it bare ends the session.
test("the view paints with a theme whose fg reads its own fields", async () => {
	class OwnFieldsTheme {
		private readonly marks = new Map([["accent", "*"]]);
		fg(role: string, text: string): string { return (this.marks.get(role) ?? "") + text; }
	}
	const c = view({ theme: new OwnFieldsTheme() });
	await c.settle();
	assert.ok(c.v.render(100).some((row) => row.includes("lib/bars.ts")), c.v.render(100).join("\n"));
	await c.press("d");
	assert.ok(c.v.render(100).length > 0);
});
