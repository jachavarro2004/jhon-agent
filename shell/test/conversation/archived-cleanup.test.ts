/**
 * T347 (K5, K6): pi's main session removes, once at its start, what archived
 * changes left behind that is all on the default branch, and says it; a
 * change the default branch holds archived is never the session's open one,
 * and the panel says it is archived instead of its next step.
 */
import "../support/isolated-env.ts";
import { after, test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { cleansAtStart, parseCleanup, runArchivedCleanup } from "../../lib/conversation/archived-cleanup.ts";
import { lddFromStatus, lddOfSession } from "../../lib/ui/conversation/ldd-status.ts";
import { renderLddPanel } from "../../lib/ui/panels/panel.ts";
import { changeCardLines } from "../../lib/ui/panels/jhon-panel-change.ts";

const REPO = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
const BIN = process.env.JHON_TEST_BIN || join(REPO, "build", "jhon");
// The binary reads its contracts from this checkout, wherever it was built.
process.env.JHON_ROOT ||= REPO;
const SCRATCH = realpathSync(mkdtempSync(join(tmpdir(), "jhon-archived-cleanup-")));
after(() => rmSync(SCRATCH, { recursive: true, force: true }));

test("the pass runs only at the startup of the main session in the TUI", () => {
	const main = { child: false, mode: "tui", hasUI: true, reason: "startup" };
	assert.equal(cleansAtStart(main), true);
	assert.equal(cleansAtStart({ ...main, child: true }), false, "a sub-agent");
	for (const mode of ["print", "json", "rpc"]) assert.equal(cleansAtStart({ ...main, mode }), false, mode);
	assert.equal(cleansAtStart({ ...main, hasUI: false }), false, "no UI");
	for (const reason of ["resume", "new", "reload", "fork"]) assert.equal(cleansAtStart({ ...main, reason }), false, reason);
});

test("the engine's lines are read from its JSON; anything else is none", () => {
	assert.deepEqual(parseCleanup(JSON.stringify({ lines: ["a", "", 3, "b"] })), ["a", "b"]);
	assert.deepEqual(parseCleanup("not json"), []);
	assert.deepEqual(parseCleanup(JSON.stringify({ lines: "a" })), []);
});

test("the main session's start removes a merged archived change's worktree and branch, once, and says it", { skip: !existsSync(BIN) && "no jhon binary" }, async () => {
	const root = join(SCRATCH, "repo");
	const wt = join(SCRATCH, "repo-worktrees", "c");
	const git = (cwd: string, ...args: string[]) => execFileSync("git", ["-C", cwd, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main", ...args], { stdio: "pipe" });
	const put = (file: string, body: string) => { mkdirSync(dirname(file), { recursive: true }); writeFileSync(file, body); };
	mkdirSync(root, { recursive: true });
	git(root, "init", "-q");
	put(join(root, "openspec/config.yaml"), "delivery: change\n");
	git(root, "add", "-A");
	git(root, "commit", "-q", "-m", "base");
	git(root, "worktree", "add", "-q", "-b", "feat/c", wt);
	put(join(wt, "openspec/changes/archive/2026-12-05-c/tasks.md"), "- [x] a\n");
	put(join(wt, "src/c.py"), "C = 1\n");
	git(wt, "add", "-A");
	git(wt, "commit", "-q", "-m", "c");
	// Merged by a rebase after another change, and pushed: a removal reads only
	// a remote-tracking default branch (T347 B1).
	put(join(root, "src/other.py"), "O = 1\n");
	git(root, "add", "-A");
	git(root, "commit", "-q", "-m", "other");
	git(root, "cherry-pick", "feat/c");
	const origin = join(SCRATCH, "origin.git");
	mkdirSync(origin, { recursive: true });
	git(origin, "init", "-q", "--bare");
	git(root, "remote", "add", "origin", origin);
	git(root, "push", "-q", "-u", "origin", "main");
	git(root, "remote", "set-head", "origin", "main");
	const said: string[] = [];
	await runArchivedCleanup({ jhon: BIN, cwd: root, notify: (text) => said.push(text) });
	assert.deepEqual(said, [[
		`Jhon removed the worktree ${wt} of archived change c: all of it is on origin/main`,
		"Jhon deleted the branch feat/c of archived change c: all of it is on origin/main",
	].join("\n")]);
	assert.equal(existsSync(wt), false);
	await runArchivedCleanup({ jhon: BIN, cwd: root, notify: (text) => said.push(text) });
	assert.equal(said.length, 1, "a second start says nothing");
	await runArchivedCleanup({ jhon: join(SCRATCH, "no-such-jhon"), cwd: root, notify: (text) => said.push(text) });
	assert.equal(said.length, 1, "a failure says nothing");
});

const archivedStatus = { change: "c", archived: "origin/main", next: "apply", tasks: { slice: "Slice 2: b", total: 4, completed: 2, slices: [{ name: "Slice 1: a", total: 2, completed: 2 }, { name: "Slice 2: b", total: 2, completed: 0 }] } };

test("a change archived on the default branch is not the session's open one, and shows as archived", async () => {
	const ldd = lddFromStatus("c", archivedStatus)!;
	assert.equal(ldd.archived, "origin/main");
	assert.equal(ldd.next, undefined, "no next step");
	// The worktree the session worked in still has it active: not the session's change.
	const statuses: Record<string, any> = { "/w/c": ldd };
	assert.equal(await lddOfSession("/repo", ["/w/c"], async (cwd) => statuses[cwd], () => true), undefined);
	statuses["/w/d"] = lddFromStatus("d", { next: "apply", tasks: { slices: [{ name: "Slice 1: a", total: 1, completed: 0 }] } });
	assert.equal((await lddOfSession("/repo", ["/w/c", "/w/d"], async (cwd) => statuses[cwd], () => true))?.change, "d", "the next worked one that is open");
	// Where pi stands in it: the panel says archived, never "next apply slice 2".
	const theme = { fg: (_r: string, t: string) => t, bold: (t: string) => t };
	const rows = renderLddPanel(ldd, theme as any, 60, { now: Date.now() }).join("\n");
	assert.match(rows, /archived on the default branch \(origin\/main\)/);
	assert.doesNotMatch(rows, /next apply/);
	const card = changeCardLines(archivedStatus, { fg: (_r: string, t: string) => t, bold: (t: string) => t } as any, 60).join("\n");
	assert.match(card, /archived on the default branch \(origin\/main\)/);
	assert.doesNotMatch(card, /next apply/);
});
