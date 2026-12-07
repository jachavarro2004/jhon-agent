package guard

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// A repository's git folder (.git) by principle (T273): a write there is
// refused only where it changes what runs later outside the agent's hands,
// or moves history without git. Everything else in it is the agent's own
// repository state and passes, as any write in the project does.
//
// A path is judged in two steps (gitWhy). First, which git folder it lies
// in: the repository's own, a linked worktree's (worktrees/<name>) or a
// submodule's (modules/<name>, its name one segment or more, nested
// submodules under it again); a folder's name is never read as one of
// git's entries. Then the path relative to that folder, with one rule from
// git's repository layout (gitrepository-layout(5)), gitEntryWhy:
//
//   - what runs: hooks/; config and config.worktree, git's configuration
//     (its aliases, filters, hooksPath, sshCommand, …); remotes/ and
//     branches/, the older files that name remotes; commondir and gitdir,
//     which point git at another git folder, as the .git entry itself (a
//     linked worktree's or a submodule's .git file) does; the sequencer's
//     instructions, rebase-merge/, rebase-apply/ and sequencer/: a todo
//     can hold `exec` lines a later `git rebase --continue` runs;
//   - history: HEAD, refs/ and packed-refs written by hand (git's own
//     update runs the merge gate, which a file write goes around), and
//     shallow and info/grafts, which change the commits git sees;
//   - a removal besides: a git folder itself (the repository's, a linked
//     worktree's, anything under modules/, whose folders the guard cannot
//     tell apart), objects/ and logs/ (the objects and the reflogs history
//     is kept in) and lfs/ (git-lfs's objects).
//
// So info/exclude, info/attributes, a temporary index or lock, the index,
// FETCH_HEAD, ORIG_HEAD and description take content, and so does a file
// under objects/ or logs/. Content is what a redirect, tee, a truncation,
// an in-place editor, the Edit and Write tools or code that opens the file
// writes; a write to a path that already is a link is judged by where the
// link leads (gitLinks), as is one through a link the line made itself. A
// program that can place an entry it did not create (ln; mv; cp keeping
// links, hard-linking or copying a tree; rsync) is judged as before
// anywhere under a git folder: refused (gitPlaceWhy), since the entry it
// places can be a link that leads a later write, or git itself, to a hook
// or the configuration. In the other VCS directories (.hg, .svn) nothing
// is written; their names are read as git's folder's is (namesDir).

// gitGlobs is how a path's glob segments are read when the git folder is
// judged: as written (gitLiteral); as the names they match (gitShell, a
// shell word the shell expands, read wide: a segment that can match a
// protected name counts); or, in inline code that calls a glob function
// (gitCode), by reach (as T271 reads a selection glob): a segment names
// the git folder when its plainest instance is `.git`, or when it can
// match `.git` and a `.git` lies where it would match it. So a regular
// expression's `.*?` in code that edits files where no git folder lies is
// no path to one (measured: an edit of tests and one of docs, run in a
// service's folder).
type gitGlobs int

const (
	gitLiteral gitGlobs = iota
	gitShell
	gitCode
)

// gitDirName is the git folder's name.
const gitDirName = ".git"

// gitTail is the parts of abs after the first segment that names a git
// folder, read as globs says, and whether one does: abs as written, then
// each path gitLinks finds, the first that lies in a git folder.
func gitTail(abs string, globs gitGlobs) ([]string, bool) {
	for _, p := range gitLinks(abs) {
		if parts, ok := gitTailOf(p, globs); ok {
			return parts, true
		}
	}
	return nil, false
}

// gitTailOf is gitTail for p alone.
func gitTailOf(p string, globs gitGlobs) ([]string, bool) {
	segs := strings.Split(filepath.Clean(p), string(filepath.Separator))
	for i, seg := range segs {
		if namesDir(segs[:i], seg, gitDirName, globs) {
			return segs[i+1:], true
		}
	}
	return nil, false
}

// gitLinks are the paths a write of abs can land on: abs as written, its
// real path (project.Realish), and, where abs already is a link, each path
// its chain of links names, followed by hand so that a link to what does
// not exist yet still counts (at most 8 links).
func gitLinks(abs string) []string {
	out := []string{abs}
	add := func(p string) {
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	add(project.Realish(abs))
	cur := abs
	for range 8 {
		fi, err := os.Lstat(cur)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			break
		}
		to, err := os.Readlink(cur)
		if err != nil {
			break
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(project.Realish(filepath.Dir(cur)), to)
		}
		cur = filepath.Clean(to)
		add(cur)
		add(project.Realish(cur))
	}
	return out
}

// gitCan is whether part, a segment after a git folder, is or can match
// one of names: a glob segment is read wide, as the names it matches.
func gitCan(part string, names ...string) bool {
	for _, n := range names {
		if strings.EqualFold(part, n) || isGlob(part) && segRegex(part).MatchString(n) {
			return true
		}
	}
	return false
}

