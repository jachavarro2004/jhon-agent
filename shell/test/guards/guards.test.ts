/**
 * pi's guard spawn and the jhon-scout write scope (T123, L773): judge() runs
 * `jhon hook pre-tool` with the child's environment, so vcs-guard reads the
 * agent from JHON_PI_AGENT (set by childEnv, shell/lib/agents/agents.ts), and pi's
 * payload names no agent_type.
 *
 *   jhon test
 */

import "../support/isolated-env.ts";
import { test, after } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync, chmodSync } from "node:fs";
import { spawnSync } from "node:child_process";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { formatEdited, judge, type CallContext, type JhonPiConfig } from "../../lib/guards/guards.ts";

const REPO = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
const HOOK_BIN = process.env.JHON_TEST_BIN || join(REPO, "build", "jhon");
const SCRATCH = realpathSync(mkdtempSync(join(tmpdir(), "jhon-guards-")));
after(() => rmSync(SCRATCH, { recursive: true, force: true }));
Object.assign(process.env, { HOME: "/home/jhon-guards-test", XDG_STATE_HOME: join(SCRATCH, "state"), JHON_ROOT: REPO });

const configOf = (jhon: string): JhonPiConfig => ({ jhon, orchestrator: "/nonexistent", vcsDirs: [".git"], protected: [join(SCRATCH, "fw")], inspectAllow: [] });

/** A git repository under SCRATCH. */
function repo(name: string): string {
  const dir = join(SCRATCH, name);
  mkdirSync(dir, { recursive: true });
  assert.equal(spawnSync("git", ["init", "-q", dir]).status, 0);
  return dir;
}

/** Runs fn as a pi explore child: the environment childEnv gives it. */
async function asExplore<T>(fn: () => Promise<T>): Promise<T> {
  const saved = { child: process.env.JHON_PI_CHILD, agent: process.env.JHON_PI_AGENT };
  Object.assign(process.env, { JHON_PI_CHILD: "1", JHON_PI_AGENT: "explore" });
  try { return await fn(); } finally {
    for (const [k, v] of [["JHON_PI_CHILD", saved.child], ["JHON_PI_AGENT", saved.agent]] as const) {
      if (v === undefined) delete process.env[k]; else process.env[k] = v;
    }
  }
}

test("the guard spawn inherits JHON_PI_AGENT and the payload names no agent_type", async () => {
  const dir = repo("record");
  const bin = join(SCRATCH, "fake-jhon");
  const log = join(SCRATCH, "fake-jhon.log");
  writeFileSync(bin, `#!/bin/sh\n{ printf 'agent=%s\\n' "$JHON_PI_AGENT"; cat; } > '${log}'\nexit 0\n`);
  chmodSync(bin, 0o755);
  const ctx: CallContext = { config: configOf(bin), cwd: dir, child: true, interactive: false };
  assert.equal(await asExplore(() => judge("write", { path: join(dir, "src/app.go"), content: "x" }, ctx)), null);
  const [first, ...rest] = readFileSync(log, "utf8").split("\n");
  assert.equal(first, "agent=explore");
  const payload = JSON.parse(rest.join("\n"));
  assert.equal("agent_type" in payload, false);
  assert.equal(payload.agent_id, "pi-child");
});

// T274a: every payload pi sends says it is pi's (jhon_runtime), the main
// session's and a child's, so the engine keeps the line Claude Code's dialog
// needs for "always" out of pi's ask, which is its dialog's title.
test("pi's payload says it is pi's, and pi's ask carries no always line", async () => {
  const dir = repo("runtime");
  const bin = join(SCRATCH, "fake-jhon-runtime");
  const log = join(SCRATCH, "fake-jhon-runtime.log");
  writeFileSync(bin, `#!/bin/sh\ncat > '${log}'\nexit 0\n`);
  chmodSync(bin, 0o755);
  for (const child of [false, true]) {
    const ctx: CallContext = { config: configOf(bin), cwd: dir, child, interactive: !child };
    assert.equal(await judge("bash", { command: "git status" }, ctx), null);
    assert.equal(JSON.parse(readFileSync(log, "utf8")).jhon_runtime, "pi", child ? "a child's payload" : "the main session's payload");
  }
  const asked = await judge("bash", { command: "git push" }, { config: configOf(HOOK_BIN), cwd: dir, child: false, interactive: true });
  assert.ok(asked && "ask" in asked, `git push is asked: ${JSON.stringify(asked)}`);
  assert.deepEqual(asked, { ask: "push: git push", scope: { class: "push", timedRoot: dir,
    always: { root: dir, owner: `\`jhon grant push --always --root ${dir}\`` } } });
});

