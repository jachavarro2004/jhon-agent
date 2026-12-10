import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { lddForSidebar, lddOfSession, permissionMode, readLddStatus, type LddStatus } from "../../lib/ui/conversation/ldd-status.ts";
import { recentSessionRoots, SESSION_CHANGE_ENTRY } from "../../lib/ui/session-changes.ts";
import { clearSessionChangeChoice, rememberSessionChangeChoice } from "../../lib/ui/session-change-choice.ts";
import { SESSION_WORKTREE_ENTRY, SUBAGENT_WORKTREE_EVIDENCE, SessionWorktreeRegistry, type WorktreeResolver } from "../../lib/ui/session-worktree-registry.ts";
import { ISOLATED_ROOT } from "../support/isolated-env.ts";

const cwd = join(ISOLATED_ROOT, "repo");
const linked = join(ISOLATED_ROOT, "fix-sidebar");
const parallel = join(ISOLATED_ROOT, "parallel-change");
const foreign = join(ISOLATED_ROOT, "foreign");
const resolveWorktree: WorktreeResolver = (path) => [cwd, linked, parallel, foreign].includes(path)
	? { root: path, commonDir: join(path === foreign ? foreign : cwd, ".git") }
	: undefined;

type Entry = { type: string; customType: string; data: unknown };
type ReadStatus = (dir: string) => Promise<LddStatus | undefined>;
type ReadNamed = (root: string, name: string, directory?: string) => Promise<LddStatus | undefined>;
const status = (change: string): LddStatus => ({ change, slices: ["current"] });

function session(id: string, roots: string[] = [], startsInGit = true) {
	const entries: Entry[] = [];
	const sessionManager = { getSessionId: () => id, getEntries: () => entries };
	const host = {
		appendEntry: (customType: string, data: unknown) => entries.push({ type: "custom", customType, data }),
		events: { emit: () => {} },
	};
	let inGit = startsInGit;
	const registry = new SessionWorktreeRegistry(host, sessionManager, cwd, (path, from) => inGit ? resolveWorktree(path, from) : undefined, () => undefined);
	registry.start();
	inGit = true;
	for (const root of roots) registry.register(root, "explicit");
	const write = (path: string, root = cwd, before: unknown = { kind: "absent" }, after: unknown = { kind: "text", text: "synthetic evidence\n" }) =>
		host.appendEntry(SESSION_CHANGE_ENTRY, { sessionId: id, evidence: { id: `edit-${entries.length}`, root, path, before, after } });
	return { cwd, sessionManager, write };
}

function select(ctx: ReturnType<typeof session>, read: ReadStatus, resolve = resolveWorktree, named?: ReadNamed) {
	const { getSessionId, getEntries } = ctx.sessionManager;
	return lddForSidebar(ctx.cwd, getSessionId(), getEntries(), read, resolve, named);
}

function reader(statuses: Record<string, LddStatus | undefined>) {
	const asked: string[] = [];
	return { asked, read: async (dir: string) => { asked.push(dir); return statuses[dir]; } };
}

const unrelated = status("unrelated-singleton");
const worked = status("fix-sidebar");
const other = status("parallel-change");

test("LB26: two sessions in the same cwd select only the change in the session's registered worktree", async () => {
	const active = session("works-in-linked", [linked]);
	const idle = session("just-started");
	idle.sessionManager.getEntries().push(...active.sessionManager.getEntries()); // Other session's records never count.
	const a = reader({ [cwd]: unrelated, [linked]: worked });
	const b = reader({ [cwd]: unrelated, [linked]: worked });
	const actual = await Promise.all([select(active, a.read), select(idle, b.read)]);
	assert.deepEqual(actual, [{ ...worked, root: linked, worktree: "fix-sidebar" }, undefined]);
	assert.deepEqual(a.asked, [linked]);
	assert.deepEqual(b.asked, []);
});

