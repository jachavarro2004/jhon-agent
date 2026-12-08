/**
 * shell/lib/guards/sandbox.ts — the OS sandbox around the commands the model chooses
 * (T128b, L894).
 *
 * At session start the shell asks `jhon sandbox status --json` once, in the
 * session's folder, and keeps the answer for the session: `sandbox.mode` as
 * the engine reads it for Claude Code's wrap too (sandbox.Mode, T128f: on by
 * default on Linux where the sandbox can run, off by default elsewhere and
 * on Linux with no usable bubblewrap or user namespaces off, the owner's
 * value on every system), whether the sandbox can run here, the reason and the fix when it cannot,
 * and the project (the folder that holds `.git`). With the mode on, `bash`,
 * `bash_background` and `monitor` run their command as
 *
 *   jhon sandbox run --project <pinned> --profile <profile> -- <shell> -c <command>
 *
 * where the profile is what `jhon sandbox profile -- <command>` names for the
 * command (T128g, L1303 G1): `unsandboxed` for a line whose programs are all
 * git with a network subcommand or gh with a listed subcommand, which `jhon
 * sandbox run` then runs with no sandbox (git over SSH and gh cannot run in
 * one, L1220, L1302); `work` for any other line, and whenever the engine
 * gives no other answer. Claude Code's wrap takes the same answer from the
 * same engine function (sandbox.ProfileFor). Either way `jhon sandbox run`
 * ends a failure on a read-only path with the stop note on stderr, which is
 * the tool result's end, and records a jhon.sandbox event (G3, G4).
 * `inspect`, which runs the read-only line the inspect guard judged (T271),
 * runs
 *
 *   jhon sandbox run --project <pinned> --profile work -- env -u BASH_ENV -u ENV bash --noprofile --norc -c <line>
 *
 * (lib/guards/guards.ts inspectArgv). The line is one argument of that argv: no
 * shell reads it before the bash inside the sandbox. With the mode on where the sandbox cannot run, or with
 * no answer to pin, the call is refused and nothing runs; a probe that timed
 * out (`timed_out`) is no verdict, and the command is wrapped as usual. With the mode off
 * nothing here touches a command: `bash` stays pi's built-in tool.
 *
 * The guards judge the original command first (extensions/jhon.ts); this
 * wraps only what they let through. The owner's `!` commands and the owner's
 * own jobs are theirs and run as before.
 *
 * One pin per session (L894; L925, E5): a session that pinned a project
 * exports it as JHON_SANDBOX_PROJECT, the variable `jhon start` sets, so
 * the guards it calls and the children it starts read the same folder. A
 * sub-agent is a child pi that loads this extension in a folder the model
 * may choose (the `subagent` tool's `cwd`, a worktree of the session's
 * repository): it asks the status for its parent's project (`--project`),
 * never for its own folder's, and is refused where that project is gone.
 * A session start that does not end with a pin (no answer, the mode off, a
 * sandbox that cannot run, no project) takes the variable out of the
 * environment, so no child inherits an earlier session's project (L941, G1).
 *
 * A session in no git repository (the status names project "") runs its
 * commands in the sandbox with no project (T273): `jhon sandbox run
 * --no-project --profile work`, the machine read-only as always, the
 * credentials hidden, and only the scratch roots, the caches and
 * sandbox.allow_write writable; it reads, and a write elsewhere stops with
 * the sandbox's note. It pins no project for its children.
 *
 * The pin holds for the whole session (T258): changing `sandbox.mode` takes
 * effect in a session opened after the change. A refusal from a pin a
 * session start made with the mode on says so: before it is given, and never
 * for a command that may run, the status is asked again, and the refusal
 * names the pin and, when the mode, the sandbox's ability to run or the
 * project now differ where it matters, what a new session would pick up and
 * to ask the owner for one. Refusals that come together share that read, and
 * reuse it for SANDBOX_READ_REUSE_MS. It changes only the words, never the
 * verdict; where it gives no answer the refusal reads as before. A session
 * start in no git repository with the mode on tells the owner once that
 * every command will be refused, and the two ways out.
 */
