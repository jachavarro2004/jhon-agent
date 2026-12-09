/**
 * /jhon:changes (T288 T5, S7): registered only in a git repository, named in
 * pi's command list, opening the changes view; and the owner's editor opened
 * at a line (lib/ui/panels/jhon-panel-editor.ts), which the view's enter uses.
 *
 *   cd shell && node --experimental-strip-types --test test/workflow/changes-command.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { spawnSync } from "node:child_process";
import { openInExternalEditor } from "../../lib/ui/panels/jhon-panel-editor.ts";
import { stripAnsi } from "../../lib/ui/primitives/index.ts";
import { prompt, session, shell } from "../support/shell-harness.ts";

const ESC = "\x1b";

test("the editor opens at the line it is given: +N for vi, nvim, nano and emacs, --goto file:N for code, as before without one", () => {
	const runs: string[] = [];
	const spawn = ((command: string, args: string[]) => { runs.push([command, ...args].join(" ")); return { status: 0 }; }) as unknown as typeof spawnSync;
	const host = { stop() {}, start() {}, requestRender() {} };
	for (const editor of ["nvim", "vim -u none", "nano", "emacs -nw", "code --wait", "hx"]) openInExternalEditor(host, "/r/a.ts", { EDITOR: editor }, spawn, undefined, 12);
	assert.deepEqual(runs, [
		'sh -c nvim "$@" nvim +12 /r/a.ts',
		'sh -c vim -u none "$@" vim -u none +12 /r/a.ts',
		'sh -c nano "$@" nano +12 /r/a.ts',
		'sh -c emacs -nw "$@" emacs -nw +12 /r/a.ts',
		'sh -c code --wait "$@" code --wait --goto /r/a.ts:12',
		'sh -c hx "$@" hx /r/a.ts:12',
	]);
	runs.length = 0;
	openInExternalEditor(host, "/r/a.ts", { EDITOR: "ed" }, spawn, undefined, 12);
	openInExternalEditor(host, "/r/a.ts", { EDITOR: "nvim" }, spawn);
	assert.deepEqual(runs, ['sh -c ed "$@" ed /r/a.ts', 'sh -c nvim "$@" nvim /r/a.ts'], "an editor it does not know, or no line: the file alone");
});

test("/jhon:changes is registered in a git repository, with its line in pi's command list, and opens the view; outside one it is not", async () => {
	const inRepo = shell();
	const command = inRepo.commands.get("jhon:changes");
	assert.ok(command, "registered in a repository");
	assert.match(command!.description ?? "", /changed files.*diff/i);
	const { ctx, ui } = session();
	prompt(inRepo, ctx, ui);
	void command!.handler("", ctx);
	await new Promise((resolve) => setImmediate(resolve));
	assert.ok(ui.view, "the view opens");
	assert.match(ui.view!.render(120).map(stripAnsi)[0]!, /Changes/);
	ui.view!.handleInput(ESC);
	const outside = shell({}, { resolveWorktree: () => undefined });
	assert.equal(outside.commands.has("jhon:changes"), false, "no repository: no command");
});