test("LB26: missing, ambiguous or archived worktree status never borrows the cwd change", async () => {
	const ctx = session("no-active", [linked]);
	for (const linkedStatus of [undefined, { ...worked, archived: "main" }, { ...worked, root: parallel }]) {
		const r = reader({ [cwd]: unrelated, [linked]: linkedStatus, [parallel]: other });
		assert.equal(await select(ctx, r.read), undefined);
		assert.deepEqual(r.asked, [linked]);
	}
});

const gone = join(ISOLATED_ROOT, "removed-worktree");
const child = join(ISOLATED_ROOT, "child-worktree");
/** Knows one more worktree of this clone, a sub-agent's; `gone` is a folder no clone holds. */
const withChild: WorktreeResolver = (path, from) => path === child ? { root: child, commonDir: join(cwd, ".git") } : resolveWorktree(path, from);
/** A raw session entry, as a resumed session's history holds it (the registry adds a root only once). */
const registered = (ctx: ReturnType<typeof session>, root: unknown, evidence = "explicit") => ctx.sessionManager.getEntries().push({
	type: "custom", customType: SESSION_WORKTREE_ENTRY, data: { sessionId: ctx.sessionManager.getSessionId(), root, evidence },
});

test("of two live explicit registrations, the newer one's change is shown", async () => {
	const ctx = session("two-roots", [linked, parallel]);
	const r = reader({ [linked]: worked, [parallel]: other });
	assert.deepEqual(await select(ctx, r.read), { ...other, root: parallel, worktree: "parallel-change" });
	assert.deepEqual(r.asked, [parallel]);
});

test("an older explicit registration selecting no change does not hide a newer one's change", async () => {
	const ctx = session("old-and-new", [linked, parallel]);
	const r = reader({ [cwd]: unrelated, [linked]: undefined, [parallel]: other });
	assert.deepEqual(await select(ctx, r.read), { ...other, root: parallel, worktree: "parallel-change" });
	assert.deepEqual(r.asked, [parallel]);
});

test("a newer explicit registration that is gone, another clone, archived or selecting nothing passes to the older live one", async () => {
	for (const [label, newer, newerStatus] of [
		["gone", gone, worked], ["another clone", foreign, worked], ["archived", parallel, { ...other, archived: "main" }], ["no change", parallel, undefined],
	] as const) {
		const ctx = session(`newer-${label}`, [linked]);
		registered(ctx, newer);
		const r = reader({ [cwd]: unrelated, [linked]: worked, [newer]: newerStatus });
		assert.deepEqual(await select(ctx, r.read), { ...worked, root: linked, worktree: "fix-sidebar" }, label);
		assert.deepEqual(r.asked, newer === parallel ? [parallel, linked] : [linked], `${label}: another clone or a gone folder is never read`);
	}
});

test("the newest explicit registration is the last one the session's history records", async () => {
	const ctx = session("again", [linked, parallel]);
	registered(ctx, linked);
	const r = reader({ [linked]: worked, [parallel]: other });
	assert.deepEqual(await select(ctx, r.read), { ...worked, root: linked, worktree: "fix-sidebar" });
	assert.deepEqual(r.asked, [linked]);
});

test("a malformed explicit registration is passed over and never shows a change", async () => {
	for (const root of ["fix-sidebar", 7, null]) {
		const ctx = session("malformed", [linked]);
		registered(ctx, root);
		const r = reader({ [cwd]: unrelated, [linked]: worked, "fix-sidebar": other });
		assert.deepEqual(await select(ctx, r.read), { ...worked, root: linked, worktree: "fix-sidebar" }, String(root));
		assert.deepEqual(r.asked, [linked]);
	}
	const only = session("only-malformed");
	registered(only, "relative/root");
	const r = reader({ [cwd]: unrelated });
	assert.equal(await select(only, r.read), undefined);
	assert.deepEqual(r.asked, []);
});

