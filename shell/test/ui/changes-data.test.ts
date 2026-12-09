/**
 * What changed in the session's worktrees, as git says it (T288 S6, S7;
 * lib/ui/conversation/changes-data.ts): the parsing, a real repository, the first changed
 * line, and the feed's pace (coalesced events, a slow poll, no read of its
 * own between them).
 *
 *   cd shell && node --experimental-strip-types --test test/ui/changes-data.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync, unlinkSync, writeFileSync, renameSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { createChangesFeed, firstChangedLine, parseNumstat, parseStatus, readFileDiff, readTreeChanges, type TreeChanges } from "../../lib/ui/conversation/changes-data.ts";

test("git's porcelain v1 and numstat, NUL-separated: states, renames, binary files", () => {
	assert.deepEqual(parseStatus(" M a.ts\0?? new.md\0D  gone.go\0R  b.go\0c.go\0UU both.ts\0A  added.ts\0"), [
		{ path: "a.ts", state: "M" }, { path: "new.md", state: "?" }, { path: "gone.go", state: "D" },
		{ path: "b.go", state: "R", from: "c.go" }, { path: "both.ts", state: "U" }, { path: "added.ts", state: "A" },
	]);
	const counts = parseNumstat("3\t1\ta.ts\0-\t-\tlogo.png\0" + "2\t0\t\0c.go\0b.go\0");
	assert.deepEqual(Object.fromEntries(counts), { "a.ts": { added: 3, removed: 1, binary: false }, "logo.png": { added: 0, removed: 0, binary: true }, "b.go": { added: 2, removed: 0, binary: false } });
	assert.deepEqual(parseStatus(""), []);
});

test("a diff's first changed line, in the new file; 1 when it has none", () => {
	assert.equal(firstChangedLine("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -10,3 +12,4 @@ fn\n-a\n+b\n"), 12);
	assert.equal(firstChangedLine("@@ -0,0 +1 @@\n+x\n"), 1);
	assert.equal(firstChangedLine(""), 1);
	assert.equal(firstChangedLine("@@ -3 +0,0 @@\n-x\n"), 1, "a removed file's diff: line 1");
});

test("a real worktree: a modified file, an untracked one, a deleted one, a rename and a binary file, with their lines", async (t) => {
	const root = mkdtempSync(join(tmpdir(), "jhon-changes-"));
	t.after(() => rmSync(root, { recursive: true, force: true }));
	const git = (...args: string[]) => execFileSync("git", ["-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false", ...args], { cwd: root, encoding: "utf8" });
	git("init", "-q", "-b", "main");
	writeFileSync(join(root, "a.ts"), "one\ntwo\nthree\n");
	writeFileSync(join(root, "gone.go"), "package x\n");
	writeFileSync(join(root, "old.go"), "package y\n\nfunc F() {}\n");
	git("add", ".");
	git("commit", "-q", "-m", "base");
	writeFileSync(join(root, "a.ts"), "one\nTWO\nthree\nfour\n");
	writeFileSync(join(root, "notes.md"), "a\nb\nc");
	writeFileSync(join(root, "logo.png"), Buffer.from([0x89, 0x50, 0x00, 0x01]));
	unlinkSync(join(root, "gone.go"));
	renameSync(join(root, "old.go"), join(root, "new.go"));
	git("add", "-A", "new.go", "old.go");
	const tree = await readTreeChanges(root);
	assert.ok(tree);
	assert.deepEqual(tree.files.map((f) => [f.state, f.path, f.added, f.removed, f.binary ?? false, f.from ?? ""]), [
		["M", "a.ts", 2, 1, false, ""],
		["D", "gone.go", 0, 1, false, ""],
		["?", "logo.png", 0, 0, true, ""],
		["R", "new.go", 0, 0, false, "old.go"],
		["?", "notes.md", 3, 0, false, ""],
	]);
	assert.deepEqual([tree.added, tree.removed, tree.name], [5, 2, root.split("/").at(-1)]);
	assert.equal(firstChangedLine(await readFileDiff(root, tree.files[0]!)), 2, "a.ts changed from its second line");
	assert.equal(firstChangedLine(await readFileDiff(root, tree.files[4]!)), 1, "an untracked file from its first");
	assert.equal(await readTreeChanges(mkdtempSync(join(tmpdir(), "jhon-no-repo-"))), undefined, "no worktree: none");
});

test("the feed coalesces a burst of events into one read, reads again on a slow timer, and tells only a reading that moved", async () => {
	const timers: Array<{ fn: () => void; ms: number; live: boolean }> = [];
	const fire = async (ms: number) => { for (const timer of timers.filter((x) => x.live && x.ms === ms)) { timer.live = false; timer.fn(); } await new Promise((r) => setImmediate(r)); };
	let reads = 0;
	let reading: TreeChanges[] = [];
	const told: number[] = [];
	const feed = createChangesFeed({
		roots: () => ["/r"], read: async () => { reads++; return reading; }, changed: () => told.push(reads),
		debounceMs: 1000, pollMs: 60_000,
		setTimeout: (fn, ms) => { const timer = { fn, ms, live: true }; timers.push(timer); return timer; },
		clearTimeout: (timer) => { (timer as { live: boolean }).live = false; },
	});
	for (let i = 0; i < 5; i++) feed.request();
	assert.equal(reads, 0, "nothing reads before the burst settles");
	await fire(1000);
	assert.equal(reads, 1, "five events, one read");
	assert.deepEqual(told, [1]);
	await fire(60_000);
	assert.equal(reads, 2, "the slow timer reads again");
	assert.deepEqual(told, [1], "an unchanged reading tells nothing");
	reading = [{ root: "/r", name: "r", files: [{ path: "a", state: "M", added: 1, removed: 0 }], added: 1, removed: 0 }];
	feed.request();
	await fire(1000);
	assert.deepEqual(told, [1, 3]);
	assert.deepEqual(feed.current(), reading);
	feed.stop();
	feed.request();
	await fire(1000);
	await fire(60_000);
	assert.equal(reads, 3, "stopped: no read");
});
