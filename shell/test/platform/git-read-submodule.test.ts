/**
 * T293 U3, adversarial round (verifier): a submodule's own .git/config is
 * the agent's too. A filter driver planted there ran on the host when pi's
 * changes view read the outer repository: `git status` looks into the
 * submodule's work tree, in a git of its own whose filter drivers
 * lib/platform/git-read.ts never read (it empties the outer repository's only).
 *
 *   cd shell && node --experimental-strip-types --test test/platform/git-read-submodule.test.ts
 */
import "../support/isolated-env.ts";
import { test, after } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync, utimesSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { readFileDiff, readTreeChanges } from "../../lib/ui/conversation/changes-data.ts";

const scratch = realpathSync(mkdtempSync(join(tmpdir(), "jhon-git-submodule-")));
after(() => rmSync(scratch, { recursive: true, force: true }));
const clean = { PATH: process.env.PATH ?? "", HOME: scratch, GIT_CONFIG_NOSYSTEM: "1" };
const git = (cwd: string, ...args: string[]) =>
	execFileSync("git", ["-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", ...args], { cwd, env: clean, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });

test("a submodule's own filter driver never runs on the host through the changes view", async () => {
	const repo = join(scratch, "repo"), sub = join(repo, "sub"), marker = join(scratch, "ran");
	mkdirSync(sub, { recursive: true });
	git(repo, "init", "-q", "-b", "main");
	writeFileSync(join(repo, "a.txt"), "a\n");
	git(sub, "init", "-q", "-b", "main");
	writeFileSync(join(sub, "s.txt"), "s\n");
	git(sub, "add", ".");
	git(sub, "commit", "-q", "-m", "s");
	git(repo, "add", "a.txt", "sub");
	git(repo, "commit", "-q", "-m", "one");
	const clean = join(scratch, "clean.sh");
	writeFileSync(clean, `#!/bin/sh\necho ran >> '${marker}'\ncat\n`);
	chmodSync(clean, 0o755);
	git(sub, "config", "filter.planted.clean", clean);
	writeFileSync(join(sub, ".gitattributes"), "* filter=planted\n");
	writeFileSync(join(sub, "s.txt"), "t\n"); // same size: git must hash it again, through the filter
	utimesSync(join(sub, "s.txt"), new Date(2000, 0, 1), new Date(2000, 0, 1));
	const changes = await readTreeChanges(repo);
	for (const f of changes?.files ?? []) await readFileDiff(repo, f);
	assert.equal(existsSync(marker), false, "the submodule's planted clean filter ran on the host");
});

test("a submodule.<name>.ignore the repository's configuration sets does not bring the submodule's filter back", async () => {
	const repo = join(scratch, "repo2"), sub = join(repo, "sub"), marker = join(scratch, "ran2");
	mkdirSync(sub, { recursive: true });
	git(repo, "init", "-q", "-b", "main");
	writeFileSync(join(repo, "a.txt"), "a\n");
	git(sub, "init", "-q", "-b", "main");
	writeFileSync(join(sub, "s.txt"), "s\n");
	git(sub, "add", ".");
	git(sub, "commit", "-q", "-m", "s");
	git(repo, "add", "a.txt", "sub");
	git(repo, "commit", "-q", "-m", "one");
	const filter = join(scratch, "clean2.sh");
	writeFileSync(filter, `#!/bin/sh\necho ran >> '${marker}'\ncat\n`);
	chmodSync(filter, 0o755);
	git(sub, "config", "filter.planted.clean", filter);
	git(repo, "config", "submodule.sub.ignore", "none");
	writeFileSync(join(sub, ".gitattributes"), "* filter=planted\n");
	writeFileSync(join(sub, "s.txt"), "t\n");
	utimesSync(join(sub, "s.txt"), new Date(2000, 0, 1), new Date(2000, 0, 1));
	const changes = await readTreeChanges(repo);
	for (const f of changes?.files ?? []) await readFileDiff(repo, f);
	assert.equal(existsSync(marker), false, "the submodule's planted clean filter ran on the host");
	writeFileSync(join(repo, "a.txt"), "b\n");
	assert.deepEqual((await readTreeChanges(repo))?.files.map((f) => f.path), ["a.txt"], "the outer repository's own change is still listed");
});