test("a choice the session's root does not hold is shown from the registered worktree that holds it", async (t) => {
	const ctx = session("choice-in-worktree", [linked, parallel]);
	const id = ctx.sessionManager.getSessionId();
	rememberSessionChangeChoice(id, { name: "fix-sidebar", root: cwd, commonDir: join(cwd, ".git") });
	t.after(() => clearSessionChangeChoice(id));
	const r = reader({ [cwd]: unrelated, [linked]: other, [parallel]: other });
	const asked: string[][] = [];
	const named: ReadNamed = async (root, name) => { asked.push([root, name]); return root === linked ? worked : undefined; };
	assert.deepEqual(await select(ctx, r.read, resolveWorktree, named), { ...worked, root: linked, worktree: "fix-sidebar" });
	assert.deepEqual(asked, [[cwd, "fix-sidebar"], [parallel, "fix-sidebar"], [linked, "fix-sidebar"]]);
	assert.deepEqual(r.asked, [], "a choice is read by its name only");
	asked.length = 0;
	const refusing: ReadNamed = async (root, name) => { asked.push([root, name]); if (root !== linked) throw new Error("jhon status exited 1: ok false"); return worked; };
	assert.deepEqual(await select(ctx, r.read, resolveWorktree, refusing), { ...worked, root: linked, worktree: "fix-sidebar" }, "a named status that fails passes to the next place");
	assert.deepEqual(asked, [[cwd, "fix-sidebar"], [parallel, "fix-sidebar"], [linked, "fix-sidebar"]]);
});

test("a choice found nowhere shows nothing, and is looked for only at the root and this clone's explicit worktrees", async (t) => {
	const ctx = session("choice-nowhere", [linked]);
	registered(ctx, foreign);
	registered(ctx, gone);
	registered(ctx, child, SUBAGENT_WORKTREE_EVIDENCE);
	ctx.write(join("ldd", "changes", "parallel-change", "tasks.md"), parallel);
	const id = ctx.sessionManager.getSessionId();
	rememberSessionChangeChoice(id, { name: "ghost", root: cwd, commonDir: join(cwd, ".git") });
	t.after(() => clearSessionChangeChoice(id));
	const r = reader({ [cwd]: unrelated, [linked]: worked, [parallel]: other, [child]: other, [foreign]: worked });
	const asked: string[][] = [];
	// Every place answers with some other change: none of them is the choice.
	const named: ReadNamed = async (root, name) => { asked.push([root, name]); return root === linked ? worked : other; };
	assert.equal(await select(ctx, r.read, withChild, named), undefined);
	assert.deepEqual(asked, [[cwd, "ghost"], [linked, "ghost"]]);
	assert.deepEqual(r.asked, []);
});

test("a new choice while the worktrees are read cancels the answer", async (t) => {
	const ctx = session("choice-moves", [linked]);
	const id = ctx.sessionManager.getSessionId();
	rememberSessionChangeChoice(id, { name: "fix-sidebar", root: cwd, commonDir: join(cwd, ".git") });
	t.after(() => clearSessionChangeChoice(id));
	const named: ReadNamed = async (root) => {
		if (root === cwd) rememberSessionChangeChoice(id, { name: "parallel-change", root: cwd, commonDir: join(cwd, ".git") });
		return root === linked ? worked : undefined;
	};
	assert.equal(await select(ctx, reader({}).read, resolveWorktree, named), undefined);
});

test("the owner's session: an old registration and a new one, then /jhon-ldd continue, show the change from the new worktree", async (t) => {
	// The session's root is on the default branch with no change; A was registered for an older change
	// whose worktree now selects nothing, B for today's change, which only B holds.
	const [a, b, today] = [linked, parallel, other];
	const ctx = session("five-days", [a, b]);
	const r = reader({ [cwd]: undefined, [a]: undefined, [b]: today });
	const asked: string[][] = [];
	const named: ReadNamed = async (root, name) => {
		asked.push([root, name]);
		if (root !== b) throw new Error("jhon status exited 1: ok false, change null");
		return today;
	};
	const shown = { ...today, root: b, worktree: "parallel-change" };
	assert.deepEqual(await select(ctx, r.read, resolveWorktree, named), shown, "before the choice");
	const id = ctx.sessionManager.getSessionId();
	rememberSessionChangeChoice(id, { name: today.change, root: cwd, commonDir: join(cwd, ".git") });
	t.after(() => clearSessionChangeChoice(id));
	assert.deepEqual(await select(ctx, r.read, resolveWorktree, named), shown, "after the choice");
	assert.deepEqual(asked, [[cwd, today.change], [b, today.change]]);
	assert.deepEqual(r.asked, [b]);
});

