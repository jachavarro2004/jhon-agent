/**
 * T273b: with the sandbox on, pi's bash runs a line with `jhon sandbox run
 * --also-write <folder>` for exactly the folders the engine's answer to
 * that call opened (pre-tool's `jhonAlsoWrite`), before `--`, and only once;
 * a line the engine opened nothing for runs with the argv it had before.
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test, { type TestContext } from "node:test";
import { judge, type JhonPiConfig } from "../../lib/guards/guards.ts";
import { wireSandbox } from "../../lib/guards/sandbox.ts";

function scratch(t: TestContext, prefix: string): string {
	const d = realpathSync(mkdtempSync(join(tmpdir(), prefix)));
	t.after(() => rmSync(d, { recursive: true, force: true }));
	return d;
}

/** A jhon whose status pins project, whose pre-tool opens `folder` for a line naming it, and that logs each `sandbox run` and runs its program. */
function fakeJhon(dir: string, project: string, folder: string) {
	const bin = join(dir, "jhon"), log = join(dir, "runs.log");
	const status = JSON.stringify({ mode: "on", can_run: true, reason: "", fix: "", project });
	const opened = JSON.stringify({ hookSpecificOutput: { hookEventName: "PreToolUse", additionalContext: "note (not a refusal; the call ran): the sandbox opens it", jhonAlsoWrite: [folder] } });
	writeFileSync(log, "");
	writeFileSync(bin, `#!/bin/sh
case "$1 $2" in
"sandbox status") printf '%s\\n' '${status}'; exit 0 ;;
"sandbox profile") echo work; exit 0 ;;
"hook pre-tool") input=$(cat); case "$input" in *Media*) printf '%s\\n' '${opened}' ;; esac; exit 0 ;;
"sandbox run") printf '%s\\n' "$*" >> '${log}'; while [ "$1" != "--" ]; do shift; done; shift; exec "$@" ;;
esac
exit 2
`);
	chmodSync(bin, 0o755);
	return { bin, runs: () => readFileSync(log, "utf8").split("\n").filter(Boolean) };
}

function fakePi() {
	const tools = new Map<string, any>();
	const handlers = new Map<string, ((event: any, ctx: any) => unknown)[]>();
	const pi = { registerTool: (tool: any) => tools.set(tool.name, tool), on: (name: string, h: any) => handlers.set(name, [...(handlers.get(name) ?? []), h]) };
	const fire = async (name: string, event: any, ctx: any) => { for (const h of handlers.get(name) ?? []) await h(event, ctx); };
	return { pi, tools, fire };
}

const ctxAt = (cwd: string) => ({ cwd, hasUI: false, sessionManager: { getSessionId: () => "s", getSessionFile: () => undefined }, ui: { notify: () => {} } });

for (const pinned of [true, false]) {
	test(`T273b: bash runs with --also-write for the folders the engine opened, once (${pinned ? "a project" : "no project"})`, { skip: !existsSync("/bin/bash") && "needs /bin/bash" }, async (t) => {
		const d = scratch(t, "jhon-t273b-proj-");
		if (pinned) mkdirSync(join(d, ".git"));
		const media = join(scratch(t, "jhon-t273b-media-"), "Media");
		mkdirSync(media);
		const fake = fakeJhon(scratch(t, "jhon-t273b-fake-"), pinned ? d : "", media);
		const { pi, tools, fire } = fakePi();
		wireSandbox(pi, { jhon: fake.bin, env: {} });
		await fire("session_start", {}, ctxAt(d));
		const config: JhonPiConfig = { jhon: fake.bin, orchestrator: "", vcsDirs: [], protected: [], inspectAllow: [] };
		const head = pinned ? ["sandbox", "run", "--project", d] : ["sandbox", "run", "--no-project"];
		const line = `echo x > ${media}/a.txt`;
		assert.equal(await judge("bash", { command: line }, { config, cwd: d, child: true, interactive: false }), null);
		await tools.get("bash").execute("c1", { command: line }, undefined, undefined, ctxAt(d));
		// The same line again, judged again: opened again; run with no answer of its own: nothing opened.
		await tools.get("bash").execute("c2", { command: line }, undefined, undefined, ctxAt(d));
		assert.equal(await judge("bash", { command: "echo x > out.txt" }, { config, cwd: d, child: true, interactive: false }), null);
		await tools.get("bash").execute("c3", { command: "echo x > out.txt" }, undefined, undefined, ctxAt(d));
		const shell = fake.runs().map((r) => r.split(" "));
		assert.deepEqual(shell.map((a) => a.slice(0, head.length + 2)), [
			[...head, "--also-write", media],
			[...head, "--profile", "work"],
			[...head, "--profile", "work"],
		]);
		assert.equal(shell[0][head.length + 2], "--profile");
		assert.equal(readFileSync(join(media, "a.txt"), "utf8"), "x\n");
	});
}
