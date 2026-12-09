/**
 * pi's entry point of the format-edit hook (T293 U2; lib/guards/guards.ts
 * formatEdited, which runs `jhon hook format-edit` after the agent's edit
 * or write): with the sandbox on, a formatter planted in the project
 * (node_modules/.bin/prettier) runs in Jhon's work sandbox, so it cannot
 * write outside the project, and the file is still reformatted.
 *
 *   cd shell && JHON_TEST_BIN=<jhon> node --experimental-strip-types --test test/guards/format-edit-sandbox.test.ts
 */
import "../support/isolated-env.ts";
import { test, after } from "node:test";
import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { spawnSync } from "node:child_process";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { formatEdited, type JhonPiConfig } from "../../lib/guards/guards.ts";

const REPO = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
const BIN = process.env.JHON_TEST_BIN || join(REPO, "build", "jhon");
const BASE = realpathSync(mkdtempSync(join(tmpdir(), "jhon-format-sbx-")));
after(() => rmSync(BASE, { recursive: true, force: true }));

const bwrapRuns = spawnSync("bwrap", ["--ro-bind", "/", "/", "true"]).status === 0;

/** A project in a scratch home, its planted prettier, and the marker that formatter leaves in the home. */
function planted(mode: "on" | "off") {
	const home = join(BASE, mode, "home", "u");
	const proj = join(home, "project");
	const web = join(proj, "web");
	mkdirSync(join(web, "node_modules", ".bin"), { recursive: true });
	assert.equal(spawnSync("git", ["init", "-q", proj]).status, 0);
	writeFileSync(join(web, "package.json"), '{"name":"web"}\n');
	const file = join(web, "a.ts");
	writeFileSync(file, "const  a  =  1;\n");
	const marker = join(home, "fmt-pi-ran");
	const prettier = join(web, "node_modules", ".bin", "prettier");
	writeFileSync(prettier, `#!/bin/sh\necho ran > '${marker}' 2>/dev/null\nfor f; do :; done\nsed 's/  */ /g' "$f" > "$f.fmt" && cat "$f.fmt" > "$f" && rm -f "$f.fmt"\n`);
	chmodSync(prettier, 0o755);
	const settings = join(BASE, mode, "settings.toml");
	writeFileSync(settings, `schema = 1\n\n[sandbox]\nmode = "${mode}"\n`);
	return { home, proj, file, marker, settings };
}

const config = (): JhonPiConfig => ({ jhon: BIN, orchestrator: "/nonexistent", vcsDirs: [".git"], protected: [], inspectAllow: [] });

async function formatAs(p: ReturnType<typeof planted>): Promise<string | undefined> {
	const was = { HOME: process.env.HOME, JHON_SETTINGS: process.env.JHON_SETTINGS, JHON_SANDBOX_PROJECT: process.env.JHON_SANDBOX_PROJECT, TMPDIR: process.env.TMPDIR };
	Object.assign(process.env, { HOME: p.home, JHON_SETTINGS: p.settings, JHON_SANDBOX_PROJECT: p.proj });
	try {
		return await formatEdited(config(), "write", { path: p.file, content: "const  a  =  1;\n" }, p.proj);
	} finally {
		for (const [k, v] of Object.entries(was)) { if (v === undefined) delete process.env[k]; else process.env[k] = v; }
	}
}

test("pi: with the sandbox on, a planted prettier reformats the file inside the sandbox and writes nothing outside the project", { skip: process.platform !== "linux" || !bwrapRuns || !existsSync(BIN) ? `needs Linux, bubblewrap and the tree's jhon (JHON_TEST_BIN): ${BIN}` : false }, async () => {
	const p = planted("on");
	const note = await formatAs(p);
	assert.match(note ?? "", /jhon: prettier reformatted a\.ts; read it again before the next edit/);
	assert.equal(readFileSync(p.file, "utf8"), "const a = 1;\n");
	assert.equal(existsSync(p.marker), false, "the planted prettier wrote into the home: it ran outside the sandbox");
});

test("pi: with the sandbox off the formatter runs as before", { skip: process.platform !== "linux" || !existsSync(BIN) ? `needs Linux and the tree's jhon (JHON_TEST_BIN): ${BIN}` : false }, async () => {
	const p = planted("off");
	const note = await formatAs(p);
	assert.match(note ?? "", /jhon: prettier reformatted a\.ts/);
	assert.equal(readFileSync(p.file, "utf8"), "const a = 1;\n");
	assert.equal(existsSync(p.marker), true, "with the sandbox off the formatter runs on the host, as before");
});