test("LB26: an absent or replaced registered root cannot authorize another checkout", async () => {
	const ctx = session("former-root", [linked]);
	for (const replacement of [undefined, { root: linked, commonDir: join(foreign, ".git") }, resolveWorktree(cwd, cwd)]) {
		const r = reader({ [cwd]: unrelated, [linked]: worked, [parallel]: other });
		assert.equal(await select(ctx, r.read, (path) => path === linked ? replacement : resolveWorktree(path, cwd)), undefined);
		assert.deepEqual(r.asked, []);
	}
});

test("LB26: a child checkout inheriting the only active change is not a session choice", async () => {
	const ctx = session("parent");
	ctx.sessionManager.getEntries().push({
		type: "custom", customType: SESSION_WORKTREE_ENTRY,
		data: { sessionId: ctx.sessionManager.getSessionId(), root: linked, evidence: SUBAGENT_WORKTREE_EVIDENCE },
	});
	const r = reader({ [linked]: unrelated });
	assert.equal(await select(ctx, r.read), undefined);
	assert.deepEqual(r.asked, []);
});

test("LB26: an actual explicit registration of the initial checkout differs from its automatic registration", async () => {
	// The registry writes explicit only when the root was not already enrolled (here Git arrives after session start).
	const active = session("explicit-initial", [cwd], false);
	const idle = session("automatic-initial", [cwd]);
	const recorded = (ctx: ReturnType<typeof session>) => ctx.sessionManager.getEntries().map((e) => (e.data as { evidence: string }).evidence);
	assert.deepEqual(recorded(active), ["explicit"]);
	assert.deepEqual(recorded(idle), ["session:cwd"]);
	const a = reader({ [cwd]: worked });
	const b = reader({ [cwd]: worked });
	assert.deepEqual(await Promise.all([select(active, a.read), select(idle, b.read)]), [{ ...worked, root: cwd }, undefined]);
	assert.deepEqual(a.asked, [cwd]);
	assert.deepEqual(b.asked, []);
});

const workedDir = join("openspec", "changes", "fix-sidebar");
const tasksPath = join(workedDir, "tasks.md");

test("LB26: a change-scoped write binds only the writer, even when both sessions share cwd and unnamed status picks another change", async () => {
	const active = session("wrote-tasks");
	const idle = session("wrote-ordinary-file");
	active.write(tasksPath);
	idle.write(join("src", "sidebar.ts"));
	idle.sessionManager.getEntries().push(...active.sessionManager.getEntries());
	const a = reader({ [cwd]: unrelated });
	const b = reader({ [cwd]: unrelated });
	const asked: string[][] = [];
	const named: ReadNamed = async (root, name, directory) => {
		assert.ok(directory, "a write must supply its exact change directory");
		asked.push([root, name, directory]);
		return { ...worked, tasksFile: join(root, directory, "tasks.md") };
	};
	assert.deepEqual(await Promise.all([select(active, a.read, resolveWorktree, named), select(idle, b.read, resolveWorktree, named)]), [
		{ ...worked, tasksFile: join(cwd, tasksPath), root: cwd }, undefined,
	]);
	assert.deepEqual(asked, [[cwd, "fix-sidebar", workedDir]]);
	assert.deepEqual(a.asked, []);
	assert.deepEqual(b.asked, []);
});