import { spawn } from "node:child_process";
import { constants as osConstants } from "node:os";
import { accessSync } from "node:fs";
import { delimiter, join } from "node:path";
import { createBashToolDefinition, createLocalBashOperations, getAgentDir, getShellConfig, SettingsManager, type BashOperations, type BashSpawnContext } from "@earendil-works/pi-coding-agent";
import { HOOK_TIMEOUT_MS, runAsync, takeAlsoWrite, type Started } from "./guards.ts";
import { BASH_BACKGROUND_TOOL, MONITOR_TOOL } from "../agents/background-tasks.ts";
import { SANDBOX_EVENT } from "../platform/events.ts";

/** `jhon sandbox status --json`, as the session keeps it; `unread` when it gave no answer. */
export type SandboxPin =
	| { mode: "on" | "off"; canRun: boolean; reason: string; fix: string; project: string | undefined; timedOut?: true }
	| { unread: string };

/** What the pinned answer means for one command: run it as before, run it in the sandbox, or refuse it. */
export type SandboxVerdict = { run: "plain" } | { run: "sandbox"; project: string } | { refuse: string };

/** The tools whose command the model chooses and a shell runs. */
export const SANDBOXED_TOOLS: readonly string[] = ["bash", BASH_BACKGROUND_TOOL, MONITOR_TOOL];

/** T258: how long a refusal's second read of the status serves the refusals after it, in ms. */
export const SANDBOX_READ_REUSE_MS = 5_000;

/** The variable that carries a session's pinned project to its guards and its children (`jhon start` sets it; engine: sandbox.ProjectEnv). */
export const SANDBOX_PROJECT_ENV = "JHON_SANDBOX_PROJECT";

/**
 * Ask `jhon sandbox status --json` in `cwd`: the folder `jhon sandbox run`
 * would take as the project from there, or, with `project`, that folder as
 * the pinned one (a child asking for its parent's).
 */
export async function readSandboxStatus(config: { jhon: string }, cwd: string, timeoutMs = HOOK_TIMEOUT_MS, project?: string): Promise<SandboxPin> {
	const r = await runAsync(config.jhon, ["sandbox", "status", "--json", ...(project ? ["--project", project] : [])], { cwd, timeoutMs });
	if (r.timedOut) return { unread: `no answer in ${timeoutMs / 1000}s` };
	if (r.status !== 0) return { unread: (r.stderr ?? "").trim().split("\n")[0] || (r.error ? r.error.message : `exit ${r.status}`) };
	let s: any;
	try { s = JSON.parse(r.stdout); } catch { return { unread: "its output is not JSON" }; }
	if ((s?.mode !== "on" && s?.mode !== "off") || typeof s.can_run !== "boolean") return { unread: "its output carries no mode or can_run" };
	const line = (v: unknown) => (typeof v === "string" ? v : "");
	return { mode: s.mode, canRun: s.can_run, reason: line(s.reason), fix: line(s.fix), project: typeof s.project === "string" ? s.project : undefined, ...(s.timed_out === true ? { timedOut: true as const } : {}) };
}

/** What the status bar says of the sandbox (L1489): on, off, or not running and why, in a few words. */
export type SandboxShown = { state: "on" | "off" } | { state: "not running"; why: string };

/** The longest why the status bar gets. */
const WHY_CELLS = 36;

/** The engine's reason in a few words: its asides and what follows a `;` dropped, `the sandbox` said by the bar already. */
function fewWords(reason: string): string {
	const words = reason.replace(/\s*\([^)]*\)/g, "").split(/[;,]/)[0]!.replace(/\s+/g, " ").trim().replace(/^the sandbox /i, "");
	return [...words].length > WHY_CELLS ? `${[...words].slice(0, WHY_CELLS - 1).join("").trimEnd()}…` : words;
}

/**
 * The state a pin means for the commands, as sandboxVerdict decides it: `on`
 * when they run in the sandbox (a probe that timed out included: they are
 * wrapped as usual), `off` when they run plain, and `not running` when they
 * are refused, with why.
 */
export function sandboxShown(pin: SandboxPin): SandboxShown {
	if ("unread" in pin) return { state: "not running", why: "no status answer" };
	if (pin.mode === "off") return { state: "off" };
	if (!pin.canRun && !pin.timedOut) return { state: "not running", why: fewWords(pin.reason) || "cannot run here" };
	if (pin.project === undefined) return { state: "not running", why: "no project" };
	return { state: "on" };
}