// The fixes a refusal names, by what the write would have done.
const (
	gitFixEntry     = "use `git worktree add|move|repair` or `git submodule`, which write it, or the owner does it"
	gitFixHooks     = "a hook is the owner's to install; tell the owner which hook and why"
	gitFixConfig    = "use `git config <key> <value>` (or `git remote` for a remote), which the guard judges key by key"
	gitFixSequencer = "use `git rebase --continue|--skip|--abort` or `git cherry-pick --continue|--abort`, which run it"
	gitFixRefs      = "use `git update-ref`, `git branch`, `git tag`, `git switch` or `git symbolic-ref`, which run the merge gate"
	gitFixShallow   = "use `git fetch --deepen`, `git fetch --unshallow` or `git replace`"
	gitFixHistory   = "use `git gc`, `git prune`, `git reflog expire` or `git worktree prune`; removing the history itself is the owner's"
	gitFixModules   = "use `git worktree remove|prune` or `git submodule deinit`, which remove it with git"
	gitFixPlace     = "write the file's content with a redirect, tee or the Edit tool, or the owner places it"
)

// gitWhy is why writing (or, with remove, removing) the path whose parts
// after the repository's git folder are parts is refused, "" when it
// changes nothing that runs later and moves no history: which git folder
// it lies in first (gitFolderWhy), then the one rule (gitEntryWhy).
func gitWhy(parts []string, remove bool) string {
	return gitFolderWhy([]string{gitDirName}, parts, remove)
}

// gitFolderWhy is gitWhy for parts relative to the git folder shown (its
// segments from .git on). A linked worktree's folder is worktrees/<name>;
// a submodule's is modules/<name>, its name one segment or more, so a path
// under modules/ is refused when any reading of where the name ends
// refuses it, and a removal there always is.
func gitFolderWhy(shown, parts []string, remove bool) string {
	show := func(n int) string { return strings.Join(append(slices.Clone(shown), parts[:n]...), "/") }
	if len(parts) == 0 {
		if remove {
			return "it removes a repository's git folder (" + show(0) + "), its whole history; the owner runs it"
		}
		return "it writes the git folder " + show(0) + " itself, which tells git where a repository is; " + gitFixEntry
	}
	// `**` reaches any depth: any part of the layout.
	if slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(p, "**") }) {
		return "it can reach any part of " + show(len(parts)) + ", its hooks and configuration among them; name the file"
	}
	p := parts[0]
	if gitCan(p, "worktrees") {
		if len(parts) <= 2 {
			if remove {
				return "it removes a linked worktree's git folder (" + show(len(parts)) + "); " + gitFixModules
			}
			return "it writes " + show(len(parts)) + ", a linked worktree's git folder; " + gitFixEntry
		}
		if why := gitFolderWhy(append(slices.Clone(shown), parts[:2]...), parts[2:], remove); why != "" || !isGlob(p) {
			return why
		}
	}
	if gitCan(p, "modules") {
		if remove || len(parts) <= 2 {
			if remove {
				return "it removes a submodule's git folder (" + show(len(parts)) + "), or a part of one; " + gitFixModules
			}
			return "it writes " + show(len(parts)) + ", a submodule's git folder; " + gitFixEntry
		}
		// The name ends after parts[k-1], for each k that leaves a path in
		// the submodule's folder.
		for k := 2; k < len(parts); k++ {
			if why := gitFolderWhy(append(slices.Clone(shown), parts[:k]...), parts[k:], remove); why != "" {
				return why
			}
		}
		if !isGlob(p) {
			return ""
		}
	}
	return gitEntryWhy(shown, parts, remove)
}

// gitEntryWhy is the one rule for parts relative to a git folder (the
// repository's, a linked worktree's or a submodule's), shown from .git on:
// the entry is the first part, read wide when it is a glob.
func gitEntryWhy(shown, parts []string, remove bool) string {
	full := strings.Join(append(slices.Clone(shown), parts...), "/")
	p, last := parts[0], len(parts) == 1
	switch {
	case gitCan(p, "hooks"):
		return "it writes a git hook (" + full + "), which git runs later outside the agent's hands; " + gitFixHooks
	case gitCan(p, "rebase-merge", "rebase-apply", "sequencer"):
		return "it writes the sequencer's instructions (" + full + "), which a later `git rebase --continue` or `git cherry-pick --continue` runs; " + gitFixSequencer
	case gitCan(p, "remotes", "branches"):
		return "it writes a remote's definition (" + full + "), which decides where git fetches and pushes; " + gitFixConfig
	case gitCan(p, "refs"):
		return "it writes " + full + " by hand, which moves history without git and around the merge gate; " + gitFixRefs
	case last && gitCan(p, "config", "config.worktree"):
		return "it writes git's configuration (" + full + "), which decides what git runs; " + gitFixConfig
	case last && gitCan(p, "commondir", "gitdir"):
		return "it writes " + full + ", which points git at another git folder; " + gitFixEntry
	case last && gitCan(p, "HEAD", "packed-refs"):
		return "it writes " + full + " by hand, which moves history without git and around the merge gate; " + gitFixRefs
	case last && gitCan(p, "shallow") || len(parts) == 2 && gitCan(p, "info") && gitCan(parts[1], "grafts"):
		return "it writes " + full + ", which changes the commits git sees; " + gitFixShallow
	case remove && gitCan(p, "objects", "logs", "lfs"):
		return "it removes " + full + ", history git keeps; " + gitFixHistory
	}
	return ""
}

