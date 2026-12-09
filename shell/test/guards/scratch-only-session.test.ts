/**
 * T273: a session in no git repository with the sandbox on runs its
 * commands in the sandbox with no project (`jhon sandbox run --no-project
 * --profile work`): it reads, and a write outside the scratch roots, the
 * caches and sandbox.allow_write stops with the sandbox's note. It asks for
 * no profile (a network line has no project to run outside for) and pins no
 * project for its children. A session in a repository runs as before.
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test, { type TestContext } from "node:test";
import { noRepositoryNote, SANDBOX_PROJECT_ENV, wireSandbox } from "../../lib/guards/sandbox.ts";

function scratch(t: TestContext, prefix: string): string {
	const d = realpathSync(mkdtempSync(join(tmpdir(), prefix)));
	t.after(() => rmSync(d, { recursive: true, force: true }));
	return d;
}

/** A jhon whose status names project (on), that logs each call and runs a `sandbox run`'s program in its place. */
function fakeJhon(dir: string, project: string) {
	const bin = join(dir, "jhon"), log = join(dir, "calls.log");
	const status = JSON.stringify({ mode: "on", can_run: true, reason: "", fix: "", project });
	writeFileSync(log, "");
	writeFileSync(bin, `#!/bin/sh
printf '%s\\n' "$*" >> '${log}'
case "$1 $2" in
"sandbox status") printf '%s\\n' '${status}'; exit 0 ;;
"sandbox profile") echo work; exit 0 ;;
"sandbox run") while [ "$1" != "--" ]; do shift; done; shift; exec "$@" ;;
esac
exit 2
`);
	chmodSync(bin, 0o755);
	return { bin, calls: () => readFileSync(log, "utf8").split("\n").filter(Boolean) };
}

function fakePi() {
	const tools = new Map<string, any>();
	const handlers = new Map<string, ((event: any, ctx: any) => unknown)[]>();
	const pi = { registerTool: (tool: any) => tools.set(tool.name, tool), on: (name: string, h: any) => handlers.set(name, [...(handlers.get(name) ?? []), h]) };
	const fire = async (name: string, event: any, ctx: any) => { for (const h of handlers.get(name) ?? []) await h(event, ctx); };
	return { pi, tools, fire };
}

const ctxAt = (cwd: string, notes: unknown[] = []) => ({ cwd, hasUI: false, sessionManager: { getSessionId: () => "s", getSessionFile: () => undefined }, ui: { notify: (text: string, level: string) => notes.push([text, level]) } });
const textOf = (result: any): string => (result.content ?? []).map((c: any) => c.text ?? "").join("\n");

test("T273: in no repository, bash, inspect and a job run as `jhon sandbox run --no-project --profile work`, and no project is pinned", { skip: !existsSync("/bin/bash") && "needs /bin/bash" }, async (t) => {
	const bare = scratch(t, "jhon-t273-bare-");
	const fake = fakeJhon(scratch(t, "jhon-t273-fake-"), "");
	const env: NodeJS.ProcessEnv = { [SANDBOX_PROJECT_ENV]: "/an/earlier/session" };
	const { pi, tools, fire } = fakePi();
	const notes: unknown[] = [];
	const sandbox = wireSandbox(pi, { jhon: fake.bin, env });
	await fire("session_start", {}, ctxAt(bare, notes));
	for (const tool of ["bash", "bash_background", "monitor"]) assert.equal(await sandbox.gate(tool, bare), undefined, tool);
	const r = await tools.get("bash").execute("c", { command: "echo read-ok" }, undefined, undefined, ctxAt(bare));
	assert.match(textOf(r), /read-ok/);
	const run = fake.calls().find((c) => c.startsWith("sandbox run"));
	assert.match(run ?? "", /^sandbox run --no-project --profile work -- \S*sh -c echo read-ok$/);
	assert.equal(fake.calls().some((c) => c.startsWith("sandbox profile")), false, "no profile is asked: nothing runs outside with no project");
	assert.deepEqual(await sandbox.startArgv("git", ["status"], bare), { program: fake.bin, args: ["sandbox", "run", "--no-project", "--profile", "work", "--", "git", "status"] });
	assert.ok(sandbox.jobOperations(undefined), "a job runs through the sandbox");
	assert.equal(SANDBOX_PROJECT_ENV in env, false, "no project is pinned for the children");
	assert.deepEqual(notes, [[noRepositoryNote({ mode: "on", canRun: true, reason: "", fix: "", project: "" }), "warning"]]);
	assert.match(String((notes[0] as string[])[0]), /runs in the sandbox with no project: it reads as anywhere, and writes only the scratch roots/);
});

test("T273 preserve: in a repository, bash runs pinned to it with the profile the engine names, as before", { skip: !existsSync("/bin/bash") && "needs /bin/bash" }, async (t) => {
	const d = scratch(t, "jhon-t273-proj-");
	mkdirSync(join(d, ".git"));
	const fake = fakeJhon(scratch(t, "jhon-t273-fake-"), d);
	const env: NodeJS.ProcessEnv = {};
	const { pi, tools, fire } = fakePi();
	const sandbox = wireSandbox(pi, { jhon: fake.bin, env });
	await fire("session_start", {}, ctxAt(d));
	await tools.get("bash").execute("c", { command: "echo in-project" }, undefined, undefined, ctxAt(d));
	assert.match(fake.calls().find((c) => c.startsWith("sandbox run")) ?? "", new RegExp(`^sandbox run --project ${d} --profile work -- \\S*sh -c echo in-project$`));
	assert.ok(fake.calls().some((c) => c.startsWith(`sandbox profile --project ${d} -- echo in-project`)));
	assert.deepEqual(await sandbox.startArgv("git", ["status"], d), { program: fake.bin, args: ["sandbox", "run", "--project", d, "--profile", "work", "--", "git", "status"] });
	assert.equal(env[SANDBOX_PROJECT_ENV], d);
});