type ReadPin = Exclude<SandboxPin, { unread: string }>;

/** Why a pin with the mode on refuses: the line as it reads with no second read, the reason as of the session's start, and its own fix. */
type Refused = { line: string; then: string; fix: string };

/** Why a pin with the mode on refuses a command; undefined when the command may run. */
function modeOnRefused(pin: ReadPin): Refused | undefined {
	// A probe that timed out is no verdict (T128f slice 8c, L1382, L1383): the
	// command runs through `jhon sandbox run` as usual, which fails with
	// bubblewrap's own message if it cannot start.
	if (!pin.canRun && !pin.timedOut) {
		const reason = pin.reason || "no reason given", fix = pin.fix || "run `jhon doctor`";
		return { line: `jhon: sandbox.mode is on and the sandbox cannot run here: ${reason}; the command is refused, never run unsandboxed in silence. Fix: ${fix}`, then: `the sandbox could not run here: ${reason}`, fix };
	}
	if (pin.project === undefined) {
		const fix = "run `jhon sync`";
		return { line: `jhon: sandbox.mode is on and \`jhon sandbox status --json\` names no project to pin, so the command is refused, never run unpinned. Fix: ${fix}`, then: "`jhon sandbox status --json` named no project to pin", fix };
	}
	return undefined;
}

export function sandboxVerdict(pin: SandboxPin): SandboxVerdict {
	if ("unread" in pin) {
		return { refuse: `jhon: \`jhon sandbox status --json\` gave no answer (${pin.unread}), so whether this command runs in the sandbox is unknown; the command is refused, never run unsandboxed in silence; run \`jhon doctor\`` };
	}
	if (pin.mode === "off") return { run: "plain" };
	const refused = modeOnRefused(pin);
	if (refused) return { refuse: refused.line };
	return { run: "sandbox", project: pin.project! };
}

/** A sentence's end: no trailing full stop or space, so one can be added. */
const unstopped = (s: string) => s.replace(/[.\s]+$/, "");

/**
 * What `now` (the status read again) would give a new session that the pin
 * `pin` refused for: the mode off; a sandbox that can run, where the pin's
 * could not; a project to pin, where the pin had none. Undefined when no
 * such change would.
 */
function pickedUpNow(pin: ReadPin, now: ReadPin): string | undefined {
	if (now.mode !== pin.mode) return `the setting says ${now.mode} now`;
	const couldNotRun = !pin.canRun && !pin.timedOut;
	if (couldNotRun) return now.canRun || now.timedOut ? "the sandbox can run here now" : undefined;
	return !pin.project && now.project && now.project !== pin.project ? `there is a project to pin now (${now.project})` : undefined;
}

/**
 * T258: the refusal of a pin a session start made with the mode on: that the
 * session keeps it, why it refused when it started, and, when `now` (the
 * status read again) differs where it matters, what a new session would pick
 * up and to ask the owner for one (the model cannot start it). Undefined for
 * any other pin, or when the command may run: the verdict stays
 * sandboxVerdict's.
 */
export function pinnedRefusal(pin: SandboxPin, now: SandboxPin): string | undefined {
	if ("unread" in pin || pin.mode !== "on" || "unread" in now) return undefined;
	const refused = modeOnRefused(pin);
	if (!refused) return undefined;
	const change = pickedUpNow(pin, now);
	const kept = `jhon: refused. This session started with sandbox.mode ${pin.mode} and keeps it until it ends${change ? `; ${change}, which a new session picks up` : ""}.`;
	const fix = change ? `ask the owner to start a new session (or ${unstopped(refused.fix)})` : unstopped(refused.fix);
	return `${kept} When it started, ${unstopped(refused.then)}. Fix: ${fix}.`;
}

/**
 * T258: what a session start says of its pin: with the mode on in no git
 * repository, that every command will be refused and the two ways out;
 * nothing for any other pin.
 */
