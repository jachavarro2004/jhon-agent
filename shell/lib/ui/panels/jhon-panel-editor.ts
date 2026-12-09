/**
 * shell/lib/ui/panels/jhon-panel-editor.ts — opening a file in the owner's editor
 * from inside pi, with the TUI stopped around it: the change detail's o (the
 * change's tasks.md), the Agents view's o and the changes view's enter
 * (lib/ui/panels/changes-view.ts, at the file's first changed line) share it.
 */
import { spawnSync } from "node:child_process";

/** The TUI as the editor launch needs it: stopped while the editor owns the terminal, started and repainted after. */
export type ExternalEditorHost = { stop: () => void; start: () => void; requestRender: (force?: boolean) => void };

/** What the launch says when neither $VISUAL nor $EDITOR is set: no editor ran. */
export const NO_EDITOR = "No editor: set $VISUAL or $EDITOR.";

/** The editor's own name: its command's first word, unquoted, without its folder. */
function editorName(command: string): string {
	const first = command.trim().match(/^"([^"]+)"|^'([^']+)'|^(\S+)/);
	const word = first?.[1] ?? first?.[2] ?? first?.[3] ?? "";
	return word.slice(word.lastIndexOf("/") + 1).replace(/\.exe$/i, "");
}

/** How an editor is told to open `path` at `line` (T288, the changes view); the file alone for one it does not know. */
export function editorArguments(command: string, path: string, line?: number): string[] {
	if (line === undefined || !Number.isInteger(line) || line < 1) return [path];
	const name = editorName(command);
	if (["vi", "vim", "nvim", "gvim", "mvim", "view", "nano", "pico", "emacs", "emacsclient", "micro", "kak", "joe", "mg"].includes(name)) return [`+${line}`, path];
	if (["code", "code-insiders", "codium", "cursor", "windsurf"].includes(name)) return ["--goto", `${path}:${line}`];
	if (["hx", "helix", "subl", "zed"].includes(name)) return [`${path}:${line}`];
	return [path];
}

/**
 * Open `path` in $VISUAL or $EDITOR with the TUI stopped around it: why it
 * could not, or undefined once the editor closed cleanly. The command is
 * read by the shell, as git reads it, so quotes and paths with spaces
 * (`code --wait`, `"/opt/my editor/bin/ed"`) work, and the file is passed
 * as one argument; at `line` when given and the editor is one that takes
 * it (editorArguments).
 */
export function openInExternalEditor(host: ExternalEditorHost, path: string, env: NodeJS.ProcessEnv = process.env, spawn: typeof spawnSync = spawnSync, cwd?: string, line?: number): string | undefined {
	const command = env.VISUAL || env.EDITOR;
	if (!command?.trim()) return NO_EDITOR;
	const args = editorArguments(command, path, line);
	host.stop();
	let r: ReturnType<typeof spawnSync>;
	try {
		r = process.platform === "win32"
			? spawn(`${command} ${args.map((arg) => `"${arg}"`).join(" ")}`, [], { cwd, stdio: "inherit", shell: true })
			: spawn("sh", ["-c", `${command} "$@"`, command, ...args], { cwd, stdio: "inherit" });
	} finally {
		host.start();
		host.requestRender(true);
	}
	if (r.error) return `Could not run the editor (${command}): ${r.error.message}`;
	if (r.status !== 0) return `The editor (${command}) ended with ${r.status === null ? `signal ${r.signal}` : `code ${r.status}`}.`;
	return undefined;
}