// gitWriteWhy is why a content write of abs is refused for what it does in
// a git folder (gitWhy), "" when abs lies in none or the write is free
// there: abs, its real path and where a link at abs leads (gitLinks) are
// each judged, and the first refusal is the answer.
func gitWriteWhy(abs string, globs gitGlobs) string { return gitJudge(abs, globs, false) }

// gitRemoveWhy is gitWriteWhy for a removal.
func gitRemoveWhy(abs string, globs gitGlobs) string { return gitJudge(abs, globs, true) }

func gitJudge(abs string, globs gitGlobs, remove bool) string {
	for _, p := range gitLinks(abs) {
		if parts, ok := gitTailOf(p, globs); ok {
			if why := gitWhy(parts, remove); why != "" {
				return why
			}
		}
	}
	return ""
}

// gitPlaceWhy is why a program that can place an entry it did not create
// (placing) may not place one at abs: anywhere in a git folder, "" else.
func gitPlaceWhy(abs string) string {
	if why := gitWriteWhy(abs, gitShell); why != "" {
		return why
	}
	parts, ok := gitTail(abs, gitShell)
	if !ok {
		return ""
	}
	return "it places an entry it did not create in a git folder (" + strings.Join(append([]string{gitDirName}, parts...), "/") +
		"), where a link or a copied tree can lead a later write, or git itself, to a hook or the configuration; " + gitFixPlace
}

// placing is whether name, run with args, can place an entry it did not
// create as a plain file at its destination (T273): ln, mv and rsync
// always; cp when it keeps links (-P, -d, --no-dereference,
// --preserve=links or --preserve=all, -a), makes links (-l, -s, --link, --symbolic-link) or
// copies a tree (-r, -R, --recursive, --archive).
func placing(name string, args []string) bool {
	switch name {
	case "ln", "mv", "rsync":
		return true
	case "cp":
		if hasFlag(shortFlags(args, "St"), "PdarRls") {
			return true
		}
		// The long options with their values (longs drops the values).
		opts := args
		if dd := slices.Index(opts, "--"); dd >= 0 {
			opts = opts[:dd]
		}
		return slices.ContainsFunc(opts, func(l string) bool {
			if !strings.HasPrefix(l, "--") {
				return false
			}
			k, v, _ := strings.Cut(l, "=")
			switch k {
			case "--no-dereference", "--archive", "--recursive", "--link", "--symbolic-link":
				return true
			case "--preserve":
				// With no value GNU keeps mode, ownership and timestamps, not links.
				return strings.Contains(v, "links") || strings.Contains(v, "all")
			}
			return false
		})
	}
	return false
}

// GitWriteWhy is why the file tools (Edit, Write, NotebookEdit) may not
// write abs, a path as written: what it would change in a git folder
// (gitWhy), "" when it lies in none or the write is free there.
func GitWriteWhy(abs string) string { return gitWriteWhy(abs, gitLiteral) }

// InGitDir is whether abs, as written or by its real path, lies in a git
// folder (a segment named .git).
func InGitDir(abs string) bool {
	_, ok := gitTail(abs, gitLiteral)
	return ok
}

// otherVcs is the segment of abs that names a VCS directory but git's,
// whose folder gitWhy judges, read as globs says, as git's folder is (wide
// in a shell word, by reach in code that expands globs); "" when none does.
func otherVcs(abs string, globs gitGlobs) string {
	for _, p := range []string{abs, project.Realish(abs)} {
		segs := strings.Split(p, string(filepath.Separator))
		for i, seg := range segs {
			for _, d := range VCSDirs {
				if d != gitDirName && namesDir(segs[:i], seg, d, globs) {
					return seg
				}
			}
		}
	}
	return ""
}

// namesDir is whether seg, the segment after the segments above, names
// the folder dir, read as globs says.
func namesDir(above []string, seg, dir string, globs gitGlobs) bool {
	if strings.EqualFold(seg, dir) {
		return true
	}
	if !isGlob(seg) {
		return false
	}
	switch globs {
	case gitShell:
		// `*` does not match a dotfile; a pattern that starts with `.` can.
		return strings.HasPrefix(seg, ".") && segRegex(seg).MatchString(dir)
	case gitCode:
		if strings.EqualFold(plainInstance(seg, ""), dir) || strings.EqualFold(plainInstance(seg, "word"), dir) {
			return true
		}
		// By reach: such a folder lies where the glob would match it.
		return strings.HasPrefix(seg, ".") && segRegex(seg).MatchString(dir) && slices.IndexFunc(above, isGlob) < 0 &&
			project.Exists(filepath.Join(append([]string{string(filepath.Separator)}, append(slices.Clone(above), dir)...)...))
	}
	return false
}