export function noRepositoryNote(pin: SandboxPin): string | undefined {
	if ("unread" in pin || pin.mode !== "on" || (!pin.canRun && !pin.timedOut) || pin.project !== "") return undefined;
	return "Jhon: no git repository here, so with sandbox.mode on every agent command (bash, bash_background, monitor, inspect) runs in the sandbox with no project: it reads as anywhere, and writes only the scratch roots (/tmp, $TMPDIR), the caches and sandbox.allow_write. Start pi inside a repository to work in one.";
}

/**
 * How a command line runs in `cwd`, as the engine names it (`jhon sandbox
 * profile [--project <pinned>] -- <command>`; a git line must work inside the
 * pinned project): `unsandboxed` only when it answers exactly that, `work` for
 * any other answer, an error, or no answer in time (fail closed).
 */
export async function sandboxProfile(config: { jhon: string }, command: string, cwd: string, timeoutMs = HOOK_TIMEOUT_MS, project?: string): Promise<"work" | "unsandboxed"> {
	const r = await runAsync(config.jhon, ["sandbox", "profile", ...(project ? ["--project", project] : []), "--", command], { cwd, timeoutMs });
	return !r.timedOut && r.status === 0 && r.stdout === "unsandboxed\n" ? "unsandboxed" : "work";
}

/** pi's shell environment for a command that names none: the process's, with pi's bin folder on PATH. */
function shellEnv(): NodeJS.ProcessEnv {
	const bin = join(getAgentDir(), "bin");
	const key = Object.keys(process.env).find((k) => k.toLowerCase() === "path") ?? "PATH";
	const current = process.env[key] ?? "";
	return { ...process.env, [key]: current.split(delimiter).includes(bin) ? current : [bin, current].filter(Boolean).join(delimiter) };
}

/**
 * The marker of a command the agent runs (T219 S9): git's merge gate judges
 * only a git that carries it, so the owner's own commands (pi's `!`, the
 * owner's jobs) are never refused. The shell adds it to the agent's bash, its
 * background jobs and monitors, sub-agents included, with the sandbox on or
 * off; never to this process's environment, which `!` inherits.
 */
export const AGENT_ENV = "JHON_AGENT";

/**
 * T273: set in a sub-agent's own process once its bash commands end with it
 * (endWithAgent); the guards it runs read it from the environment they
 * inherit, never from a command's. LINES_END_SANDBOX when the session's
 * commands run in the sandbox, where everything a line starts ends with
 * `jhon sandbox run`; LINES_END_FOREGROUND with it off, where only the
 * command's own process group ends with the child, so a loop the line
 * puts in the background, or detaches, does not.
 */
export const LINES_END_WITH_AGENT_ENV = "JHON_LINES_END_WITH_AGENT";
export const LINES_END_SANDBOX = "sandbox";
export const LINES_END_FOREGROUND = "foreground";

/** The agent's bash spawn: pi's own, with the marker added to its environment and nothing else changed. */
export const markAgent = (c: BashSpawnContext): BashSpawnContext => ({ ...c, env: { ...c.env, [AGENT_ENV]: "1" } });

/** pi's local operations for the agent's background command with the mode off: the same, with the marker. */
function markedLocalOperations(shellPath: string | undefined): BashOperations {
	const local = createLocalBashOperations({ shellPath });
	return { exec: (command, cwd, options) => local.exec(command, cwd, { ...options, env: { ...(options.env ?? shellEnv()), [AGENT_ENV]: "1" } }) };
}

/** As pi's shell tools: the whole process group, so nothing the command started outlives it. */
function killGroup(pid: number): void {
	try { process.kill(-pid, "SIGKILL"); } catch {
		try { process.kill(pid, "SIGKILL"); } catch { /* Already gone. */ }
	}
}

/** The process groups this process's bash operations started that still run (groupOperations). */
const liveGroups = new Set<number>();
let endingInstalled = false;

/**
 * T273: a sub-agent's commands end with it. In a pi child (JHON_PI_CHILD,
 * lib/agents/agents.ts, which stops a child with SIGTERM), every process group its
 * bash operations started (groupOperations: the sandbox's, and the local
 * ones a child runs with the mode off) is killed whole when the process
 * exits or receives SIGTERM, which then ends it as it would have; and
 * LINES_END_WITH_AGENT_ENV says so to the guards it runs, which then let a
 * wait loop run (safety-guard): any loop in the sandbox, only one in the
 * foreground of its command with the sandbox off, since a group leaves
 * liveGroups when its command returns and what the line detached lives on.
 * A child killed with SIGKILL runs nothing: with the sandbox off its
 * commands live on. A top-level session is left as it was.
 * Installed once per process; true when it applies.
 */
