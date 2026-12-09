/**
 * shell/lib/ui/components/fold-store.ts — which side-column sections the owner folded
 * (T288, S6), kept across sessions.
 *
 * The owner's folds live in one small file of the shell's own,
 * `$XDG_STATE_HOME/jhon-shell/folds.json` (`~/.local/state/jhon-shell/` when
 * XDG_STATE_HOME is unset or not absolute): `{"folded": ["session", …]}`.
 * It is read once, at the first fold a process asks about, and written only
 * when the owner folds or unfolds a section (a temporary file renamed into
 * place), never per frame. A file that cannot be read or parsed, or is over
 * MAX_FOLDS_BYTES, is no folds; a write that fails keeps the fold for the
 * process and says nothing. Two shells that fold at once each write their
 * own folds: the last fold written wins.
 *
 * A section may also fold itself (SESSION while a change, an agent or a job
 * is live; TODOS beside a change): `sectionFold` folds it while `auto()` holds
 * unless the owner opened it in this process, and never unfolds a section the
 * owner folded.
 */
import { mkdirSync, readFileSync, renameSync, statSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";

/** The file the owner's folds are kept in. */
export function foldFile(env: NodeJS.ProcessEnv = process.env): string {
	const xdg = env.XDG_STATE_HOME;
	const base = xdg && xdg.startsWith("/") ? xdg : join(env.HOME || homedir(), ".local", "state");
	return join(base, "jhon-shell", "folds.json");
}

export interface FoldStore {
	/** Whether the owner folded section `key`. */
	folded(key: string): boolean;
	/** Records the owner's fold or unfold of `key`, in the file. */
	set(key: string, folded: boolean): void;
}

export interface FoldStoreIo {
	read(file: string): string;
	write(file: string, text: string): void;
}

/** A folds file larger than this is no folds file of ours: not read (L10 A6). */
export const MAX_FOLDS_BYTES = 64 * 1024;

const fileIo: FoldStoreIo = {
	read: (file) => {
		if (statSync(file).size > MAX_FOLDS_BYTES) throw new Error("too large");
		return readFileSync(file, "utf8");
	},
	write: (file, text) => {
		mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
		const temp = `${file}.${process.pid}.tmp`;
		writeFileSync(temp, text, { mode: 0o600 });
		renameSync(temp, file);
	},
};

export function createFoldStore(file: string = foldFile(), io: FoldStoreIo = fileIo): FoldStore {
	let folds: Set<string> | undefined;
	const load = (): Set<string> => {
		if (folds) return folds;
		folds = new Set();
		try {
			const text = io.read(file);
			if (text.length > MAX_FOLDS_BYTES) return folds;
			const parsed = JSON.parse(text) as { folded?: unknown };
			if (Array.isArray(parsed?.folded)) for (const key of parsed.folded) if (typeof key === "string") folds.add(key);
		} catch { /* No file, or not ours to read: no folds. */ }
		return folds;
	};
	return {
		folded: (key) => load().has(key),
		set(key, folded) {
			const set = load();
			if (set.has(key) === folded) return;
			if (folded) set.add(key);
			else set.delete(key);
			try { io.write(file, `${JSON.stringify({ folded: [...set].sort() })}\n`); } catch { /* Kept for this process. */ }
		},
	};
}

// One store per process: every extension's copy of this module reads the same folds.
const STORE = Symbol.for("jhon-shell.fold-store");
export function sharedFoldStore(): FoldStore {
	const slot = globalThis as Record<symbol, FoldStore | undefined>;
	return (slot[STORE] ??= createFoldStore());
}
/** Tests' own store in place of the shared one. */
export function installFoldStore(store: FoldStore | undefined): void {
	(globalThis as Record<symbol, FoldStore | undefined>)[STORE] = store;
}

/** A section's fold: the owner's, kept in the store, else its own while `auto()` holds. */
export interface SectionFold {
	folded(): boolean;
	/** The owner's click on its title, or its key. */
	toggle(): void;
}

export function sectionFold(key: string, auto: () => boolean = () => false, store: () => FoldStore = sharedFoldStore): SectionFold {
	// The owner opened a section that had folded itself: open for this process.
	let opened = false;
	const folded = () => store().folded(key) || (auto() && !opened);
	return {
		folded,
		toggle() {
			if (folded()) {
				store().set(key, false);
				if (auto()) opened = true;
			} else {
				store().set(key, true);
				opened = false;
			}
		},
	};
}
