/**
 * shell/lib/conversation/archived-cleanup.ts — T347: once, at the start of pi's main
 * interactive session, the engine removes what archived changes left behind
 * that is all on the default branch (`jhon hook archived-cleanup`,
 * engine/internal/entry/hook/archivedcleanup.go), and the owner reads one line per
 * thing removed or left. Never in a child (a sub-agent), never headless
 * (print, json, rpc), never on a resume, a /new, a reload or a fork. The
 * engine bounds its own pass in time and count, so the shell never kills it
 * halfway; the session does not wait for it.
 */

import { spawn } from "node:child_process";

/** What pi's session_start says of this session. */
export interface CleanupStart {
	child: boolean;
	mode?: string;
	hasUI?: boolean;
	reason?: string;
}

/** Whether this session start runs the pass: the main session, in the TUI, at its startup. */
export const cleansAtStart = (s: CleanupStart): boolean => !s.child && s.mode === "tui" && s.hasUI === true && s.reason === "startup";

/** The engine's lines, or none when its output is no such answer. */
export function parseCleanup(stdout: string): string[] {
	try {
		const v = JSON.parse(stdout);
		return Array.isArray(v?.lines) ? v.lines.filter((l: unknown): l is string => typeof l === "string" && l !== "") : [];
	} catch {
		return [];
	}
}

/** Runs the pass in cwd with the jhon binary and hands its lines, joined, to notify; a failure says nothing. */
export function runArchivedCleanup({ jhon: bin, cwd, notify }: { jhon: string; cwd: string; notify: (text: string) => void }): Promise<void> {
	return new Promise((resolve) => {
		let out = "";
		let run;
		try {
			run = spawn(bin, ["hook", "archived-cleanup"], { cwd, stdio: ["pipe", "pipe", "ignore"] });
		} catch {
			return resolve();
		}
		run.stdout.setEncoding("utf8").on("data", (d: string) => { out += d; });
		run.once("error", () => resolve());
		run.once("close", () => {
			const lines = parseCleanup(out);
			if (lines.length) notify(lines.join("\n"));
			resolve();
		});
		run.stdin.on("error", () => {});
		run.stdin.end(JSON.stringify({ cwd }));
	});
}
