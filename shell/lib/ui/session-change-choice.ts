/** The active session's explicit /jhon-ldd choice, never a transcript or repository setting. */
import { resolveSessionWorktree, type WorktreeIdentity, type WorktreeResolver } from "./session-worktree-registry.ts";

type Choice = Readonly<WorktreeIdentity & { name: string }>;
type Choices = Map<string, Map<string, Choice>>;
// pi may load the command and sidebar as separate extensions.
const CHOICES = Symbol.for("jhon-shell.session-change-choice");
const choices = (): Choices => ((globalThis as Record<symbol, Choices>)[CHOICES] ??= new Map());

/** Same change path component as the engine (archive.go), never a CLI flag. */
export const isChangeChoiceName = (name: string): boolean => /^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(name) && name !== "archive";

/** Only the explicit new/continue form, not a prompt or a read-only named view. */
export function lddCommandChoice(args: string, cwd: string): Choice | undefined {
	const [action, operand, extra] = args.trim().split(/\s+/);
	if ((action !== "new" && action !== "continue") || !operand || extra) return undefined;
	const name = operand.replace(/^(['"])(.*)\1$/, "$2");
	if (!isChangeChoiceName(name)) return undefined;
	const worktree = resolveSessionWorktree(cwd, cwd);
	return worktree ? { ...worktree, name } : undefined;
}

export function rememberSessionChangeChoice(sessionId: string, choice: Choice): void {
	const all = choices();
	const repos = all.get(sessionId) ?? new Map<string, Choice>();
	repos.set(choice.commonDir, choice);
	all.set(sessionId, repos);
}

/** The exact repository key, with the command's original worktree retained for the named read. */
export function sessionChangeChoice(sessionId: string, cwd: string, resolve: WorktreeResolver): { choice: Choice; here: WorktreeIdentity } | undefined {
	const repos = choices().get(sessionId);
	if (!repos) return undefined;
	const here = resolve(cwd, cwd);
	const choice = here && repos.get(here.commonDir);
	return here && choice ? { choice, here } : undefined;
}

export function clearSessionChangeChoice(sessionId: string): void {
	choices().delete(sessionId);
}
