/**
 * T273: a sub-agent's processes end with it. A pi child that receives
 * SIGTERM (lib/agents/agents.ts stops a child that way, on a cancel or its
 * timeout) ends every bash command it started, the programs they started
 * too, with the sandbox off as with it on; and it says so to the guards it
 * runs (LINES_END_WITH_AGENT_ENV), which then let a wait loop run. A
 * top-level session gets neither.
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test, { type TestContext } from "node:test";
import { fileURLToPath } from "node:url";
import { LINES_END_WITH_AGENT_ENV, wireSandbox } from "../../lib/guards/sandbox.ts";
import { waitFor } from "../support/bounded-wait.ts";

const LIB = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "lib", "guards", "sandbox.ts");

function scratch(t: TestContext, prefix: string): string {
	const d = realpathSync(mkdtempSync(join(tmpdir(), prefix)));
	t.after(() => rmSync(d, { recursive: true, force: true }));
	return d;
}

/**
 * A jhon whose sandbox status gives the mode (on: pinned to project), whose
 * profile is work, and whose `sandbox run ... -- <program> ...` runs the
 * program in its place, as the real one runs it in bubblewrap.
 */
function fakeJhon(dir: string, mode: "on" | "off", project: string): string {
	const bin = join(dir, "jhon");
	const status = JSON.stringify({ mode, can_run: true, reason: "", fix: "", project: mode === "on" ? project : "" });
	writeFileSync(bin, `#!/bin/sh
case "$1 $2" in
"sandbox status") printf '%s\\n' '${status}'; exit 0 ;;
"sandbox profile") echo work; exit 0 ;;
"sandbox run") while [ "$1" != "--" ]; do shift; done; shift; exec "$@" ;;
esac
exit 2
`);
	chmodSync(bin, 0o755);
	return bin;
}

/** A pi session in its own process: its bash tool runs `command`; it prints "ran" once the command started. */
function session(dir: string, jhon: string, child: boolean, command: string) {
	const script = join(dir, "session.mts");
	writeFileSync(script, `
import { wireSandbox } from ${JSON.stringify(LIB)};
const tools = new Map(), handlers = new Map();
const pi = { registerTool: (t) => tools.set(t.name, t), on: (n, h) => handlers.set(n, [...(handlers.get(n) ?? []), h]) };
const ctx = { cwd: ${JSON.stringify(dir)}, hasUI: false, sessionManager: { getSessionId: () => "s", getSessionFile: () => undefined }, ui: { notify: () => {} } };
wireSandbox(pi, { jhon: ${JSON.stringify(jhon)} });
for (const h of handlers.get("session_start") ?? []) await h({}, ctx);
process.stdout.write("env:" + (process.env.${LINES_END_WITH_AGENT_ENV} ?? "") + "\\n");
// The child's own signal that the command returned (its group then left liveGroups).
tools.get("bash").execute("c", { command: ${JSON.stringify(command)} }, undefined, undefined, ctx).then(() => process.stdout.write("returned\\n"));
`);
	const env = { ...process.env, JHON_PI_CHILD: child ? "1" : "", [LINES_END_WITH_AGENT_ENV]: "" };
	return spawn(process.execPath, ["--experimental-strip-types", "--no-warnings", script], { cwd: dir, env, stdio: ["ignore", "pipe", "pipe"] });
}

function alive(pid: number): boolean {
	try { process.kill(pid, 0); } catch { return false; }
	try { return !/\) Z /.test(readFileSync(`/proc/${pid}/stat`, "utf8")); } catch { return false; }
}