function endWithAgent(env: NodeJS.ProcessEnv): boolean {
	if (env.JHON_PI_CHILD !== "1") return false;
	// The sandbox's mode is read at the session's start (wireSandbox's ask): until then, the foreground only.
	env[LINES_END_WITH_AGENT_ENV] = LINES_END_FOREGROUND;
	if (endingInstalled) return true;
	endingInstalled = true;
	const killAll = () => { for (const pid of liveGroups) killGroup(pid); liveGroups.clear(); };
	process.on("exit", killAll);
	const onTerm = () => {
		killAll();
		// The signal's own end, unless another listener (pi's) ends the process.
		if (process.listenerCount("SIGTERM") === 1) {
			process.off("SIGTERM", onTerm);
			process.kill(process.pid, "SIGTERM");
		}
	};
	process.on("SIGTERM", onTerm);
	return true;
}

const MAX_TIMEOUT_MS = 2_147_483_647;
/** After the program's exit, how long its quiet pipes may stay open (a descendant holding them) before the call settles. */
const EXIT_STDIO_GRACE_MS = 100;

/**
 * pi's bash operations with the command run in the sandbox: the same shell pi
 * would start (`shellPath`, else pi's own choice) and the same contract as
 * pi's local operations (the exit code, 128 + signal, `aborted`,
 * `timeout:<seconds>`), started as `jhon sandbox run ... --profile <profile>
 * -- <shell> -c <command>` (sandboxProfile) in a process group of its own,
 * which an abort or the timeout kills whole. The project is always pinned (`--project`): without it a
 * command that removed `.git` would make an enclosing repository the project.
 */
export function sandboxOperations(o: { jhon: string; project: string; shellPath?: string; alsoWrite?: string[] }): BashOperations {
	// T273b: the folders the engine opened for this line (pre-tool's answer), each as --also-write, before `--`.
	const also = (o.alsoWrite ?? []).flatMap((f) => ["--also-write", f]);
	return groupOperations(o.shellPath, async (shell, command, cwd) => {
		// No project (a session in no repository, T273): the work profile, pinned to none.
		if (o.project === "") return [o.jhon, ["sandbox", "run", "--no-project", ...also, "--profile", "work", "--", shell.shell, ...shell.args, command]];
		const profile = await sandboxProfile({ jhon: o.jhon }, command, cwd, HOOK_TIMEOUT_MS, o.project);
		return [o.jhon, ["sandbox", "run", "--project", o.project, ...(profile === "work" ? also : []), "--profile", profile, "--", shell.shell, ...shell.args, command]];
	});
}

/**
 * T273: pi's local bash operations as a pi child runs them with the mode
 * off: the shell started directly, in a process group of its own that the
 * child kills whole when it ends (endWithAgent), with the agent's marker
 * (AGENT_ENV) on its environment; otherwise as sandboxOperations.
 */
export function childLocalOperations(shellPath: string | undefined): BashOperations {
	const ops = groupOperations(shellPath, async (shell, command) => [shell.shell, [...shell.args, command]]);
	return { exec: (command, cwd, options) => ops.exec(command, cwd, { ...options, env: { ...(options.env ?? shellEnv()), [AGENT_ENV]: "1" } }) };
}

/**
 * The operations both run through: `argv` gives the program and arguments
 * that run the command in the shell pi would start, which start in a
 * process group of their own (liveGroups while they run), killed whole on
 * an abort or the timeout.
 */
