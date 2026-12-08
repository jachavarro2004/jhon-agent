/**
 * shell/lib/agents/delegation-mode.ts — T117c (L720): the delegation mode of the
 * session's profile (its own, T120, else the default) in the main session.
 *
 * - `inline` (the default) keeps the orchestrator's organic rules.
 * - `writer` puts the rendered writer rules (jhon-orchestrator-writer.md,
 *   beside the orchestrator's file) in place of the orchestrator's region
 *   between DELEGATION_BEGIN and DELEGATION_END. A missing file, a missing
 *   marker, or markers out of order keep the organic rules whole, never a
 *   half-spliced prompt, and say why once.
 *
 * - A lean session (lib/conversation/lean-context.ts) in `writer` mode carries the writer
 *   rules after the lean text (T289 D2): the guard limits the session's
 *   inline writes whenever the mode is writer, so the model is told why,
 *   lean or full, after a switch to a writer profile too. Back to inline
 *   after that, the prompt says the earlier writer rules no longer hold
 *   (INLINE_AGAIN).
 *
 * The mode is read once per session, with the rest of the prompt's frozen
 * parts (lib/conversation/session-prompt.ts), so the prompt stays byte-stable; `u` in the
 * profiles panel reads it again once when it changes the mode.
 */

import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";

export type Delegation = "inline" | "writer";

export const DELEGATION_BEGIN = "<!-- delegation:begin -->";
export const DELEGATION_END = "<!-- delegation:end -->";

/** The writer rules the engine renders beside the orchestrator's file (render/pi.go piWriterFile). */
export function writerFile(orchestrator: string): string {
	return join(dirname(orchestrator), "jhon-orchestrator-writer.md");
}

/** The writer rules' text, or why there is none. */
function writerRules(writerPath: string): { writer: string } | { why: string } {
	if (!existsSync(writerPath)) return { why: `${writerPath} is missing` };
	let writer: string;
	try { writer = readFileSync(writerPath, "utf8").replace(/\s+$/, ""); } catch (error) { return { why: `${writerPath} cannot be read (${(error as Error).message})` }; }
	return writer ? { writer } : { why: `${writerPath} is empty` };
}

/** The orchestrator's prompt for mode; `note` says why writer mode kept the organic rules. */
export function delegationPrompt(organic: string, mode: Delegation, writerPath: string): { text: string; note?: string } {
	if (mode !== "writer") return { text: organic };
	const keep = (why: string) => ({ text: organic, note: `Writer mode: ${why}, so the orchestrator keeps its organic delegation rules this session; run \`jhon sync\`.` });
	const rules = writerRules(writerPath);
	if ("why" in rules) return keep(rules.why);
	const writer = rules.writer;
	const begin = organic.indexOf(DELEGATION_BEGIN);
	const end = organic.indexOf(DELEGATION_END);
	if (begin < 0 || end < 0) return keep(`the orchestrator's prompt lacks the ${begin < 0 ? DELEGATION_BEGIN : DELEGATION_END} marker`);
	if (end < begin) return keep("the orchestrator's delegation markers are out of order");
	return { text: organic.slice(0, begin) + writer + organic.slice(end + DELEGATION_END.length) };
}

/** The heading the writer rules come under in a lean session's prompt. */
export const LEAN_WRITER_HEADING = "## Delegation: writer mode";

/**
 * A lean session's prompt for mode (T289 D2): in writer mode the lean text,
 * then the writer rules under LEAN_WRITER_HEADING, which hold over any other
 * delegation rules, the full context's included; inline mode, or no writer
 * file, the lean text alone, the latter said once.
 */
export function leanDelegationPrompt(lean: string, mode: Delegation, writerPath: string): { text: string; note?: string } {
	if (mode !== "writer") return { text: lean };
	const rules = writerRules(writerPath);
	if ("why" in rules) return { text: lean, note: `Writer mode: ${rules.why}, so the lean prompt carries no writer rules this session; run \`jhon sync\`.` };
	return { text: `${lean}\n\n${LEAN_WRITER_HEADING}\n\nThis session's delegation mode is writer: these rules hold over any other delegation rules, the full context's included.\n\n${rules.writer}` };
}

/**
 * The line an inline prompt ends its orchestrator's text with when the
 * session was given the writer rules before (T289): the mirror of
 * LEAN_WRITER_HEADING's line, since the full message that carried them stays
 * in the conversation.
 */
export const INLINE_AGAIN = "This session's delegation mode is now inline: the writer-mode rules given earlier in this session no longer hold.";

/** What the owner hears when `u` switches the session's mode. */
export function modeSwitchNotice(mode: Delegation): string {
	return `The orchestrator's rules switch to ${mode} mode from the next turn.`;
}

/** What the profiles panel's mode actions reach. */
export interface ProfileModeDeps {
	/** `jhon profile use <name>`: the default for new sessions. */
	use(name: string): Promise<unknown>;
	/** T120: makes the profile this session's (lib/conversation/session-profile.ts), writing nothing global. `refused`: why it was not, with nothing changed; `notice`: what the owner hears of it (the orchestrator's switch). */
	useInSession(name: string): Promise<{ refused?: string; notice?: string }>;
	/** `jhon profile mode <profile> <mode>`. */
	setMode(profile: string, mode: Delegation): Promise<unknown>;
	/** The profile's delegation as the profiles file says now. */
	delegationOf(profile: string): Delegation;
	/** The session's frozen mode; undefined before its first turn read it. */
	sessionMode(): Delegation | undefined;
	/** Reads the session prompt again at the next turn. */
	resetPrompt(): void;
	notify(text: string): void;
}

/**
 * The session's mode follows the profile it uses now: when that changes the
 * mode its prompt was built with, the prompt is rebuilt once at the next
 * turn, with a notice. Before the first turn read a mode, nothing is rebuilt.
 * `said`: what the caller has to say of the same change (`u`: the
 * orchestrator's switch). It goes first in the same notice, or alone when the
 * mode stays: pi draws only the last of two info notices sent back to back.
 */
export function followMode(deps: Pick<ProfileModeDeps, "sessionMode" | "delegationOf" | "resetPrompt" | "notify">, profile: string, said?: string): void {
	const now = deps.sessionMode();
	const next = deps.delegationOf(profile);
	const switched = now !== undefined && now !== next;
	if (switched) deps.resetPrompt();
	const notice = [said, switched ? modeSwitchNotice(next) : undefined].filter(Boolean).join(" ");
	if (notice) deps.notify(notice);
}

/**
 * The panel's actions: `mode` saves a profile's mode (the next session reads
 * it); `useNow` makes a profile this session's (T120: this session only) and,
 * when that changes the session's mode, rebuilds the prompt once with a
 * notice; `makeDefault` makes it the default for new sessions (`jhon profile
 * use`), with no rebuild here.
 */
export function profileModeActions(deps: ProfileModeDeps) {
	const failed = (error: unknown) => (error as Error)?.message ?? String(error);
	return {
		async mode(profile: string, mode: Delegation): Promise<void> {
			await deps.setMode(profile, mode);
		},
		async useNow(name: string): Promise<string | undefined> {
			let used: { refused?: string; notice?: string };
			try { used = await deps.useInSession(name); } catch (error) { return failed(error); }
			if (used.refused) return used.refused;
			followMode(deps, name, used.notice);
			return undefined;
		},
		async makeDefault(name: string): Promise<string | undefined> {
			try { await deps.use(name); } catch (error) { return failed(error); }
			return undefined;
		},
	};
}