async function stopped(t: TestContext, child: boolean, sandbox: "on" | "off", command = (pidFile: string) => `sleep 273.7 & echo $! > ${pidFile}; wait`, untilReturned = false): Promise<{ sleep: number; said: string; left: boolean }> {
	const d = scratch(t, "jhon-t273-ends-");
	mkdirSync(join(d, "bin"));
	const jhon = fakeJhon(join(d, "bin"), sandbox, d);
	const pidFile = join(d, "sleep.pid");
	const s = session(d, jhon, child, command(pidFile));
	let out = "", err = "";
	s.stdout.setEncoding("utf8");
	s.stdout.on("data", (x: string) => { out += x; });
	s.stderr.setEncoding("utf8");
	s.stderr.on("data", (x: string) => { err += x; });
	let sleep = 0;
	// The whole group the command ran in, so a loop it left behind is gone too.
	t.after(() => {
		if (sleep && alive(sleep)) {
			const group = Number(readFileSync(`/proc/${sleep}/stat`, "utf8").split(") ")[1]?.split(" ")[2]);
			try { process.kill(group > 1 ? -group : sleep, "SIGKILL"); } catch { /* Already gone. */ }
		}
		s.kill("SIGKILL");
	});
	await waitFor(() => existsSync(pidFile) && readFileSync(pidFile, "utf8").endsWith("\n"), "the command started").catch((e) => {
		throw new Error(`${e.message} (stdout ${JSON.stringify(out)}, stderr ${JSON.stringify(err)})`);
	});
	sleep = Number(readFileSync(pidFile, "utf8").trim());
	assert.ok(alive(sleep), "the sleep runs");
	// Sequenced on the child's own word that the command returned, never on time.
	if (untilReturned) await waitFor(() => /^returned$/m.test(out), "the command returned");
	const exited = new Promise((r) => s.on("exit", r));
	s.kill("SIGTERM");
	await exited;
	let left = true;
	for (const end = Date.now() + 5000; Date.now() < end && left; await new Promise((r) => setTimeout(r, 20))) left = alive(sleep);
	return { sleep, said: out, left };
}

test("T273: a pi child stopped with SIGTERM leaves no process of its bash commands, with the sandbox off", { skip: !existsSync("/bin/sh") && "needs /bin/sh" }, async (t) => {
	const r = await stopped(t, true, "off");
	assert.equal(r.left, false, `the child's sleep (pid ${r.sleep}) still runs after the child ended`);
	// The child says so to the guards it runs: its command's foreground ends with it.
	assert.match(r.said, /^env:foreground$/m);
});

test("T273: the same with the sandbox on (jhon sandbox run in the child's group)", { skip: !existsSync("/bin/sh") && "needs /bin/sh" }, async (t) => {
	const r = await stopped(t, true, "on");
	assert.equal(r.left, false, `the child's sleep (pid ${r.sleep}) still runs after the child ended`);
	assert.match(r.said, /^env:sandbox$/m);
});

// The gap the guard closes: with the sandbox off, a loop the line puts in
// the background leaves the command's group, which leaves liveGroups when
// the command returns, so it outlives the child's SIGTERM. safety-guard
// refuses that line under the foreground claim (test/guards
// repository_location_decisions_test.go, TestABackgroundedWaitStaysRefused).
test("T273: with the sandbox off, a loop the command put in the background outlives the child, so the claim covers the foreground only", { skip: !existsSync("/bin/sh") && "needs /bin/sh" }, async (t) => {
	const r = await stopped(t, true, "off", (pidFile) => `(while true; do sleep 273.7; done) >/dev/null 2>&1 & echo $! > ${pidFile}`, true);
	assert.match(r.said, /^env:foreground$/m);
	assert.equal(r.left, true, "a backgrounded loop survives the child's SIGTERM with the sandbox off");
});

test("T273: a top-level session neither ends its commands on SIGTERM nor tells the guards its lines end with it", { skip: !existsSync("/bin/sh") && "needs /bin/sh" }, async (t) => {
	const r = await stopped(t, false, "off");
	assert.match(r.said, /^env:$/m);
	assert.equal(r.left, true, "a top-level session's command keeps running, as before");
});

test("T273: wiring the sandbox in a child sets the marker on the environment it is given", () => {
	const env: NodeJS.ProcessEnv = { JHON_PI_CHILD: "1" };
	wireSandbox({ registerTool: () => {}, on: () => {} }, { jhon: undefined, env });
	assert.equal(env[LINES_END_WITH_AGENT_ENV], "foreground", "no session start yet: the foreground only");
	const top: NodeJS.ProcessEnv = {};
	wireSandbox({ registerTool: () => {}, on: () => {} }, { jhon: undefined, env: top });
	assert.equal(top[LINES_END_WITH_AGENT_ENV], undefined);
});