test("T274a Pi drops invalid or ambiguous scope without changing the question", async () => {
  const dir = repo("scope");
  const reply = join(dir, "reply.json"), bin = join(dir, "fake-jhon");
  writeFileSync(bin, `#!/bin/sh\nexec /usr/bin/cat '${reply}'\n`);
  chmodSync(bin, 0o755);
  const ctx: CallContext = { config: configOf(bin), cwd: dir, child: false, interactive: true };
  const ask = "push: git push";
  for (const scope of [undefined, [{ class: "push", timedRoot: dir }], { class: "push", timedRoot: "relative" },
    { class: "outside-write", timedRoot: dir, sessionFolder: dir },
    { class: "deploy", always: { root: dir, owner: "not a valid always" } },
    { class: "outside-write", always: { root: dir, owner: "no folder" } }]) {
    writeFileSync(reply, JSON.stringify({ hookSpecificOutput: { permissionDecision: "ask", permissionDecisionReason: ask, jhonAskScope: scope } }));
    assert.deepEqual(await judge("bash", { command: "git push" }, ctx), { ask });
  }
});

// T153 (L957): jhon-scout's write beyond its record runs with a note (refused before).
test("a jhon-scout child's write outside its record runs with a note through the real binary", async () => {
  const dir = repo("real");
  const ctx: CallContext = { config: configOf(HOOK_BIN), cwd: dir, child: true, interactive: false };
  const tasks = { path: join(dir, "openspec/changes/c/tasks.md"), content: "x" };
  assert.equal(await asExplore(() => judge("write", tasks, ctx)), null);
  assert.match(await formatEdited(ctx.config, "write", tasks, dir) ?? "", /^note \(not a refusal; the call ran\): jhon-scout writes only its change's exploration\.md or research\.md/);
  const record = { path: join(dir, "openspec/changes/c/exploration.md"), content: "x" };
  assert.equal(await asExplore(() => judge("write", record, ctx)), null);
  assert.equal(await formatEdited(ctx.config, "write", record, dir), undefined);
});

// T268 (L1762): a guard that does not answer in time refuses, and says what
// the owner runs, and for a PR the check that says what holds it: "try
// again" made the owner's agent retry five times a check that could never
// answer in time. T343 (L360, L368): a first read of a large repository can
// be slow and the second is usually not, so the call may be run once more,
// never a third time.
test("a guard that does not answer in time says to run the call once more, never a third time, and what the owner runs", async () => {
  const dir = repo("timeout");
  const bin = join(SCRATCH, "silent-jhon");
  writeFileSync(bin, "#!/bin/sh\nexec sleep 30\n");
  chmodSync(bin, 0o755);
  const ctx: CallContext = { config: configOf(bin), cwd: dir, child: false, interactive: true, hookTimeoutMs: 300 };
  assert.deepEqual(await judge("bash", { command: "gh pr create --title x" }, ctx), {
    block: true,
    reason: "jhon hook pre-tool did not answer in 0.3s; the call is refused. Run the same call once more: a first read of a large repository can be slow, and the second is usually not. If it is refused the same way again, do not run it a third time: the owner runs `jhon doctor` (and `jhon deliver check <change>` for a PR), which name what is slow or blocked.",
  });
});

// T276: the cost of a pi call. An edit or a write started two hook
// processes, pre-tool before it and format-edit after it. pre-tool now says
// when no formatter could ever take the file (an extension none takes), and
// the result starts no second process for it. A file a formatter could take
// runs format-edit as before, even where its project states none yet (a
// sibling call may write the go.mod, E2); one its project formats is
// formatted after the edit, with the note.
test("an edit or a write of a file no formatter takes starts one hook process; a file one could take still runs format-edit (T276)", async (t) => {
  const dir = repo("t276-plain");
  const bin = join(SCRATCH, "logged-jhon");
  const log = join(SCRATCH, "logged-jhon.log");
  writeFileSync(bin, `#!/bin/sh\nprintf '%s %s\\n' "$1" "$2" >> '${log}'\nexec '${HOOK_BIN}' "$@"\n`);
  chmodSync(bin, 0o755);
  const settings = join(SCRATCH, "t276-settings.toml");
  writeFileSync(settings, "schema = 1\n\n[sandbox]\nmode = \"off\"\n");
  const saved = process.env.JHON_SETTINGS;
  process.env.JHON_SETTINGS = settings;
  t.after(() => { if (saved === undefined) delete process.env.JHON_SETTINGS; else process.env.JHON_SETTINGS = saved; });
  const hooks = () => {
    let lines: string[] = [];
    try { lines = readFileSync(log, "utf8").split("\n").filter(Boolean); } catch { /* none yet */ }
    rmSync(log, { force: true });
    return lines.filter((l) => l.startsWith("hook "));
  };
  const call = async (cwd: string, toolName: string, input: Record<string, unknown>) => {
    const ctx: CallContext = { config: configOf(bin), cwd, child: false, interactive: false };
    hooks();
    const verdict = await judge(toolName, input, ctx);
    assert.ok(verdict === null || !("block" in verdict), `${toolName} ${JSON.stringify(input)}: ${JSON.stringify(verdict)}`);
    const note = await formatEdited(ctx.config, toolName, input, cwd);
    return { started: hooks(), note };
  };
  for (const [toolName, input] of [
    ["write", { path: join(dir, "README.md"), content: "# r\n" }],
    ["write", { path: "notes/plan.txt", content: "x\n" }],
    ["edit", { path: join(dir, "docs", "a.md"), edits: [{ oldText: "a", newText: "b" }] }],
  ] as const) {
    const { started } = await call(dir, toolName, input);
    assert.deepEqual(started, ["hook pre-tool"], `${toolName} ${JSON.stringify(input)}: one hook process, no format-edit`);
  }
  // A Go file with no go.mod: no formatter now, but a sibling call may write one, so format-edit runs (and does nothing).
  const loose = await call(dir, "edit", { path: join(dir, "src", "a.go"), edits: [{ oldText: "a", newText: "b" }] });
  assert.deepEqual(loose.started, ["hook pre-tool", "hook format-edit"], "a .go file: format-edit after the edit");
  assert.doesNotMatch(loose.note ?? "", /reformatted/);
  // A call pre-tool was not asked about (no judgement on record) runs format-edit, as before.
  hooks();
  assert.equal(await formatEdited(configOf(bin), "write", { path: join(dir, "README.md"), content: "# r\n" }, dir), undefined);
  assert.deepEqual(hooks(), ["hook format-edit"], "no answer from pre-tool: format-edit runs as before");
  // A Go module's file: gofmt rewrites it after the edit, and the agent is told.
  if (spawnSync("gofmt", ["-h"]).error) return t.skip("gofmt is not installed");
  const mod = repo("t276-gomod");
  writeFileSync(join(mod, "go.mod"), "module example.com/x\n");
  writeFileSync(join(mod, "a.go"), "package x\nfunc  A( ) int { return 1 }\n");
  const { started, note } = await call(mod, "edit", { path: join(mod, "a.go"), edits: [{ oldText: "1", newText: "1" }] });
  assert.deepEqual(started, ["hook pre-tool", "hook format-edit"], "a formatted file: format-edit after the edit");
  assert.equal(readFileSync(join(mod, "a.go"), "utf8"), "package x\n\nfunc A() int { return 1 }\n");
  assert.match(note ?? "", /jhon: gofmt reformatted a\.go; read it again before the next edit/);
});

// Append to shell/test/guards/guards.test.ts (uses its repo, SCRATCH, HOOK_BIN, configOf, judge, formatEdited, CallContext).
// T276 verify E2: pi's default parallel mode preflights every sibling tool call of one
// assistant message (tool_call) before any of them runs (pi docs/extensions.md:979). A Go
// file written in the same message as its go.mod is judged while go.mod does not exist yet;
// after both writes ran, its project formats it, and format-edit must still run.
test("a file whose formatter a sibling call of the same message adds is still formatted (T276)", async (t) => {
  if (spawnSync("gofmt", ["-h"]).error) return t.skip("gofmt is not installed");
  const settings = join(SCRATCH, "t276-siblings-settings.toml");
  writeFileSync(settings, "schema = 1\n\n[sandbox]\nmode = \"off\"\n");
  const saved = process.env.JHON_SETTINGS;
  process.env.JHON_SETTINGS = settings;
  t.after(() => { if (saved === undefined) delete process.env.JHON_SETTINGS; else process.env.JHON_SETTINGS = saved; });
  const dir = repo("t276-siblings");
  const ctx: CallContext = { config: configOf(HOOK_BIN), cwd: dir, child: false, interactive: false };
  const mod = { path: join(dir, "go.mod"), content: "module example.com/x\n" };
  const src = { path: join(dir, "x.go"), content: "package x\nfunc  F( ) {}\n" };
  // Preflight, in order: both siblings are judged before either runs.
  for (const input of [mod, src]) {
    const verdict = await judge("write", input, ctx);
    assert.ok(verdict === null || !("block" in verdict), JSON.stringify(verdict));
  }
  // Both run, then their results arrive.
  writeFileSync(mod.path, mod.content);
  writeFileSync(src.path, src.content);
  await formatEdited(ctx.config, "write", mod, dir);
  const note = await formatEdited(ctx.config, "write", src, dir);
  assert.equal(readFileSync(src.path, "utf8"), "package x\n\nfunc F() {}\n", "gofmt ran on x.go once go.mod existed");
  assert.match(note ?? "", /jhon: gofmt reformatted x\.go; read it again before the next edit/);
});
