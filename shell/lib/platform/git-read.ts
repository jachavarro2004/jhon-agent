/**
 * shell/lib/platform/git-read.ts — the one way the shell runs git on the host (T35,
 * T293 U3).
 *
 * pi runs outside the sandbox, and a sandboxed command can write the
 * repository's .git/config (and .git/info/attributes): a core.fsmonitor, a
 * hooks path, an external diff, a textconv or a filter driver planted there
 * would run its program on the host the next time the changes view, the side
 * column or a sub-agent's worktree reads the repository. So every git the
 * shell runs takes the keys Jhon's Go git takes (project.ReadGitCmd and
 * GitReadEnv, engine/internal/foundation/project/scope.go; T250), given through
 * GIT_CONFIG_COUNT after every configuration file, so they win:
 *
 *   - gitNeutral and every hook event of githooks(5) turned off;
 *   - for a command that may run a filter driver, each driver the
 *     configuration names emptied (read with `git config --name-only`, which
 *     runs no program);
 *   - for a diff, log or show, --no-ext-diff and --no-textconv;
 *   - for a status or a diff, --ignore-submodules=dirty, with
 *     diff.ignoreSubmodules=dirty, submodule.recurse=false and
 *     status.submoduleSummary=false (T293 B4): a submodule's own
 *     configuration, whose filter drivers are never read here, is never
 *     reached; a submodule dirty only in its work tree is not listed;
 *   - optional locks off (GIT_OPTIONAL_LOCKS=0 and --no-optional-locks: a
 *     status never takes .git/index.lock, and one killed by a timeout leaves
 *     none behind, L320), no pager (GIT_PAGER=cat), and no replace ref
 *     honoured (GIT_NO_REPLACE_OBJECTS=1).
 *
 * As in Go, the system's and the owner's global configuration are still read
 * (they lie where no sandboxed command may write): the owner's own choices,
 * as diff.mnemonicPrefix, stay, which is why the changes view names its a/
 * and b/ prefixes. An alias never stands for a command git has, and the shell
 * runs only those, so no alias needs a key.
 */
import { execFile, spawnSync, type SpawnSyncReturns } from "node:child_process";
import { resolve } from "node:path";

type Entry = readonly [key: string, value: string];

/** The keys that make git run a program, neutralised: the same list as gitNeutral in engine/internal/foundation/project/scope.go. */
export const GIT_NEUTRAL: readonly Entry[] = Object.freeze([
	["core.fsmonitor", "false"],
	["core.hooksPath", "/dev/null"],
	["core.pager", "cat"],
	["core.editor", "true"],
	["sequence.editor", "true"],
	["core.sshCommand", "ssh"],
	["core.askPass", ""],
	["protocol.ext.allow", "never"],
	["gc.auto", "0"],
	["gc.autoDetach", "false"],
	["maintenance.auto", "false"],
	// A submodule is a git of its own, whose filter drivers this module never
	// reads: a status or diff does not look into a submodule's work tree
	// (T293 B4), nor recurses into one, nor summarizes one.
	["diff.ignoreSubmodules", "dirty"],
	["submodule.recurse", "false"],
	["status.submoduleSummary", "false"],
] as const);

/**
 * The hook events of githooks(5) (git 2.56), as project.GitHookEvents: a hook
 * named in the configuration (hook.<name>.command, git 2.54) runs whatever
 * core.hooksPath says, so each event is turned off too.
 */
export const GIT_HOOK_EVENTS: readonly string[] = Object.freeze([
	"applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit", "prepare-commit-msg", "commit-msg", "post-commit",
	"pre-rebase", "post-checkout", "post-merge", "pre-push", "pre-receive", "update", "proc-receive", "post-receive", "post-update",
	"reference-transaction", "push-to-checkout", "pre-auto-gc", "post-rewrite", "sendemail-validate", "fsmonitor-watchman", "post-index-change",
]);

/** The git commands that may run a filter driver's clean, smudge or process program (project.filterCommands). */
export const FILTER_COMMANDS: readonly string[] = Object.freeze(["mv", "rm", "checkout-index", "read-tree", "worktree", "update-index", "status", "diff", "log", "show", "blame", "grep", "add", "checkout", "switch", "restore", "reset", "stash", "merge", "cherry-pick", "rebase", "commit", "archive", "apply", "am", "ls-files"]);

const NEUTRAL: readonly Entry[] = Object.freeze([...GIT_NEUTRAL, ...GIT_HOOK_EVENTS.map((e): Entry => [`hook.${e}.enabled`, "false"])]);

/**
 * env with entries given as GIT_CONFIG_KEY_<n>/GIT_CONFIG_VALUE_<n> after
 * env's own GIT_CONFIG_COUNT entries (none when the count is not a number),
 * and the count raised to cover them: project.WithGitConfig.
 */
export function withGitConfig(env: NodeJS.ProcessEnv, entries: readonly Entry[]): NodeJS.ProcessEnv {
	const count = Number.parseInt(env.GIT_CONFIG_COUNT ?? "", 10);
	const n = Number.isInteger(count) && count > 0 ? count : 0;
	const out: NodeJS.ProcessEnv = {};
	for (const [k, v] of Object.entries(env)) {
		if (k === "GIT_CONFIG_COUNT") continue;
		const i = /^GIT_CONFIG_(?:KEY|VALUE)_(\d+)$/.exec(k);
		if (i && Number(i[1]) >= n) continue;
		out[k] = v;
	}
	entries.forEach(([key, value], i) => { out[`GIT_CONFIG_KEY_${n + i}`] = key; out[`GIT_CONFIG_VALUE_${n + i}`] = value; });
	out.GIT_CONFIG_COUNT = String(n + entries.length);
	return out;
}