function groupOperations(shellPath: string | undefined, argv: (shell: ReturnType<typeof getShellConfig>, command: string, cwd: string) => Promise<[string, string[]]>): BashOperations {
	return {
		exec: async (command, cwd, { onData, signal, timeout, env }) => {
			let timeoutMs: number | undefined;
			if (timeout !== undefined) {
				if (!Number.isFinite(timeout) || timeout <= 0) throw new Error("Invalid timeout: must be a finite number of seconds");
				timeoutMs = timeout * 1000;
				if (timeoutMs > MAX_TIMEOUT_MS) throw new Error(`Invalid timeout: maximum is ${MAX_TIMEOUT_MS / 1000} seconds`);
			}
			if (signal?.aborted) throw new Error("aborted");
			const shell = getShellConfig(shellPath);
			// Only a Windows launcher reads its command from stdin, and the sandbox is Linux's.
			if (shell.commandTransport === "stdin") throw new Error(`jhon: ${shell.shell} reads its command from stdin, which the sandbox does not run`);
			try { accessSync(cwd); } catch { throw new Error(`Working directory does not exist: ${cwd}\nCannot execute bash commands.`); }
			const [program, args] = await argv(shell, command, cwd);
			if (signal?.aborted) throw new Error("aborted");
			const child = spawn(program, args, {
				cwd, detached: true, env: env ?? shellEnv(), stdio: ["ignore", "pipe", "pipe"],
			});
			const group = child.pid;
			if (group) liveGroups.add(group);
			let timedOut = false;
			let timer: ReturnType<typeof setTimeout> | undefined;
			const kill = () => { if (child.pid) killGroup(child.pid); };
			if (timeoutMs !== undefined) timer = setTimeout(() => { timedOut = true; kill(); }, timeoutMs);
			signal?.addEventListener("abort", kill, { once: true });
			try {
				const exitCode = await new Promise<number | null>((resolve, reject) => {
					let settled = false, exited = false, code: number | null = null, open = 2;
					let grace: ReturnType<typeof setTimeout> | undefined;
					const finish = () => {
						if (settled) return;
						settled = true;
						if (grace) clearTimeout(grace);
						child.stdout.destroy();
						child.stderr.destroy();
						resolve(code);
					};
					// Output still arriving after the exit is read to its end; a quiet inherited pipe is not waited for.
					const idle = () => { if (grace) clearTimeout(grace); grace = setTimeout(finish, EXIT_STDIO_GRACE_MS); };
					const data = (d: Buffer) => { onData(d); if (exited && !settled) idle(); };
					const ended = () => { open -= 1; if (exited && open === 0) finish(); };
					child.stdout.on("data", data);
					child.stderr.on("data", data);
					child.stdout.on("end", ended);
					child.stderr.on("end", ended);
					child.on("error", (e) => { if (!settled) { settled = true; reject(e); } });
					child.on("exit", (c) => { exited = true; code = c; if (open === 0) finish(); else idle(); });
				});
				if (signal?.aborted) throw new Error("aborted");
				if (timedOut) throw new Error(`timeout:${timeout}`);
				const killedBy = child.signalCode;
				return { exitCode: exitCode ?? (killedBy ? 128 + (osConstants.signals[killedBy] ?? 0) : 1) };
			} finally {
				if (group) liveGroups.delete(group);
				if (timer) clearTimeout(timer);
				signal?.removeEventListener("abort", kill);
			}
		},
	};
}

export interface SandboxWiring {
	/** A session starts in `cwd`: ask, and keep the answer for it. */
	start(cwd: string): Promise<SandboxPin>;
	/** The refusal for a call to `toolName` in this session, or undefined when it may run. Asks when no session start did. */
	gate(toolName: string, cwd: string): Promise<string | undefined>;
	/** The operations a background command runs through: the sandbox's, or undefined to run as before. Throws the refusal. */
	jobOperations(shellPath: string | undefined): BashOperations | undefined;
	/** How `inspect` starts the program the model named: as given with the mode off, as `jhon sandbox run ... -- <program> <args>` with it on, or the refusal the gate gives bash. Asks when no session start did. */
	startArgv(program: string, args: string[], cwd: string): Promise<Started>;
}

/**
 * Wire the sandbox on `pi` for the binary the guards call (`jhon`; with none
 * the guards already refuse every command, and nothing is asked): the status
 * is pinned at each session start, and `bash` is registered again from pi's
 * own definition, the same name, description, schema, prompt lines and
 * renderers: where the status says to sandbox, with its operations replaced;
 * with the mode off, as pi's own, but in a sub-agent child, whose commands
 * end with it (childLocalOperations, endWithAgent, T273); either way its
 * command carries the agent's marker (AGENT_ENV, T219 S9) and nothing else
 * changes. Where the sandbox cannot run nothing is registered: the gate
 * refuses the call.
 */
