/**
 * The status bar's sandbox segment (T174-S3, design/shell-tui 01): the
 * session pins sandbox.mode once at its start (lib/guards/sandbox.ts) and says so on
 * pi.events (SANDBOX_EVENT) with what the pin means for the commands (T174-S4,
 * L1489): `sandbox on`, `sandbox off`, or `sandbox not running · <why>` when
 * the mode is on but the commands are refused (an unread pin included).
 * The bars' own rows are test/ui/ui-bars.test.ts's.
 *
 *   cd shell && node --experimental-strip-types --test test/ui/ui-shell-chrome.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test, { type TestContext } from "node:test";
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { wireSandbox } from "../../lib/guards/sandbox.ts";
import { SANDBOX_EVENT } from "../../lib/platform/events.ts";

type Handler = (event: unknown, ctx: unknown) => unknown;

/** A jhon that answers `sandbox status --json` with `answer`, or fails when it is undefined. */
function fakeJhon(t: TestContext, answer: object | undefined): string {
	const dir = mkdtempSync(join(tmpdir(), "jhon-chrome-sbx-"));
	t.after(() => rmSync(dir, { recursive: true, force: true }));
	const bin = join(dir, "jhon");
	writeFileSync(bin, answer
		? `#!/bin/sh\nprintf '%s\\n' '${JSON.stringify(answer)}'\n`
		: "#!/bin/sh\necho 'jhon sandbox: settings.toml is not readable' >&2\nexit 1\n");
	chmodSync(bin, 0o755);
	return bin;
}

/** The pin's events at one session start. */
async function said(jhon: string | undefined): Promise<unknown[]> {
	const handlers: Handler[] = [];
	const events: unknown[] = [];
	const pi = {
		on: (name: string, handler: Handler) => { if (name === "session_start") handlers.push(handler); },
		registerTool: () => {},
		events: { emit: (name: string, payload: unknown) => { if (name === SANDBOX_EVENT) events.push(payload); } },
	};
	wireSandbox(pi, { jhon, env: {} });
	for (const handler of handlers) await handler({}, { cwd: tmpdir() });
	return events;
}

test("the session's sandbox pin reaches the status bar: on, off, or not running and why, never `on` for refused commands", async (t) => {
	const status = (mode: "on" | "off", project = "/p") => ({ mode, can_run: true, reason: "", fix: "", project });
	assert.equal(SANDBOX_EVENT, "jhon-shell:sandbox");
	assert.deepEqual(await said(fakeJhon(t, status("on"))), [{ mode: "on", state: "on" }]);
	assert.deepEqual(await said(fakeJhon(t, status("off"))), [{ mode: "off", state: "off" }]);
	// T273: in no repository the commands run in the sandbox with no project.
	assert.deepEqual(await said(fakeJhon(t, status("on", ""))), [{ mode: "on", state: "on" }], "mode on in no repository: the commands run with no project");
	assert.deepEqual(await said(fakeJhon(t, undefined)), [{ mode: undefined, state: "not running", why: "no status answer" }], "unread: every command is refused");
	assert.deepEqual(await said(undefined), [{ mode: "off", state: "off" }], "no jhon to ask: the sandbox is off");
});