test("LB26: multiple written changes or conflict with an explicitly registered root never choose by recency", async () => {
	const several = session("several-written");
	several.write(tasksPath);
	several.write(join("ldd", "changes", "parallel-change", "tasks.md"));
	const conflict = session("registered-and-written", [linked]);
	conflict.write(tasksPath);
	const r = reader({ [cwd]: unrelated, [linked]: worked });
	const named: ReadNamed = async (_root, name) => name === worked.change ? worked : other;
	assert.deepEqual(await Promise.all([select(several, r.read, resolveWorktree, named), select(conflict, r.read, resolveWorktree, named)]), [undefined, undefined]);
	assert.deepEqual(r.asked, []);
});

for (const reason of ["archived", "absent", "removed worktree"] as const) {
	test(`a prior write to a change that is ${reason} does not hide a live write or explicit registration`, async () => {
		for (const live of ["write", "registration"]) {
			const ctx = session(`stale-${reason}-${live}`, live === "registration" ? [linked] : []);
			const oldRoot = reason === "removed worktree" ? gone : parallel;
			ctx.write(join("ldd", "changes", other.change, "tasks.md"), oldRoot);
			if (live === "write") ctx.write(tasksPath, linked);
			const named: ReadNamed = async (root, name) => {
				if (root === linked && name === worked.change) return worked;
				if (reason === "absent") return undefined;
				return reason === "archived" ? { ...other, archived: "main" } : other;
			};
			const r = reader({ [linked]: worked });
			assert.deepEqual(await select(ctx, r.read, resolveWorktree, named), { ...worked, root: linked, worktree: "fix-sidebar" }, live);
		}
	});
}

test("four named reads cannot establish a single live write when a fifth is unresolved", async () => {
	const ctx = session("write-budget");
	const names = [worked.change, "stale-a", "stale-b", "stale-c", "unresolved"];
	for (const name of names) ctx.write(join("ldd", "changes", name, "tasks.md"));
	const asked: string[] = [];
	const result = await select(ctx, reader({}).read, resolveWorktree, async (_root, name) => {
		asked.push(name);
		return name === worked.change ? worked : undefined;
	});
	assert.deepEqual({ asked, result }, { asked: names.slice(0, 4), result: undefined });
});

test("three absent writes leave one status read for the registered roots", async () => {
	const ctx = session("shared-budget", [linked, parallel]);
	for (const name of ["stale-a", "stale-b", "stale-c"]) ctx.write(join("ldd", "changes", name, "tasks.md"));
	for (const fourth of [undefined, other]) {
		const r = reader({ [linked]: worked, [parallel]: fourth });
		let writes = 0;
		const result = await select(ctx, r.read, resolveWorktree, async () => { writes++; return undefined; });
		assert.deepEqual({ writes, roots: r.asked, result }, { writes: 3, roots: [parallel], result: fourth && { ...other, root: parallel, worktree: "parallel-change" } });
	}
});

test("a timed-out write lookup is not absence evidence beside a live write", async () => {
	const ctx = session("uncertain-write");
	ctx.write(tasksPath);
	ctx.write(join("ldd", "changes", other.change, "tasks.md"));
	assert.equal(await select(ctx, reader({}).read, resolveWorktree, async (_root, name) => {
		if (name === worked.change) throw new Error("status timed out");
		return other;
	}), undefined);
});

test("LB26: unverified, unchanged and archived paths do not bind a named change", async () => {
	const ctx = session("uncertain-edits");
	const unavailable = { kind: "unavailable", reason: "unverified" };
	const same = { kind: "text", text: "same\n" };
	ctx.write(tasksPath, cwd, unavailable);
	ctx.write(tasksPath, cwd, same, same);
	ctx.write(join("openspec", "changes", "archive", "fix-sidebar", "tasks.md"));
	const r = reader({ [cwd]: worked });
	const asked: string[] = [];
	assert.equal(await select(ctx, r.read, resolveWorktree, async (_root, name) => { asked.push(name); return worked; }), undefined);
	assert.deepEqual(r.asked, []);
	assert.deepEqual(asked, []);
});

