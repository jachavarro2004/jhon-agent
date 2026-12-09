/**
 * The shell suite never reads the machine owner's Jhon settings or state
 * (T147, L1209, L1213): isolated-env.ts, which every test file imports first,
 * puts JHON_SETTINGS on a scratch file that sets only sandbox.mode off (T128f)
 * and Jhon's state and caches on scratch directories, whatever the parent environment names.
 */
import "./support/isolated-env.ts";
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { ISOLATED_ROOT, ISOLATED_SETTINGS, SETTING_OVERRIDES } from "./support/isolated-env.ts";

const TEST_DIR = dirname(fileURLToPath(import.meta.url));
const SHELL = join(TEST_DIR, "..");
const BIN = process.env.JHON_TEST_BIN || join(SHELL, "..", "build", "jhon");
function missingIsolation(testDir: string, helper = join(testDir, "isolated-env.ts")): string[] {
	const missing: string[] = [];
	let count = 0;
	function walk(dir: string) {
		for (const entry of readdirSync(join(testDir, dir), { withFileTypes: true })) {
			const file = join(dir, entry.name);
			if (entry.isDirectory()) {
				if (entry.name !== "node_modules") walk(file);
			} else if (entry.name.endsWith(".test.ts")) {
				const path = join(testDir, file);
				if (!entry.isFile() && !(entry.isSymbolicLink() && statSync(path, { throwIfNoEntry: false })?.isFile())) continue;
				const modulePath = entry.isSymbolicLink() ? realpathSync(path) : path;
				const source = readFileSync(modulePath, "utf8");
				if (!source.trim()) continue; // A file emptied for deletion runs nothing.
				count++;
				const first = source.split("\n").find((line) => /^import\b/.test(line));
				const specifier = first?.match(/^\s*import\s*(["'])(\.{1,2}\/[^"']+)\1\s*;?\s*$/)?.[2];
				if (!specifier || resolve(dirname(modulePath), specifier) !== helper) missing.push(file);
			}
		}
	}
	walk("");
	assert.ok(count > 1, "no test files found");
	return missing.sort();
}

test("every test file imports isolated-env.ts before any other module", (t) => {
	const missing = missingIsolation(TEST_DIR, join(TEST_DIR, "support", "isolated-env.ts"));
	assert.deepEqual(missing, [], `first import must load isolated-env.ts in: ${missing.join(", ")}`);

	// Check the same scanner on inert files, without loading their contents as modules.
	const root = mkdtempSync(join(ISOLATED_ROOT, "discovery-"));
	t.after(() => rmSync(root, { recursive: true, force: true }));
	mkdirSync(join(root, "family", "node_modules", "package"), { recursive: true });
	const files = {
		"isolated-env.ts": "// setup\n",
		"one.test.ts": 'import "./isolated-env.ts";\n',
		"two.test.ts": 'import "./isolated-env.ts";\n',
		"family/ok.test.ts": '/* Example:\n  import "node:path";\n*/\r\nimport \'../isolated-env.ts\'\r\n',
		"family/missing.test.ts": "export {};\n",
		"family/wrong.test.ts": 'import "node:path";\nimport "../isolated-env.ts";\n',
		"family/empty.test.ts": " \n",
		"family/helper.ts": "export {};\n",
		"family/node_modules/package/vendor.test.ts": "export {};\n",
	};
	for (const [file, text] of Object.entries(files)) writeFileSync(join(root, file), text);
	symlinkSync("../one.test.ts", join(root, "family", "link.test.ts"), "file");
	symlinkSync("helper.ts", join(root, "family", "missing-link.test.ts"), "file");
	assert.deepEqual(missingIsolation(root), [join("family", "missing-link.test.ts"), join("family", "missing.test.ts"), join("family", "wrong.test.ts")]);
});

// T128f (L1352 F4): the default is on where the sandbox runs, so the file
// sets it off: a test meets the sandbox only where it asks for it.
test("a test process holds a settings file of its own with only sandbox.mode off, and Jhon state of its own, whatever its parent names", () => {
	assert.equal(process.env.JHON_SETTINGS, ISOLATED_SETTINGS);
	assert.equal(readFileSync(ISOLATED_SETTINGS, "utf8"), '[sandbox]\nmode = "off"\n');
	assert.equal(process.env.XDG_STATE_HOME, join(ISOLATED_ROOT, "state"));
	assert.equal(process.env.XDG_CACHE_HOME, join(ISOLATED_ROOT, "cache"));
	assert.equal(process.env.JHON_PROFILES, join(ISOLATED_ROOT, "profiles.json"));
	assert.equal(process.env.JHON_SANDBOX_PROJECT, undefined);
	for (const name of SETTING_OVERRIDES) assert.equal(process.env[name], undefined, name);
});

// L1209: with the owner's settings at sandbox.mode on, these two tests got
// "the sandbox was pinned by this call, after the session started".
test("with the parent's JHON_SETTINGS on a file holding sandbox.mode on, the extension's ask and grant tests pass", (t) => {
	if (!existsSync(BIN)) { t.skip(`needs the tree's jhon (JHON_TEST_BIN or build/jhon): ${BIN}`); return; }
	const scratch = mkdtempSync(join(tmpdir(), "jhon-shell-harness-"));
	t.after(() => rmSync(scratch, { recursive: true, force: true }));
	const owner = join(scratch, "settings.toml");
	writeFileSync(owner, '[sandbox]\nmode = "on"\n');
	// The file is what the owner's was: the binary reads sandbox.mode on from it.
	const listed = spawnSync(BIN, ["settings", "list", "--json"], { encoding: "utf8", env: { ...process.env, JHON_SETTINGS: owner } });
	assert.equal(listed.status, 0, listed.stderr);
	const mode = JSON.parse(listed.stdout).settings.find((s: { key: string }) => s.key === "sandbox.mode");
	assert.deepEqual([mode?.value, mode?.source], ["on", "file"]);

	const env: NodeJS.ProcessEnv = { ...process.env, JHON_SETTINGS: owner, JHON_TEST_BIN: BIN };
	delete env.NODE_TEST_CONTEXT; // a run of its own, not a child of this runner
	const run = spawnSync(process.execPath, [
		"--experimental-strip-types", "--test", "--test-reporter=tap", "--test-timeout=120000",
		"--test-name-pattern=^tool_call blocks a refusal, puts an ask to the owner",
		"--test-name-pattern=^the owner's yes is always on record",
		"test/extension.test.ts",
	], { cwd: SHELL, encoding: "utf8", env, timeout: 300_000 });
	const out = run.stdout + run.stderr;
	assert.doesNotMatch(out, /the sandbox was pinned by this call/);
	assert.match(out, /^# pass 2$/m, out);
	assert.match(out, /^# fail 0$/m, out);
	assert.equal(run.status, 0, out);
});