/**
 * The environment of a git the shell runs on the host: env with the neutral
 * keys, optional locks off, no pager and no replace ref, then extra (the
 * filter drivers gitCall empties). It names no folder, so a command that may
 * run a filter (a status, a diff, a worktree add) goes through gitCall.
 */
export function gitReadEnv(env: NodeJS.ProcessEnv = process.env, extra: readonly Entry[] = []): NodeJS.ProcessEnv {
	return withGitConfig({ ...env, GIT_OPTIONAL_LOCKS: "0", GIT_PAGER: "cat", GIT_NO_REPLACE_OBJECTS: "1" }, [...NEUTRAL, ...extra]);
}

/** The index of args' git command, past git's own options; -1 when there is none. */
function commandAt(args: readonly string[]): number {
	for (let i = 0; i < args.length; i++) {
		const a = args[i]!;
		if (a === "-C" || a === "-c" || a === "--git-dir" || a === "--work-tree" || a === "--namespace") { i++; continue; }
		if (!a.startsWith("-")) return i;
	}
	return -1;
}

/** The folder git reads its configuration in: the last -C of args, against cwd. */
function folderOf(args: readonly string[], cwd: string | undefined): string {
	let dir = resolve(cwd ?? process.cwd());
	const end = commandAt(args);
	for (let i = 0; i < (end < 0 ? args.length : end); i++) if (args[i] === "-C" && args[i + 1] !== undefined) dir = resolve(dir, args[++i]!);
	return dir;
}

/** The command line `git config` lists the filter drivers' programs with; it runs no program. */
const FILTER_QUERY = ["config", "--name-only", "-z", "--get-regexp", "^filter\\..*\\.(clean|smudge|process)$"];

/** The keys `git config --name-only -z` printed, each emptied. */
const emptied = (out: string): Entry[] => out.split("\0").map((k) => k.trim()).filter(Boolean).map((k): Entry => [k, ""]);

/** Whether args' command may run a filter driver; a `worktree list` only prints (the side column runs it on every read). */
const mayFilter = (args: readonly string[]): boolean => {
	const i = commandAt(args);
	return i >= 0 && FILTER_COMMANDS.includes(args[i]!) && !(args[i] === "worktree" && args[i + 1] === "list");
};

/** A git run's arguments and environment, given the filter drivers to empty. */
export interface GitCall { args: string[]; env: NodeJS.ProcessEnv }

/**
 * The neutral form of `git <args>` run in cwd: --no-optional-locks first; a
 * diff, log or show with --no-ext-diff --no-textconv after its name; and
 * gitReadEnv(env) with filters (the drivers to empty) after the neutral keys.
 */
export function neutralCall(args: readonly string[], env: NodeJS.ProcessEnv = process.env, filters: readonly Entry[] = []): GitCall {
	const out = [...args];
	const i = commandAt(out);
	// On the command line, so no submodule.<name>.ignore of the configuration stands for it (B4).
	if (i >= 0 && (out[i] === "status" || out[i] === "diff")) out.splice(i + 1, 0, "--ignore-submodules=dirty");
	if (i >= 0 && (out[i] === "diff" || out[i] === "log" || out[i] === "show")) out.splice(i + 1, 0, "--no-ext-diff", "--no-textconv");
	return { args: ["--no-optional-locks", ...out], env: gitReadEnv(env, filters) };
}

/**
 * The neutral form of `git <args>` run in cwd, its filter drivers read now
 * (synchronously, a `git config` that runs no program) when the command may
 * run one; none when they cannot be read.
 */
export function gitCall(args: readonly string[], cwd?: string, env: NodeJS.ProcessEnv = process.env): GitCall {
	if (!mayFilter(args)) return neutralCall(args, env);
	const r = spawnSync("git", ["-C", folderOf(args, cwd), ...FILTER_QUERY], { encoding: "utf8", env: gitReadEnv(env), timeout: 5_000 });
	return neutralCall(args, env, r.status === 0 ? emptied(r.stdout) : []);
}

/** gitCall without blocking: the filter drivers are read by a child of their own. */
export function gitCallAsync(args: readonly string[], cwd?: string, env: NodeJS.ProcessEnv = process.env): Promise<GitCall> {
	if (!mayFilter(args)) return Promise.resolve(neutralCall(args, env));
	return new Promise((done) => {
		execFile("git", ["-C", folderOf(args, cwd), ...FILTER_QUERY], { encoding: "utf8", env: gitReadEnv(env), timeout: 5_000 }, (error, stdout) => done(neutralCall(args, env, error ? [] : emptied(stdout))));
	});
}

/** Options of a synchronous neutral git run. */
export interface GitSyncOptions { cwd?: string; env?: NodeJS.ProcessEnv; timeout?: number; stdio?: ["ignore", "pipe", "pipe"]; windowsHide?: boolean }

/** `git <args>`, neutral (gitCall), synchronously; its spawnSync result. */
export function gitSync(args: readonly string[], options: GitSyncOptions = {}): SpawnSyncReturns<string> {
	const { env, ...rest } = options;
	const call = gitCall(args, options.cwd, env ?? process.env);
	return spawnSync("git", call.args, { ...rest, encoding: "utf8", env: call.env });
}