export function wireSandbox(pi: any, o: { jhon: string | undefined; timeoutMs?: number; env?: NodeJS.ProcessEnv; clock?: () => number }): SandboxWiring {
	let asked: Promise<SandboxPin> | undefined;
	let pinned: SandboxPin | undefined;
	// T258: where the session's ask ran, whether a session start made it, the
	// refusals' second read (shared while it runs, reused for
	// SANDBOX_READ_REUSE_MS after it ends) and its answer, a failed one included.
	let askedIn = "";
	let askedAtStart = false;
	let reading: { answer: Promise<SandboxPin>; endedAt?: number } | undefined;
	let readNow: SandboxPin | undefined;
	const clock = o.clock ?? Date.now;
	let bashRegistered = false;
	const OFF: SandboxPin = { mode: "off", canRun: false, reason: "", fix: "", project: undefined };
	// The environment this process's guards and children inherit (tests give their own).
	const env = o.env ?? process.env;
	// A sub-agent child (lib/agents/agents.ts: childEnv) asks for the project its parent pinned and exported.
	const inherited = env.JHON_PI_CHILD === "1" ? env[SANDBOX_PROJECT_ENV] || undefined : undefined;
	// A sub-agent child's commands end with it (T273), with the mode on or off.
	const child = endWithAgent(env);

	const ask = (cwd: string, atStart = false): Promise<SandboxPin> => {
		const jhon = o.jhon;
		askedIn = cwd;
		askedAtStart = atStart;
		reading = undefined;
		readNow = undefined;
		// The earlier session's pin is not this one's: until this ask ends with a pin, none is exported.
		delete env[SANDBOX_PROJECT_ENV];
		const mine: Promise<SandboxPin> = (jhon ? readSandboxStatus({ jhon }, cwd, o.timeoutMs, inherited) : Promise.resolve(OFF)).then((pin) => {
			// A later session start replaced this ask: its answer is the session's.
			if (asked === mine) {
				pinned = pin;
				// One pin per session: the guards this session calls and the children it starts read this one.
				const verdict = sandboxVerdict(pin);
				if ("run" in verdict && verdict.run === "sandbox" && verdict.project) env[SANDBOX_PROJECT_ENV] = verdict.project;
				else delete env[SANDBOX_PROJECT_ENV];
				// T273: in the sandbox everything a line starts ends with `jhon sandbox run`; with it off, only the command's own group.
				if (child) env[LINES_END_WITH_AGENT_ENV] = "run" in verdict && verdict.run === "sandbox" ? LINES_END_SANDBOX : LINES_END_FOREGROUND;
				// The status bar shows the pin's real state (extensions/ui.ts, L1489).
				pi.events?.emit?.(SANDBOX_EVENT, { mode: "unread" in pin ? undefined : pin.mode, ...sandboxShown(pin) });
			}
			return pin;
		});
		asked = mine;
		return mine;
	};

	/**
	 * T258: the refusal as given, for a pin a session start made with the mode
	 * on: the status asked again (here only, never for a command that may run)
	 * to name the pin and what a new session would pick up; with no answer, as
	 * before. Each ask starts a sandbox probe that may take the whole timeout,
	 * so refusals that come together share one read, and the refusals in the
	 * SANDBOX_READ_REUSE_MS after it ends take its answer.
	 */
	const refusal = async (pin: SandboxPin, refuse: string): Promise<string> => {
		const jhon = o.jhon;
		if (!jhon || !askedAtStart || "unread" in pin || pin.mode !== "on") return refuse;
		if (!reading || (reading.endedAt !== undefined && clock() - reading.endedAt >= SANDBOX_READ_REUSE_MS)) {
			const read: { answer: Promise<SandboxPin>; endedAt?: number } = { answer: readSandboxStatus({ jhon }, askedIn, o.timeoutMs, inherited) };
			read.answer = read.answer.then((now) => {
				read.endedAt = clock();
				// A failed read clears the words an earlier one left (a job past the gate reads them).
				if (reading === read) readNow = now;
				return now;
			});
			reading = read;
		}
		return pinnedRefusal(pin, await reading.answer) ?? refuse;
	};

	const registerBash = () => {
		if (bashRegistered) return;
		bashRegistered = true;
		pi.registerTool({
			// pi's own definition: what the model reads and the chat draws are the built-in's.
			...createBashToolDefinition(process.cwd()),
			async execute(id: string, params: any, signal: AbortSignal | undefined, onUpdate: any, ctx: any) {
				const cwd = ctx?.cwd ?? process.cwd();
				const pin = await (asked ?? ask(cwd));
				const verdict = sandboxVerdict(pin);
				if ("refuse" in verdict) throw new Error(await refusal(pin, verdict.refuse));
				// The configured shell and prefix, read as the background commands read them.
				const settings = SettingsManager.create(cwd, getAgentDir());
				const shellPath = settings.getShellPath();
				// T273b: the folders the engine opened for this very call (lib/guards/guards.ts takeAlsoWrite).
				const alsoWrite = takeAlsoWrite("bash", params ?? {}, cwd);
				const operations = verdict.run === "sandbox" && o.jhon ? sandboxOperations({ jhon: o.jhon, project: verdict.project, shellPath, alsoWrite })
					: child ? childLocalOperations(shellPath) : undefined;
				return createBashToolDefinition(cwd, { commandPrefix: settings.getShellCommandPrefix(), shellPath, spawnHook: markAgent, ...(operations ? { operations } : {}) })
					.execute(id, params, signal, onUpdate, ctx);
			},
		});
	};

	const start = async (cwd: string) => {
		const pin = await ask(cwd, true);
		const verdict = sandboxVerdict(pin);
		// With the mode off too: the agent's bash carries the marker (T219 S9).
		if ("run" in verdict) registerBash();
		return pin;
	};
	pi.on("session_start", async (_event: unknown, ctx: any) => {
		const pin = await start(ctx?.cwd ?? process.cwd());
		// T258: said once, at the start; a sub-agent's parent already said it.
		const note = env.JHON_PI_CHILD === "1" ? undefined : noRepositoryNote(pin);
		if (note) ctx?.ui?.notify?.(note, "warning");
		return undefined;
	});

	return {
		start,
		async gate(toolName, cwd) {
			if (!SANDBOXED_TOOLS.includes(toolName)) return undefined;
			const pin = await (asked ?? ask(cwd));
			const verdict = sandboxVerdict(pin);
			if ("refuse" in verdict) return refusal(pin, verdict.refuse);
			// Pinned by this call, not by a session start: pi's built-in bash would run it unwrapped.
			if (verdict.run === "sandbox" && toolName === "bash" && !bashRegistered) {
				registerBash();
				return "jhon: the sandbox was pinned by this call, after the session started, so this command did not run; run it again";
			}
			// The mode off, pinned by this call: the next bash calls carry the agent's marker.
			if (toolName === "bash" && !bashRegistered) registerBash();
			return undefined;
		},
		jobOperations(shellPath) {
			if (!o.jhon) return undefined;
			const pin = pinned ?? { unread: "not asked yet in this session" };
			const verdict = sandboxVerdict(pin);
			// Synchronous, past the gate: the words the gate's read gave, or as before.
			if ("refuse" in verdict) throw new Error((askedAtStart && readNow ? pinnedRefusal(pin, readNow) : undefined) ?? verdict.refuse);
			if (verdict.run === "sandbox") return sandboxOperations({ jhon: o.jhon, project: verdict.project, shellPath });
			return child ? childLocalOperations(shellPath) : markedLocalOperations(shellPath);
		},
		async startArgv(program, args, cwd) {
			if (!o.jhon) return { program, args };
			const pin = await (asked ?? ask(cwd));
			const verdict = sandboxVerdict(pin);
			if ("refuse" in verdict) return { refuse: await refusal(pin, verdict.refuse) };
			if (verdict.run === "plain") return { program, args };
			const pinned = verdict.project ? ["--project", verdict.project] : ["--no-project"];
			return { program: o.jhon, args: ["sandbox", "run", ...pinned, "--profile", "work", "--", program, ...args] };
		},
	};
}
