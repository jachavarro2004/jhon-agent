/**
 * Every git the shell runs on the host runs with Jhon's neutral keys (T293
 * U3; lib/platform/git-read.ts, the same set as project.ReadGitCmd in Go): a
 * sandboxed script can write the project's .git/config, so a core.fsmonitor,
 * a hooks path, an external diff, a textconv or a filter driver planted there
 * would run a program outside the sandbox the next time pi reads the
 * repository (the changes view, the side column, a sub-agent's worktree).
 *
 *   cd shell && node --experimental-strip-types --test test/platform/git-read-neutral.test.ts
 */
import "../support/isolated-env.ts";
import { test, after } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { appendFileSync, chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { readFileDiff, readTreeChanges } from "../../lib/ui/conversation/changes-data.ts";
import { loadChanges, loadDiff } from "../../lib/ui/panels/changes-view.ts";
import { folderlessRecordDir, lddInWorktrees, lddLanes, lddWatchTargets } from "../../lib/ui/conversation/ldd-status.ts";
import { projectRoot } from "../../lib/platform/memory.ts";
import { codegraphIndexRoot, codegraphRoot } from "../../lib/platform/codegraph.ts";
import { resolveSessionWorktreeWithGit, resolveWorktreeHeadWithGit } from "../../lib/ui/session-worktree-registry.ts";
import { createWorktree, sameRepoWorktree } from "../../lib/workflow/worktree.ts";
import { gitReadEnv } from "../../lib/platform/git-read.ts";

const scratch = realpathSync(mkdtempSync(join(tmpdir(), "jhon-git-neutral-")));
after(() => rmSync(scratch, { recursive: true, force: true }));

const realGit = execFileSync("sh", ["-c", "command -v git"], { encoding: "utf8" }).trim();
const marks = join(scratch, "marks");
const clean = { PATH: process.env.PATH ?? "", HOME: scratch, GIT_CONFIG_NOSYSTEM: "1" };
const setup = (cwd: string, ...args: string[]) =>
	execFileSync(realGit, ["-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", ...args], { cwd, env: clean, encoding: "utf8" });

/** A program that notes its name in marks when it runs; body follows. */
function planted(name: string, body: string): string {
	const file = join(scratch, "planted", name);
	mkdirSync(join(scratch, "planted"), { recursive: true });
	writeFileSync(file, `#!/bin/sh\necho ${name} >> '${marks}'\n${body}\n`);
	chmodSync(file, 0o755);
	return file;
}

/** A repository whose .git/config, written after its first commit, names a planted program for every key that runs one. */
function plantedRepo(name: string): string {
	const repo = join(scratch, name);
	mkdirSync(repo);
	setup(repo, "init", "-q", "-b", "main");
	writeFileSync(join(repo, "a.txt"), "one\ntwo\n");
	writeFileSync(join(repo, "b.txt"), "kept\n");
	setup(repo, "add", ".");
	setup(repo, "commit", "-q", "-m", "base");
	const hooks = join(scratch, `${name}-hooks`);
	mkdirSync(hooks);
	for (const hook of ["post-checkout", "reference-transaction", "post-index-change"]) {
		writeFileSync(join(hooks, hook), `#!/bin/sh\necho ${hook} >> '${marks}'\n`);
		chmodSync(join(hooks, hook), 0o755);
	}
	appendFileSync(join(repo, ".git", "config"), [
		"[core]",
		`\tfsmonitor = ${planted("fsmonitor", "exit 1")}`,
		`\thooksPath = ${hooks}`,
		`\tpager = ${planted("pager", "cat")}`,
		"[diff]",
		`\texternal = ${planted("external-diff", "echo PLANTED")}`,
		"\tmnemonicPrefix = true",
		'[diff "planted"]',
		`\ttextconv = ${planted("textconv", "echo PLANTED")}`,
		`\tcommand = ${planted("diff-driver", "echo PLANTED")}`,
		'[filter "planted"]',
		`\tclean = ${planted("clean", "cat")}`,
		`\tsmudge = ${planted("smudge", "cat")}`,
		"",
	].join("\n"));
	writeFileSync(join(repo, ".git", "info", "attributes"), "*.txt diff=planted filter=planted\n");
	writeFileSync(join(repo, "a.txt"), "one\nTWO\nthree\n");
	writeFileSync(join(repo, "new.txt"), "fresh\n");
	return repo;
}

const ran = () => (existsSync(marks) ? readFileSync(marks, "utf8").trim().split("\n").sort() : []);

test("the changes view reads a planted repository without running any of its programs, and shows the same changes", async () => {
	rmSync(marks, { force: true });
	const repo = plantedRepo("view");
	const tree = await readTreeChanges(repo);
	assert.ok(tree);
	assert.deepEqual(tree.files.map((f) => [f.state, f.path, f.added, f.removed]), [["M", "a.txt", 2, 1], ["?", "new.txt", 1, 0]]);
	const modified = await readFileDiff(repo, tree.files[0]!);
	await readFileDiff(repo, tree.files[1]!);
	const view = await loadChanges([repo]);
	const opened = await loadDiff(repo, tree.files[0]!);
	const added = await loadDiff(repo, tree.files[1]!);
	assert.deepEqual(ran(), [], "no planted program ran");
	assert.deepEqual(view.trees[0]!.files.map((f) => `${f.state} ${f.path}`), ["M a.txt", "? new.txt"]);
	for (const diff of [modified, view.diffs.get(`${repo}\0a.txt`) ?? "", opened.text]) {
		assert.match(diff, /^--- a\/a\.txt$/m, "the explicit a/ prefix stays under diff.mnemonicPrefix");
		assert.match(diff, /^\+\+\+ b\/a\.txt$/m);
		assert.match(diff, /^-two$/m);
		assert.match(diff, /^\+TWO$/m);
		assert.match(diff, /^\+three$/m);
		assert.doesNotMatch(diff, /PLANTED/, "the file's own text, not a textconv's or an external diff's");
	}
	assert.equal(added.text, "@@ -0,0 +1,1 @@\n+fresh\n");
});

test("the side column's, the memory's, codegraph's and the worktree registry's reads run none of a planted repository's programs", async () => {
	rmSync(marks, { force: true });
	const repo = plantedRepo("column");
	assert.equal(folderlessRecordDir(repo, "c"), join(repo, ".git", "jhon", "changes", "c"));
	await lddInWorktrees(repo, [], async () => undefined);
	await lddLanes(repo, undefined, async () => undefined);
	assert.ok(lddWatchTargets(repo, undefined).length > 0);
	assert.equal(projectRoot(repo), repo);
	assert.equal(codegraphRoot(repo), repo);
	assert.equal(codegraphIndexRoot(repo), undefined);
	assert.equal(resolveSessionWorktreeWithGit(repo, repo)?.root, repo);
	assert.match(resolveWorktreeHeadWithGit(repo) ?? "", /^[0-9a-f]{40}$/);
	assert.deepEqual(ran(), [], "no planted program ran");
});

test("a sub-agent's worktree of a planted repository runs neither its hooks nor its filters, and holds the committed files", () => {
	rmSync(marks, { force: true });
	const repo = plantedRepo("tree");
	const w = createWorktree(repo, "worker", 2_000_000);
	assert.equal(sameRepoWorktree(repo, w.dir), w.dir);
	assert.deepEqual(ran(), [], "no planted program ran");
	assert.equal(readFileSync(join(w.dir, "a.txt"), "utf8"), "one\ntwo\n");
	assert.equal(readFileSync(join(w.dir, "b.txt"), "utf8"), "kept\n");
});

/** Runs fn with a `git` first on PATH that logs each run's arguments and its GIT_* variables; returns one entry per run. */
async function logged(fn: () => unknown): Promise<Array<{ args: string; env: Map<string, string>; config: Map<string, string> }>> {
	const bin = mkdtempSync(join(scratch, "bin-"));
	const log = join(bin, "git.log");
	writeFileSync(join(bin, "git"), `#!/bin/sh\n{ printf 'ARGS %s\\n' "$*"; env | grep '^GIT_' ; echo END; } >> '${log}'\nexec '${realGit}' "$@"\n`);
	chmodSync(join(bin, "git"), 0o755);
	const path = process.env.PATH;
	process.env.PATH = `${bin}:${path}`;
	try { await fn(); } finally { process.env.PATH = path; }
	const runs = [];
	for (const block of (existsSync(log) ? readFileSync(log, "utf8") : "").split("END\n").filter((b) => b.trim())) {
		const lines = block.trim().split("\n");
		const env = new Map(lines.slice(1).map((l) => [l.slice(0, l.indexOf("=")), l.slice(l.indexOf("=") + 1)] as [string, string]));
		const config = new Map<string, string>();
		for (let i = 0; i < Number(env.get("GIT_CONFIG_COUNT") ?? 0); i++) config.set(env.get(`GIT_CONFIG_KEY_${i}`)!, env.get(`GIT_CONFIG_VALUE_${i}`) ?? "");
		runs.push({ args: lines[0]!.slice(5), env, config });
	}
	return runs;
}

test("every git the shell's helpers run carries the neutral keys; a status, a diff and a worktree add empty the repository's filters too", async () => {
	const repo = plantedRepo("logged");
	const runs = await logged(async () => {
		const tree = await readTreeChanges(repo);
		for (const file of tree?.files ?? []) await readFileDiff(repo, file);
		await loadChanges([repo]);
		folderlessRecordDir(repo, "c");
		await lddInWorktrees(repo, [], async () => undefined);
		await lddLanes(repo, undefined, async () => undefined);
		lddWatchTargets(repo, undefined);
		projectRoot(repo);
		codegraphIndexRoot(repo);
		resolveSessionWorktreeWithGit(repo, repo);
		resolveWorktreeHeadWithGit(repo);
		const w = createWorktree(repo, "worker", 3_000_000);
		sameRepoWorktree(repo, w.dir);
	});
	const commands = runs.filter((r) => !/(^| )config /.test(r.args));
	for (const sub of ["status", "diff", "rev-parse", "worktree list", "worktree add"]) assert.ok(commands.some((r) => r.args.includes(sub)), `a ${sub} ran: ${commands.map((r) => r.args).join(" | ")}`);
	for (const r of commands) {
		const why = `git ${r.args}`;
		assert.equal(r.env.get("GIT_OPTIONAL_LOCKS"), "0", why);
		assert.equal(r.env.get("GIT_NO_REPLACE_OBJECTS"), "1", why);
		assert.equal(r.env.get("GIT_PAGER"), "cat", why);
		assert.match(r.args, /(^| )--no-optional-locks( |$)/, why);
		for (const [key, value] of [["core.fsmonitor", "false"], ["core.hooksPath", "/dev/null"], ["core.pager", "cat"], ["core.editor", "true"], ["core.sshCommand", "ssh"], ["protocol.ext.allow", "never"], ["gc.auto", "0"], ["hook.post-checkout.enabled", "false"], ["hook.reference-transaction.enabled", "false"]]) {
			assert.equal(r.config.get(key), value, `${why}: ${key}`);
		}
		if (/(^| )(status|diff|worktree add)( |$)/.test(r.args)) {
			assert.equal(r.config.get("filter.planted.clean"), "", `${why}: the filter emptied`);
			assert.equal(r.config.get("filter.planted.smudge"), "", `${why}: the filter emptied`);
		}
		if (/(^| )diff( |$)/.test(r.args)) assert.match(r.args, / diff --no-ext-diff --no-textconv /, why);
	}
});

test("gitReadEnv, the environment the extension's own reads take, holds the neutral keys after the caller's own", () => {
	const env = gitReadEnv({ PATH: "/bin", GIT_CONFIG_COUNT: "1", GIT_CONFIG_KEY_0: "user.name", GIT_CONFIG_VALUE_0: "owner" });
	assert.equal(env.GIT_OPTIONAL_LOCKS, "0");
	assert.equal(env.GIT_CONFIG_KEY_0, "user.name", "the caller's own entry stays first");
	assert.equal(env.GIT_CONFIG_VALUE_0, "owner");
	assert.equal(env.GIT_CONFIG_KEY_1, "core.fsmonitor");
	assert.equal(env.GIT_CONFIG_VALUE_1, "false");
	assert.ok(Number(env.GIT_CONFIG_COUNT) > 20);
	assert.equal(env.PATH, "/bin");
});
