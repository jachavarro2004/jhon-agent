/**
 * T117c (L720): in writer mode the main session's edit or write changes at
 * most ~20 lines per call; a larger one is routed to a jhon-builder. odd/**
 * and openspec/changes/** always pass (T289 D5); inline mode and children are
 * unaffected. The guard reads the session's frozen mode, the one the prompt
 * read. T289 D1: the answer is routing, not a guard's refusal, and names what
 * a parallel batch already applied.
 */

import "../support/isolated-env.ts";
import { test, after, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import jhon, { CONFIG_FILE } from "../../extensions/jhon.ts";
import { useMemorySettings } from "../support/fake-jhon-settings.ts";

const REPO = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
const HOOK_BIN = process.env.JHON_TEST_BIN || join(REPO, "build", "jhon");
const temps: string[] = [];
// R3-001: JHON_BIN is a fixture for the whole file, never the host's jhon on PATH.
const HOST_JHON_BIN = process.env.JHON_BIN;
after(() => {
	for (const d of temps) rmSync(d, { recursive: true, force: true });
	if (HOST_JHON_BIN === undefined) delete process.env.JHON_BIN; else process.env.JHON_BIN = HOST_JHON_BIN;
});
const tempDir = (prefix: string) => { const d = realpathSync(mkdtempSync(join(tmpdir(), prefix))); temps.push(d); return d; };

type Handler = (event: any, ctx: any) => Promise<any>;

/** A main session (or a child) whose active profile has mode, after its first turn, in a git project. */
async function session(t: TestContext, mode: "inline" | "writer", env: Record<string, string> = {}, git = true) {
	useMemorySettings(t);
	const dir = tempDir("jhon-wguard-agent-");
	const repo = tempDir("jhon-wguard-repo-");
	// Outside a repository route-guard lets code edits run, so their results count (T117e).
	if (git) spawnSync("git", ["init", "-q"], { cwd: repo });
	// R3-001: a status read is a fixture, never the host's jhon; this one selects no change.
	process.env.JHON_BIN = noChangeJhon();
	writeFileSync(join(dir, "jhon-orchestrator.md"), "# O\n<!-- delegation:begin -->\nOrganic.\n<!-- delegation:end -->\n");
	writeFileSync(join(dir, "jhon-orchestrator-writer.md"), "Writer.\n");
	writeFileSync(join(dir, CONFIG_FILE), JSON.stringify({ jhon: HOOK_BIN, orchestrator: join(dir, "jhon-orchestrator.md"), vcsDirs: [".git"], protected: ["/opt/none"], inspectAllow: [] }));
	const profiles = join(dir, "profiles.json");
	writeFileSync(profiles, JSON.stringify({ active: "p", profiles: { p: mode === "writer" ? { delegation: "writer" } : {} } }));
	const savedProfiles = process.env.JHON_PROFILES;
	process.env.JHON_PROFILES = profiles;
	t.after(() => { if (savedProfiles === undefined) delete process.env.JHON_PROFILES; else process.env.JHON_PROFILES = savedProfiles; });
	const saved = { ...process.env };
	Object.assign(process.env, { PI_CODING_AGENT_DIR: dir, CLAUDE_CONFIG_DIR: join(dir, "claude"), ...env });
	const handlers = new Map<string, Handler[]>();
	try {
		jhon({ on: (n: string, h: Handler) => handlers.set(n, [...(handlers.get(n) ?? []), h]), registerTool: () => {}, registerCommand: () => {} } as any);
	} finally {
		for (const k of Object.keys(process.env)) if (!(k in saved)) delete process.env[k];
		Object.assign(process.env, saved);
	}
	const fire = async (name: string, event: any, ctx: any) => { let r: any; for (const h of handlers.get(name) ?? []) r = (await h(event, ctx)) ?? r; return r; };
	await fire("before_agent_start", { systemPromptOptions: { appendSystemPrompt: "", sections: {} } }, { cwd: repo, ui: { notify() {} } });
	const call = (toolName: string, input: Record<string, unknown>) => fire("tool_call", { toolName, input }, { cwd: repo, hasUI: false });
	let n = 0;
	// A call pi runs: its tool_call, then (when let through) its result.
	const run = async (toolName: string, input: Record<string, unknown>, isError = false) => {
		const toolCallId = `c${++n}`;
		const r = await fire("tool_call", { toolName, input, toolCallId }, { cwd: repo, hasUI: false });
		if (!(r && "block" in r)) await fire("tool_result", { toolName, input, toolCallId, isError, content: [] }, { cwd: repo, ui: { notify() {} } });
		return r;
	};
	const owner = (source = "interactive") => fire("input", { type: "input", text: "next", source }, { cwd: repo });
	return { repo, call, run, owner, fire };
}

const block = (n: number, tag = "x") => Array.from({ length: n }, (_, i) => `${tag}${i}`).join("\n") + "\n";
const git = (cwd: string, ...args: string[]) => execFileSync("git", ["-c", "user.email=t@t", "-c", "user.name=t", ...args], { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim();

/** A fake jhon, its `status --json` the body run by node, written as a file; its path. */
function jhonFixture(body: string): string {
	const bin = join(tempDir("jhon-wguard-bin-"), "jhon");
	writeFileSync(bin, `#!/usr/bin/env node\n${body}\n`, { mode: 0o755 });
	return bin;
}

/** A fake jhon whose `status --json` is the JSON given, as JHON_BIN (the binary the shell's status reads use). */
function statusBin(t: TestContext, status: unknown): void {
	useJhonBin(t, jhonFixture(`process.stdout.write(${JSON.stringify(JSON.stringify(status))});`));
}

/** A fake jhon whose `status --json` answers per folder: the JSON for its cwd, `{}` elsewhere (no change selected). */
function statusPerFolder(t: TestContext, byFolder: Record<string, unknown>): void {
	const map = JSON.stringify(Object.fromEntries(Object.entries(byFolder).map(([folder, status]) => [realpathSync(folder), JSON.stringify(status)])));
	useJhonBin(t, jhonFixture(`process.stdout.write(${map}[process.cwd()] ?? "{}");`));
}

/** JHON_BIN is bin for this test; its end puts back what was there (the file's fixture). */
function useJhonBin(t: TestContext, bin: string): void {
	const saved = process.env.JHON_BIN;
	process.env.JHON_BIN = bin;
	t.after(() => { if (saved === undefined) delete process.env.JHON_BIN; else process.env.JHON_BIN = saved; });
}

let noChange: string | undefined;
/** The fixture every session starts from: no change selected, so the routing keeps its wording (R3-001: never the host's jhon). */
const noChangeJhon = () => (noChange ??= jhonFixture(`process.stdout.write("{}");`));

/** A status selecting change, its `Slice 1: a` still an outline (no task yet). */
const outlineStatus = (change: string) => ({ ok: true, change, tasks: { total: 0, completed: 0, slices: [{ name: "Slice 1: a", total: 0, completed: 0, outline: true, tasks: [] }], current: "Slice 1: a" } });
/** A status selecting change whose `Slice 1: a` already has its tasks. */
const taskedStatus = (change: string) => ({ ok: true, change, tasks: { total: 2, completed: 1, slices: [{ name: "Slice 1: a", total: 2, completed: 1, outline: false, tasks: [] }], current: "Slice 1: a" } });
const writerBlock = (r: any) => (r && "block" in r && /writer mode/.test(r.reason) ? r.reason as string : undefined);

test("writer mode: an edit changing 19 lines passes, one changing 21 is refused toward a jhon-builder", async (t) => {
	const s = await session(t, "writer");
	writeFileSync(join(s.repo, "a.ts"), block(30, "old"));
	assert.equal(writerBlock(await s.call("edit", { path: "a.ts", edits: [{ oldText: block(19, "old"), newText: block(19, "new") }] })), undefined);
	await s.owner(); // T117e: a new request, so the next call is judged on its own.
	const why = writerBlock(await s.call("edit", { path: "a.ts", edits: [{ oldText: block(21, "old"), newText: block(21, "new") }] }));
	assert.ok(why, "refused");
	assert.match(why!, /changes 21 lines of a\.ts, more than the 20/);
	assert.match(why!, /jhon-builder \(subagent\) now with a self-contained brief/);
	// The replacements of one call add up: 11 + 11 lines.
	assert.ok(writerBlock(await s.call("edit", { path: "a.ts", edits: [{ oldText: block(11, "old"), newText: block(11, "p") }, { oldText: block(11, "q"), newText: block(11, "r") }] })));
});

test("writer mode: a write counts its new lines against the file's current content", async (t) => {
	const s = await session(t, "writer");
	assert.ok(writerBlock(await s.call("write", { path: "new.ts", content: block(21) })), "a new 21-line file is refused");
	assert.equal(writerBlock(await s.call("write", { path: "new2.ts", content: block(19) })), undefined);
	await s.owner();
	writeFileSync(join(s.repo, "b.ts"), block(40));
	assert.equal(writerBlock(await s.call("write", { path: "b.ts", content: block(40).replace("x5\n", "y5\n") })), undefined, "one changed line of a long file passes");
});

test("writer mode: the plan doc, the Log and anything under odd/ always pass", async (t) => {
	const s = await session(t, "writer");
	mkdirSync(join(s.repo, "odd", "tasks"), { recursive: true });
	assert.equal(writerBlock(await s.call("write", { path: "odd/tasks/plan.md", content: block(80) })), undefined);
	assert.equal(writerBlock(await s.call("write", { path: join(s.repo, "odd", "notes.md"), content: block(80) })), undefined);
	assert.ok(writerBlock(await s.call("write", { path: "notodd/plan.md", content: block(80) })), "only odd/ itself");
});

test("inline mode and a child are not limited", async (t) => {
	const inline = await session(t, "inline");
	assert.equal(writerBlock(await inline.call("write", { path: "big.ts", content: block(80) })), undefined);
	const kid = await session(t, "writer", { JHON_PI_CHILD: "1" });
	assert.equal(writerBlock(await kid.call("write", { path: "big.ts", content: block(80) })), undefined);
});

// T117e (L746): the lines add up over the calls since the owner's last message.
test("writer mode: three 8-line edits in one request, the third is refused naming the total", async (t) => {
	const s = await session(t, "writer", {}, false);
	writeFileSync(join(s.repo, "c.ts"), block(40, "old"));
	assert.equal(writerBlock(await s.run("edit", { path: "c.ts", edits: [{ oldText: block(8, "old"), newText: block(8, "a") }] })), undefined);
	assert.equal(writerBlock(await s.run("edit", { path: "c.ts", edits: [{ oldText: block(8, "a"), newText: block(8, "b") }] })), undefined);
	const why = writerBlock(await s.run("edit", { path: "c.ts", edits: [{ oldText: block(8, "b"), newText: block(8, "c") }] }));
	assert.ok(why, "the third is refused");
	assert.match(why!, /changes 8 lines of c\.ts, 24 with the 16 already written inline since the owner's last message, more than the 20/);
	assert.match(why!, /Launch a jhon-builder \(subagent\) now/);
	// T289: what this request already applied is named, a file once with its lines summed.
	assert.match(why!, /left in place: c\.ts \(16 lines\)\. This edit was not applied: give the builder the rest of the change, the applied files included\./);
});

test("writer mode: a new owner message resets the count; a notice, a sub-agent completion or a follow-up does not", async (t) => {
	const s = await session(t, "writer", {}, false);
	writeFileSync(join(s.repo, "d.ts"), block(40, "old"));
	const edit8 = () => s.run("edit", { path: "d.ts", edits: [{ oldText: block(8, "old"), newText: block(8, "new") }] });
	assert.equal(writerBlock(await edit8()), undefined);
	assert.equal(writerBlock(await edit8()), undefined);
	// Messages the extensions send (notices, completions, follow-ups) come with source "extension".
	await s.fire("input", { type: "input", text: "agent done", source: "extension", streamingBehavior: "followUp" }, { cwd: s.repo });
	await s.fire("before_agent_start", { systemPromptOptions: { appendSystemPrompt: "", sections: {} } }, { cwd: s.repo, ui: { notify() {} } });
	assert.ok(writerBlock(await edit8()), "still 16 + 8");
	await s.owner();
	assert.equal(writerBlock(await edit8()), undefined, "the owner's message starts a new count");
	await s.owner("rpc");
	assert.equal(writerBlock(await edit8()), undefined);
});

test("writer mode: odd/** is not counted, and a failed call is taken back", async (t) => {
	const s = await session(t, "writer", {}, false);
	mkdirSync(join(s.repo, "odd"), { recursive: true });
	assert.equal(writerBlock(await s.run("write", { path: "odd/plan.md", content: block(80) })), undefined);
	assert.equal(writerBlock(await s.run("write", { path: "e.ts", content: block(15) }, true)), undefined);
	assert.equal(writerBlock(await s.run("write", { path: "f.ts", content: block(20) })), undefined, "neither odd/ nor the failed write counted");
	assert.ok(writerBlock(await s.run("write", { path: "g.ts", content: block(1) })), "20 + 1");
	// A call another guard refuses never ran, so it is taken back too.
	await s.owner();
	assert.equal((await s.run("write", { path: "/opt/none/x.ts", content: block(15) }) as any)?.block, true, "a protected path is refused");
	assert.equal(writerBlock(await s.run("write", { path: "h.ts", content: block(20) })), undefined);
});

// T289 D1 (L53): a model that follows "a refusal is a stop" delegates, because the answer says it is routing.
const ROUTING = "This is routing, not a guard's refusal: do not stop or ask the owner. Launch a jhon-builder (subagent) now with a self-contained brief: the spec lines, the exact files and line ranges, the decisions taken, and how to verify.";

test("writer mode: the answer past the limit is routing toward a builder, not a guard's refusal", async (t) => {
	const s = await session(t, "writer");
	const why = writerBlock(await s.call("write", { path: "big.ts", content: block(30) }));
	assert.ok(why, "past the limit");
	assert.equal(why, `jhon: writer mode: this write changes 30 lines of big.ts, more than the 20 the orchestrator writes inline per request. ${ROUTING} The plan doc, the Log (odd/**) and a change's record (openspec/changes/**, ldd/changes/**) stay yours.`);
	assert.doesNotMatch(why!, /Already applied/, "nothing was applied before it");
});

// T289 D5 (L53): the writer text promises the plan doc; a change's record under openspec/changes/ is one.
test("writer mode: a change's record under openspec/changes/ always passes and is not counted; the rest of openspec/ is", async (t) => {
	const s = await session(t, "writer", {}, false);
	mkdirSync(join(s.repo, "openspec", "changes", "c1"), { recursive: true });
	assert.equal(writerBlock(await s.run("write", { path: "openspec/changes/c1/tasks.md", content: block(80) })), undefined);
	assert.equal(writerBlock(await s.run("write", { path: join(s.repo, "openspec", "changes", "c1", "proposal.md"), content: block(80) })), undefined);
	assert.equal(writerBlock(await s.run("write", { path: "f.ts", content: block(20) })), undefined, "the record was not counted");
	await s.owner();
	assert.ok(writerBlock(await s.run("write", { path: "openspec/specs/a/spec.md", content: block(30) })), "a spec is not a change's record");
	assert.ok(writerBlock(await s.run("write", { path: "openspec/changes.md", content: block(30) })), "only what lies under changes/");
	assert.ok(writerBlock(await s.run("write", { path: "src/openspec/changes/c1/x.ts", content: block(30) })), "only the project's own openspec/");
});

// Parent's addition (L53): 5 parallel edits of which 3 were written and 2 refused left the change half applied, unsaid.
// T289 review: a call still running may yet fail, so it is never named as applied.
test("writer mode: a batch past the limit names the calls that completed as applied and the running ones apart; a failed one not at all", async (t) => {
	const s = await session(t, "writer", {}, false);
	for (const f of ["a", "b", "c", "d"]) writeFileSync(join(s.repo, `${f}.ts`), block(10, "old"));
	const edit = (f: string, n: number, id: string) => s.fire("tool_call", { toolName: "edit", input: { path: `${f}.ts`, edits: [{ oldText: block(n, "old"), newText: block(n, "new") }] }, toolCallId: id }, { cwd: s.repo, hasUI: false });
	const result = (id: string, isError: boolean) => s.fire("tool_result", { toolName: "edit", toolCallId: id, isError, content: [] }, { cwd: s.repo, ui: { notify() {} } });
	// pi judges every call of the batch before their results come back.
	assert.equal(writerBlock(await edit("a", 8, "p1")), undefined);
	assert.equal(writerBlock(await edit("b", 6, "p2")), undefined);
	assert.equal(writerBlock(await edit("c", 5, "p3")), undefined);
	await result("p1", false); // finished
	await result("p2", true); // failed: never applied, not counted
	// p3 still running: 8 + 5 + 10 passes 20.
	const why = writerBlock(await edit("d", 10, "p4"));
	assert.ok(why, "past the limit");
	assert.ok(why!.includes(ROUTING), why);
	assert.ok(why!.includes(" Already applied inline since the owner's last message, and left in place: a.ts (8 lines). 1 other call of this request is still running (c.ts): read its result before briefing the builder. This edit was not applied: give the builder the rest of the change, the applied files included."), why);
	assert.doesNotMatch(why!, /b\.ts/, "the failed call is named nowhere");
	// Nothing finished yet: only the running calls are said.
	await s.owner();
	assert.equal(writerBlock(await edit("a", 8, "q1")), undefined);
	assert.equal(writerBlock(await edit("b", 6, "q2")), undefined);
	const running = writerBlock(await edit("c", 7, "q3"));
	assert.ok(running!.includes(" 2 other calls of this request are still running (a.ts, b.ts): read their results before briefing the builder. This edit was not applied: give the builder the rest of the change."), running);
	assert.doesNotMatch(running!, /Already applied/);
});

// S7 R2 (L5): the change lived in a sibling worktree of the same repository, so its record must
// pass too; another repository's paths and folders no git can place stay counted.
test("writer mode: a change's record in a sibling worktree of the same repository always passes; another repository's does not", async (t) => {
	const s = await session(t, "writer");
	writeFileSync(join(s.repo, "a.txt"), "a\n");
	git(s.repo, "add", ".");
	git(s.repo, "commit", "-qm", "init");
	const wt = join(tempDir("jhon-wguard-trees-"), "gci_3_temp-worktrees");
	git(s.repo, "worktree", "add", "-q", "-b", "change", wt);
	for (const dir of [join(wt, "openspec", "changes", "c1"), join(wt, "odd", "tasks"), join(wt, "ldd", "changes", "c1")]) mkdirSync(dir, { recursive: true });
	assert.equal(await s.run("write", { path: join(wt, "openspec", "changes", "c1", "tasks.md"), content: block(80) }), undefined, "the change's record, in a sibling worktree, passes silently");
	assert.equal(await s.run("write", { path: join(wt, "ldd", "changes", "c1", "tasks.md"), content: block(80) }), undefined, "both LDD layouts' records pass there");
	assert.equal(await s.run("write", { path: join(wt, "odd", "tasks", "plan.md"), content: block(80) }), undefined, "the plan doc, in a sibling worktree, passes silently");
	assert.ok(writerBlock(await s.run("write", { path: join(wt, "src", "big.ts"), content: block(80) })), "the same worktree's code still counts");
	// Both worktrees' records were let through uncounted.
	assert.equal(writerBlock(await s.run("write", { path: "e.ts", content: block(20) })), undefined, "20 lines, nothing counted before them");
	assert.ok(writerBlock(await s.run("write", { path: "f.ts", content: block(1) })), "20 + 1");
	await s.owner();
	// Another repository is never this one, however its folders are named.
	const other = tempDir("jhon-wguard-other-");
	spawnSync("git", ["init", "-q"], { cwd: other });
	mkdirSync(join(other, "openspec", "changes", "c1"), { recursive: true });
	const foreign = writerBlock(await s.run("write", { path: join(other, "openspec", "changes", "c1", "tasks.md"), content: block(80) }));
	assert.ok(foreign, "another repository's change record counts");
	assert.match(foreign!, /changes 80 lines of .*openspec\/changes\/c1\/tasks\.md/);
	assert.match(foreign!, /Launch a jhon-builder \(subagent\) now with a self-contained brief/);
	// A folder git cannot place is unknown, and unknown is not exempt.
	const loose = join(tempDir("jhon-wguard-loose-"), "odd");
	mkdirSync(loose, { recursive: true });
	const unknown = writerBlock(await s.run("write", { path: join(loose, "plan.md"), content: block(80) }));
	assert.ok(unknown, "outside every repository the exemption cannot be resolved");
	assert.match(unknown!, /changes 80 lines of .*\/odd\/plan\.md/);
});

// S7 R2: a new change's first record and a delta in a new capability folder have no folder of their
// own yet, so git is asked about the nearest folder there is, never a missing one.
test("writer mode: a change's record whose own folder does not exist yet, in a sibling worktree, passes", async (t) => {
	const s = await session(t, "writer");
	writeFileSync(join(s.repo, "a.txt"), "a\n");
	git(s.repo, "add", ".");
	git(s.repo, "commit", "-qm", "init");
	const wt = join(tempDir("jhon-wguard-trees-"), "gci_3_temp-worktrees");
	git(s.repo, "worktree", "add", "-q", "-b", "change", wt);
	mkdirSync(join(wt, "openspec", "changes", "c1"), { recursive: true });
	assert.equal(await s.run("write", { path: join(wt, "openspec", "changes", "new", "tasks.md"), content: block(80) }), undefined, "a new change's first record passes silently");
	assert.equal(await s.run("write", { path: join(wt, "openspec", "changes", "c1", "specs", "newcap", "spec.md"), content: block(80) }), undefined, "a delta in a new capability folder passes silently");
});

// S7 R3 (L5): the answer said "Launch a jhon-builder now" while the active slice was an outline.
test("writer mode: an outline slice's answer says to write its tasks in tasks.md first, not to launch a builder", async (t) => {
	const s = await session(t, "writer");
	statusBin(t, { ok: true, change: "tenant-company-logo", tasks: { total: 0, completed: 0, slices: [{ name: "Slice 1: the logo", total: 0, completed: 0, outline: true, tasks: [] }], current: "Slice 1: the logo" } });
	const why = writerBlock(await s.call("write", { path: "big.ts", content: block(30) }));
	assert.ok(why, "past the limit");
	assert.match(why!, /Slice 1 of tenant-company-logo has no tasks yet: write Slice 1's tasks in tasks\.md first, then launch a jhon-builder \(subagent\) with a self-contained brief/);
	assert.doesNotMatch(why!, /Launch a jhon-builder \(subagent\) now/, "never toward a builder the route guard refuses");
});

// S7 R3: a slice that already has tasks, and a status that cannot be read, keep the routing message word for word.
test("writer mode: a slice that has tasks, and an unknown status, keep the routing message word for word", async (t) => {
	const s = await session(t, "writer");
	const whole = (path: string, n: number) => `jhon: writer mode: this write changes ${n} lines of ${path}, more than the 20 the orchestrator writes inline per request. ${ROUTING} The plan doc, the Log (odd/**) and a change's record (openspec/changes/**, ldd/changes/**) stay yours.`;
	statusBin(t, { ok: true, change: "c1", tasks: { total: 2, completed: 1, slices: [{ name: "Slice 1: a", total: 2, completed: 1, outline: false, tasks: [] }], current: "Slice 1: a" } });
	assert.equal(writerBlock(await s.call("write", { path: "big.ts", content: block(30) })), whole("big.ts", 30));
	await s.owner();
	statusBin(t, {});
	assert.equal(writerBlock(await s.call("write", { path: "big.ts", content: block(30) })), whole("big.ts", 30), "no change selected: the message is unchanged");
});

// T289 D5, both LDD layouts: ldd/changes/ is a change's record as openspec/changes/ is.
test("writer mode: a change's record under ldd/changes/ always passes and is not counted; the rest of ldd/ is", async (t) => {
	const s = await session(t, "writer", {}, false);
	mkdirSync(join(s.repo, "ldd", "changes", "c1"), { recursive: true });
	assert.equal(writerBlock(await s.run("write", { path: "ldd/changes/c1/tasks.md", content: block(80) })), undefined);
	assert.equal(writerBlock(await s.run("write", { path: join(s.repo, "ldd", "changes", "c1", "proposal.md"), content: block(80) })), undefined);
	assert.equal(writerBlock(await s.run("write", { path: "f.ts", content: block(20) })), undefined, "the record was not counted");
	await s.owner();
	assert.ok(writerBlock(await s.run("write", { path: "ldd/specs/a/spec.md", content: block(30) })), "a spec is not a change's record");
	assert.ok(writerBlock(await s.run("write", { path: "ldd/changes.md", content: block(30) })), "only what lies under changes/");
	assert.ok(writerBlock(await s.run("write", { path: "src/ldd/changes/c1/x.ts", content: block(30) })), "only the project's own ldd/");
});

// L11 B2 (S7 R3), the field's shape: the session is in the main checkout while the change works in
// a linked worktree, so status in the session's folder selects no change. The answer must name the
// worktree's outline slice, never announce the builder the route guard refuses.
test("writer mode: when the session's folder selects no change, a linked worktree's outline slice is the answer", async (t) => {
	const s = await session(t, "writer");
	writeFileSync(join(s.repo, "a.txt"), "a\n");
	git(s.repo, "add", ".");
	git(s.repo, "commit", "-qm", "init");
	const wt = join(tempDir("jhon-wguard-fallback-"), "c1");
	git(s.repo, "worktree", "add", "-q", "-b", "feat/c1", wt);
	statusPerFolder(t, { [wt]: outlineStatus("c1") });
	const why = writerBlock(await s.call("write", { path: join(wt, "src", "big.ts"), content: block(30) }));
	assert.ok(why, "past the limit");
	assert.match(why!, /Slice 1 of c1 has no tasks yet: write Slice 1's tasks in tasks\.md first, then launch a jhon-builder \(subagent\) with a self-contained brief/);
	assert.doesNotMatch(why!, /Launch a jhon-builder \(subagent\) now/, "never toward a builder the route guard refuses");
});

// L11 B2: two worktrees naming two changes tell which one this write is for nothing, as in
// route-guard's builderSlice; the wording stays as it was.
test("writer mode: two linked worktrees naming two changes keep the routing wording", async (t) => {
	const s = await session(t, "writer");
	writeFileSync(join(s.repo, "a.txt"), "a\n");
	git(s.repo, "add", ".");
	git(s.repo, "commit", "-qm", "init");
	const home = tempDir("jhon-wguard-two-");
	const wt1 = join(home, "c1"), wt2 = join(home, "c2");
	git(s.repo, "worktree", "add", "-q", "-b", "feat/c1", wt1);
	git(s.repo, "worktree", "add", "-q", "-b", "feat/c2", wt2);
	statusPerFolder(t, { [wt1]: outlineStatus("c1"), [wt2]: outlineStatus("c2") });
	const why = writerBlock(await s.call("write", { path: join(wt1, "src", "big.ts"), content: block(30) }));
	assert.ok(why, "past the limit");
	assert.ok(why!.includes(ROUTING), why);
});

// L11 B2: "only when the session root selects no change": the folder's own change decides first,
// and another worktree's outline change never rewrites the answer.
test("writer mode: the session's own change decides first, the linked worktrees only when it selects none", async (t) => {
	const s = await session(t, "writer");
	writeFileSync(join(s.repo, "a.txt"), "a\n");
	git(s.repo, "add", ".");
	git(s.repo, "commit", "-qm", "init");
	const wt = join(tempDir("jhon-wguard-first-"), "c2");
	git(s.repo, "worktree", "add", "-q", "-b", "feat/c2", wt);
	statusPerFolder(t, { [s.repo]: taskedStatus("c1"), [wt]: outlineStatus("c2") });
	const why = writerBlock(await s.call("write", { path: "big.ts", content: block(30) }));
	assert.ok(why!.includes(ROUTING), why ?? "no answer");
});

// L11 B2, the verifier's regression: a jhon built from this tree, run as the field runs it — in the
// main checkout it selects no change, in the change's linked worktree it selects c1, whose Slice 1
// is only an outline.
test("writer mode: the field's shape, a change in a linked worktree and jhon built from this tree", { timeout: 240_000 }, async (t) => {
	const s = await session(t, "writer");
	mkdirSync(join(s.repo, "openspec"), { recursive: true });
	writeFileSync(join(s.repo, "openspec", "config.yaml"), "strict_tdd_policy: require\n");
	git(s.repo, "add", ".");
	git(s.repo, "commit", "-qm", "init");
	const wt = join(tempDir("jhon-wguard-field-"), "c1");
	git(s.repo, "worktree", "add", "-q", "-b", "feat/c1", wt);
	mkdirSync(join(wt, "openspec", "changes", "c1"), { recursive: true });
	writeFileSync(join(wt, "openspec", "changes", "c1", "tasks.md"), "## Slice 1: a\n\nDelivers: CA-01\n");
	const bin = join(tempDir("jhon-wguard-jhon-"), "jhon");
	execFileSync("go", ["build", "-o", bin, "./engine/cmd/jhon"], { cwd: REPO, stdio: ["ignore", "pipe", "pipe"] });
	// The runtime root the built binary reads its contracts from.
	const savedRoot = process.env.JHON_ROOT;
	process.env.JHON_ROOT = REPO;
	t.after(() => { if (savedRoot === undefined) delete process.env.JHON_ROOT; else process.env.JHON_ROOT = savedRoot; });
	useJhonBin(t, bin);
	const why = writerBlock(await s.call("write", { path: join(wt, "src", "big.ts"), content: block(30) }));
	assert.ok(why, "past the limit");
	assert.match(why!, /Slice 1 of c1 has no tasks yet: write Slice 1's tasks in tasks\.md first/);
	assert.doesNotMatch(why!, /Launch a jhon-builder \(subagent\) now/);
});

// L10 R3-003: git answers --show-toplevel through symlinks, so the edited path's existing parent is
// realpath'd too: a folder alias to the sibling worktree is the same repository's record.
test("writer mode: a change's record reached through a symlinked folder alias of a sibling worktree passes", async (t) => {
	const s = await session(t, "writer");
	writeFileSync(join(s.repo, "a.txt"), "a\n");
	git(s.repo, "add", ".");
	git(s.repo, "commit", "-qm", "init");
	const wt = join(tempDir("jhon-wguard-alias-"), "c1");
	git(s.repo, "worktree", "add", "-q", "-b", "feat/c1", wt);
	mkdirSync(join(wt, "openspec", "changes", "c1"), { recursive: true });
	const alias = join(tempDir("jhon-wguard-alias-link-"), "alias");
	symlinkSync(wt, alias);
	assert.equal(await s.run("write", { path: join(alias, "openspec", "changes", "c1", "tasks.md"), content: block(80) }), undefined, "the record through the alias passes silently");
	assert.equal(writerBlock(await s.run("write", { path: "e.ts", content: block(20) })), undefined, "it was not counted");
	assert.ok(writerBlock(await s.run("write", { path: "f.ts", content: block(1) })), "20 + 1");
});