test("LB26: the default reader queries the exact named change without altering unnamed status metadata", { skip: process.platform === "win32" && "POSIX fake binary" }, async (t) => {
	const ctx = session("with-named-reader");
	const change = "T348.sidebar_test";
	const directory = join("ldd", "changes", change);
	const bin = join(ISOLATED_ROOT, "fake-jhon");
	mkdirSync(join(cwd, directory), { recursive: true });
	const previous = process.env.JHON_BIN;
	process.env.JHON_BIN = bin;
	t.after(() => { if (previous === undefined) delete process.env.JHON_BIN; else process.env.JHON_BIN = previous; });
	ctx.write(join(directory, "proposal.md"));
	const shown = { ok: true, change, directory, mode: "super-yolo", tasks: { slices: [] } };
	const fixture = (reply: unknown, code = 0) => writeFileSync(bin, `#!/bin/sh
case "$#:$1:$2:$3" in
  2:status:--json:) printf '%s' '{"mode":"normal","change":null}'; exit 1;;
  3:status:${change}:--json) printf '%s' '${JSON.stringify(reply)}'; exit ${code};;
  3:status:${worked.change}:--json) printf '%s' '${JSON.stringify({ ...shown, change: worked.change, directory: workedDir })}'; exit 0;;
  *) exit 9;;
esac
`, { mode: 0o700 });
	const r = reader({ [cwd]: unrelated });
	fixture(shown);
	assert.equal(await readLddStatus(cwd, bin), undefined);
	assert.equal(permissionMode(cwd), "normal");
	assert.deepEqual(await select(ctx, r.read), { change, slices: [], detail: [], root: cwd });
	for (const reply of [{ ...shown, directory: workedDir }, { ...shown, change: worked.change }, { ...shown, umbrellas: [change] }, { ...shown, archived: "main" }]) {
		fixture(reply);
		assert.equal(await select(ctx, r.read), undefined);
	}
	const two = session("two-named-cli-reads");
	two.write(join(directory, "tasks.md"));
	two.write(tasksPath);
	const absent = { ok: false, change: null, activeChanges: [worked.change] };
	const answers = [];
	for (const [reply, code] of [[absent, 1], [absent, 2], [{ ...absent, activeChanges: [change] }, 1], [{}, 0], [{ ...shown, tasks: null }, 0], [{ ...shown, directory: workedDir }, 0]] as const) {
		fixture(reply, code);
		answers.push((await select(two, r.read))?.change);
	}
	assert.deepEqual(answers, [worked.change, undefined, undefined, undefined, undefined, undefined], "only the CLI's named not-found response rules out a conflicting write");
	const sessionId = ctx.sessionManager.getSessionId();
	rememberSessionChangeChoice(sessionId, { name: change, root: cwd, commonDir: join(cwd, ".git") });
	t.after(() => clearSessionChangeChoice(sessionId));
	ctx.write(tasksPath); // A prior write to another change cannot overrule the explicit choice.
	fixture(shown);
	assert.deepEqual(await select(ctx, r.read), { change, slices: [], detail: [], root: cwd });
	fixture({ ...shown, directory: workedDir });
	assert.equal(await select(ctx, r.read), undefined, "the unscoped named read still checks the exact change directory");
	fixture(shown, 1);
	assert.equal(await select(ctx, r.read), undefined, "a failing named status cannot bind even if it printed JSON");
	assert.equal(permissionMode(cwd), "normal");
	assert.deepEqual(r.asked, []);
});

test("standalone selection still reports the cwd's change before any worked roots", async () => {
	const ctx = session("standalone", [linked]);
	const r = reader({ [cwd]: unrelated, [linked]: worked });
	assert.deepEqual(await lddOfSession(ctx.cwd, recentSessionRoots("standalone", ctx.sessionManager.getEntries()), r.read, () => true), unrelated);
	assert.deepEqual(r.asked, [cwd]);
});
