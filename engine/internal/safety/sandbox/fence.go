package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// The fence (T273b, odd/tasks/phase2-guards.md S6, S10): the one rule for
// every folder the sandbox may be opened on that is not its own (the
// project, the caches, the telemetry folder): the owner's
// sandbox.allow_write, a run's --also-write and a $TMPDIR outside /tmp and
// /var/tmp. Its principle: no folder opens where a program started later,
// outside the sandbox, reads code or configuration. By the Unix convention
// a program keeps its startup files, configuration and state in a hidden
// entry (a name that starts with a dot: ~/.bashrc, ~/.config, ~/.local,
// ~/.gitconfig, a tool's ~/.<name>), so a folder with a hidden part in its
// path, as written or where it leads, never opens, whatever the name is;
// the XDG base directories the environment moves elsewhere count as
// hidden. The rest is what the sandbox already kept closed (kept): the
// credentials and sockets it hides, Jhon's own files and the runtimes'
// homes, and PATH folders. The guards' working set asks the same rule
// (workspace.Fence), so a folder the sandbox does not open is outside the
// project for them too.

// xdgHomes are the XDG base directories a program reads its configuration,
// data and state from, by their variables: hidden under the home by
// default, and kept closed wherever the environment moves them.
var xdgHomes = []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"}

// openProblem is OpenProblem uncached: why the sandbox of in does not open folder for writing,
// "" when it may: absolute; not /, the home folder or a folder above it;
// no path the sandbox hides or keeps read-only lies in it or holds it
// (kept); a folder, never a file; no hidden part in its path, as written or
// where it leads; and neither in nor holding an XDG configuration, data or
// state home the environment names. A folder that does not exist yet is
// judged by the path it would have. The reason says why, for the owner.
func openProblem(in Input, folder string) string {
	if !filepath.IsAbs(folder) {
		return "it is not an absolute path"
	}
	f := in.homed(filepath.Clean(folder))
	real := realPath(f, in.Stat)
	home := filepath.Clean(in.Home)
	realHome := realPath(home, in.Stat)
	for _, p := range []string{f, real} {
		if p == string(filepath.Separator) || filepath.IsAbs(home) && (project.Within(home, p) || project.Within(realHome, p)) {
			return "it is /, the home folder or a folder above it, which the sandbox never opens"
		}
	}
	for _, p := range []string{f, real} {
		if why := in.kept(p, false); why != "" {
			return why
		}
	}
	if _, dir, ok := in.Stat(f); ok && !dir {
		return "it is a file, not a folder: the sandbox opens folders only"
	}
	for _, p := range []string{f, real} {
		if part, at := hiddenPart(p, home, realHome); part != "" {
			return "its path has the hidden part " + part + " (" + at + "): a hidden entry is where programs keep their startup files, configuration and state, which a program started later outside the sandbox reads as code or configuration, so the sandbox opens nothing in it"
		}
	}
	for _, name := range xdgHomes {
		x := in.Env[name]
		if !filepath.IsAbs(x) {
			continue
		}
		for _, q := range []string{filepath.Clean(x), realPath(x, in.Stat)} {
			for _, p := range []string{f, real} {
				switch {
				case project.Within(p, q):
					return "it lies in $" + name + " (" + q + "), where programs keep their configuration, data or state, which a program started later outside the sandbox reads: the sandbox opens nothing in it"
				case project.Within(q, p):
					return "it holds $" + name + " (" + q + "), where programs keep their configuration, data or state, which a program started later outside the sandbox reads: pick a folder that holds none"
				}
			}
		}
	}
	return ""
}

// hiddenPart is the first part of p, an absolute clean path, whose name
// starts with a dot, and the path up to it; "" when none does. In the home
// (as written or its real path) only the parts below it count: the home's
// own way is the owner's, as it is for a link (linkOn).
func hiddenPart(p string, homes ...string) (part, at string) {
	cur := string(filepath.Separator)
	rest := strings.TrimPrefix(p, cur)
	for _, h := range homes {
		if filepath.IsAbs(h) && h != cur && project.Within(p, h) && p != h {
			cur, rest = h, strings.TrimPrefix(p, h+string(filepath.Separator))
			break
		}
	}
	for _, seg := range strings.Split(rest, string(filepath.Separator)) {
		if seg == "" {
			continue
		}
		cur = filepath.Join(cur, seg)
		if strings.HasPrefix(seg, ".") {
			return seg, cur
		}
	}
	return "", ""
}

// ClosedFolder is a sandbox.allow_write folder that exists and that the
// fence refuses (OpenProblem): the sandbox does not bind it, and status,
// doctor, `jhon start` and the note on a refused write there say why.
type ClosedFolder struct {
	Folder string `json:"folder"`
	Why    string `json:"why"`
}

// Line is what status, doctor and `jhon start` say of c.
func (c ClosedFolder) Line() string {
	return "sandbox.allow_write names " + c.Folder + ", which the sandbox does not open: " + c.Why + "; the other folders and settings still apply (jhon settings set sandbox.allow_write <folders>,… without it)"
}

// ClosedAllowWrite are the sandbox.allow_write folders of in, each once,
// that exist and that the fence refuses, in the settings' order. One that
// does not exist is MissingAllowWrite's, with the same reason.
func ClosedAllowWrite(in Input) []ClosedFolder {
	var out []ClosedFolder
	seen := map[string]bool{}
	for _, f := range in.AllowWrite {
		if !filepath.IsAbs(f) || seen[filepath.Clean(f)] {
			continue
		}
		seen[filepath.Clean(f)] = true
		if _, _, ok := in.Stat(in.homed(filepath.Clean(f))); !ok {
			continue
		}
		if why := OpenProblem(in, f); why != "" {
			out = append(out, ClosedFolder{Folder: f, Why: why})
		}
	}
	return out
}

// openedAllowWrite are in.AllowWrite's absolute folders the fence lets the
// sandbox open: the ones every rule of the sandbox takes as the owner's
// opened folders (binding, the project's PATH, a repository there).
func (in Input) openedAllowWrite() []string {
	var out []string
	for _, f := range in.AllowWrite {
		if filepath.IsAbs(f) && OpenProblem(in, f) == "" {
			out = append(out, f)
		}
	}
	return out
}

// openedAlsoWrite are in.AlsoWrite's folders the fence lets the sandbox
// open and that exist (`jhon sandbox run` refuses any other before it runs).
func (in Input) openedAlsoWrite() []string {
	var out []string
	for _, f := range in.AlsoWrite {
		if AlsoWriteProblem(in, f) == "" {
			out = append(out, f)
		}
	}
	return out
}

// alsoWriteProblem is AlsoWriteProblem uncached: why `jhon sandbox run --also-write folder` runs
// nothing, "" when the folder may open for the run: a folder that exists,
// that the fence lets open (OpenProblem), and that holds no path the
// sandbox hides or keeps read-only and no PATH folder: the owner's setting
// may hold one, kept closed by its own mount inside or stopping the run
// (KeptProblem), but a one-line opening is the agent's request and holds
// none. A run makes no folder for a one-line opening.
func alsoWriteProblem(in Input, folder string) string {
	if !filepath.IsAbs(folder) {
		return "it is not an absolute path"
	}
	f := in.homed(filepath.Clean(folder))
	if _, dir, ok := in.Stat(f); !ok {
		return "it does not exist, and --also-write opens only a folder that exists"
	} else if !dir {
		return "it is a file, not a folder: the sandbox opens folders only"
	}
	if why := OpenProblem(in, folder); why != "" {
		return why
	}
	for _, p := range []string{f, realPath(f, in.Stat)} {
		if why := in.kept(p, true); why != "" {
			return why
		}
	}
	// A folder the owner himself cannot write (/etc, /srv) opens nothing:
	// the sandbox never gives more than he has.
	if real := realPath(f, in.Stat); in.UserWrites != nil && !in.UserWrites(real) {
		return "the user cannot write " + real + " outside the sandbox either"
	}
	return ""
}

// OpeningFor is the folder a run of in opens (--also-write) so that a
// write to target, an absolute path, lands (T273b): the real path of the
// nearest folder above target that exists, and nothing above it, when the
// sandbox does not make target writable already and AlsoWriteProblem lets
// that folder open. "" when target is writable already (why ""), or with
// why when the folder may not open: the line then runs as before and the
// write fails in the sandbox with its note.
func OpeningFor(in Input, target string) (folder, why string) {
	if !filepath.IsAbs(target) {
		return "", "it is not an absolute path"
	}
	t := in.homed(filepath.Clean(target))
	mounts, _ := layout(in, true)
	if m := innermost(mounts, realPath(t, in.Stat)); m != nil && m.kind == write {
		return "", ""
	}
	near := filepath.Dir(t)
	for {
		if _, dir, ok := in.Stat(near); ok {
			if !dir {
				return "", near + " is a file, not a folder"
			}
			break
		}
		if filepath.Dir(near) == near {
			return "", "no folder above it exists"
		}
		near = filepath.Dir(near)
	}
	real, _, _ := in.Stat(near)
	// The fence's principle for the target too (B1): a hidden part below
	// the folder that would open (.pi/…, .claude/…, .mcp.json, any dot
	// name) is where a program started later reads code or configuration,
	// so nothing opens for it.
	for _, p := range [][2]string{{t, near}, {realPath(t, in.Stat), real}} {
		if part, at := hiddenPart(p[0], p[1]); part != "" && p[0] != p[1] && project.Within(p[0], p[1]) {
			return "", "its path has the hidden part " + part + " (" + at + ") below " + p[1] + ", where a program started later outside the sandbox reads code or configuration, so nothing opens for it"
		}
	}
	if why := AlsoWriteProblem(in, real); why != "" {
		return "", why
	}
	return real, ""
}

// MadeMountPoints are the empty read-only folders a run of in makes as
// mount points for a missing .claude or .pi of a repository top in an
// opened folder (T273b, B1) that do not exist now: what the run removes
// again when it ends (RemoveMadeMountPoints).
//
// It reads no layout: every folder the layout makes for a run (a top that
// is itself an --also-write folder and no sandbox.allow_write one, a main
// checkout and no project top, its .claude or .pi missing and reached
// through no link) is among them; one the layout then does not mount is
// never made, and its removal finds nothing to remove.
func MadeMountPoints(in Input) []string {
	if len(in.AlsoWrite) == 0 || in.NoMadeMounts {
		return nil
	}
	project := in.hookTops()
	var out []string
	for _, o := range in.openedTops() {
		if !o.line || o.standing || slices.Contains(project, o.top) {
			continue
		}
		if _, dir, ok := in.Stat(filepath.Join(o.top, ".git")); !ok || !dir || in.linkOn(filepath.Join(o.top, ".git")) != "" {
			continue
		}
		for _, name := range []string{".claude", ".pi"} {
			if p := filepath.Join(o.top, name); in.linkOn(p) == "" && !in.exists(p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// RemoveMadeMountPoints removes each of folders (MadeMountPoints' before
// the run) that is a folder, no link, and empty now: one that held
// anything, or that existed before the run, is never removed.
func RemoveMadeMountPoints(folders []string) {
	for _, f := range folders {
		if fi, err := os.Lstat(f); err == nil && fi.IsDir() {
			// os.Remove takes only an empty folder (rmdir).
			_ = os.Remove(f)
		}
	}
}

// openedTop is a git repository's top an opened folder holds (itself, or a
// folder directly in it), and whether a one-line opening (--also-write)
// holds it, where its git folder stays read-only too. standing is a top
// that is itself a sandbox.allow_write folder, line one that is itself an
// --also-write folder: only those take a mount point for a missing .claude
// or .pi (layout), left in place for the standing setting, made and
// removed again for the one line; a top directly inside an opened folder
// takes none, so no run creates or removes entries in it.
type openedTop struct {
	top                     string
	oneLine, standing, line bool
}

// openedTopsNow is openedTops read anew: the repository tops the folders the owner opened
// (sandbox.allow_write) and a run opened (--also-write) hold: each folder
// that has a .git entry, and each folder directly in it that has one
// (in.Entries; none without it), each once, by its real path. A deeper
// repository is not looked for.
func (in Input) openedTopsNow() []openedTop {
	var out []openedTop
	add := func(top string, oneLine, itself bool) {
		i := slices.IndexFunc(out, func(o openedTop) bool { return o.top == top })
		if i < 0 {
			out, i = append(out, openedTop{top: top}), len(out)
		}
		out[i].oneLine = out[i].oneLine || oneLine
		out[i].standing = out[i].standing || itself && !oneLine
		out[i].line = out[i].line || itself && oneLine
	}
	look := func(folder string, oneLine bool) {
		f := in.homed(filepath.Clean(folder))
		real, dir, ok := in.Stat(f)
		if !ok || !dir || in.linkOn(f) != "" {
			return
		}
		if in.exists(filepath.Join(real, ".git")) {
			add(real, oneLine, true)
		}
		if in.Entries == nil {
			return
		}
		for _, name := range in.Entries(real) {
			c := filepath.Join(real, name)
			if _, isDir, ok := in.Stat(c); !ok || !isDir || in.linkOn(c) != "" {
				continue
			}
			if in.exists(filepath.Join(c, ".git")) {
				add(c, oneLine, false)
			}
		}
	}
	for _, f := range in.openedAllowWrite() {
		look(f, false)
	}
	for _, f := range in.openedAlsoWrite() {
		look(f, true)
	}
	return out
}

// exists is whether p is there, as itself (a dangling link too).
func (in Input) exists(p string) bool {
	if in.Lstat != nil {
		_, _, ok := in.Lstat(p)
		return ok
	}
	_, _, ok := in.Stat(p)
	return ok
}

// gitNote is what a write refused in the git folder of a repository a
// one-line opening holds says (T273b): read-only for that line.
const gitNote = "the git folder of a repository that a folder opened for this one line (--also-write) holds, read-only for that line: a one-line opening is the agent's request, so it opens the folder's files and not the repository's history, hooks or configuration; sandbox.allow_write, the owner's standing act, opens a repository with its .git; that is a stop: tell the owner the path and why, never write it elsewhere"

// diskEntries is Input.Entries on this machine's disk: the names in dir,
// at most 4096, none when it cannot be read.
func diskEntries(dir string) []string {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, _ := f.Readdirnames(4096)
	slices.Sort(names)
	return names
}

// fenceMemo keeps the fence's answers for one Input (Here, Current): a run
// asks them for every layout it reads, about a dozen, and each answer reads
// the disk through every path the sandbox keeps closed (T273b, S9). It is
// the same remembering as the Input's Stat (remembered): Fresh drops it, so
// a check that must read the disk anew does.
type fenceMemo struct {
	mu         sync.Mutex
	open, also map[string]string
	tops       map[string][]openedTop
}

func newFenceMemo() *fenceMemo {
	return &fenceMemo{open: map[string]string{}, also: map[string]string{}, tops: map[string][]openedTop{}}
}

// OpenProblem is why the sandbox of in does not open folder for writing,
// "" when it may: absolute; not /, the home folder or a folder above it;
// no path the sandbox hides or keeps read-only lies in it or holds it
// (kept); a folder, never a file; no hidden part in its path, as written or
// where it leads; and neither in nor holding an XDG configuration, data or
// state home the environment names. A folder that does not exist yet is
// judged by the path it would have. The reason says why, for the owner.
// An Input with a memo (Here, Current) answers each folder once.
func OpenProblem(in Input, folder string) string {
	if in.memo == nil {
		return openProblem(in, folder)
	}
	in.memo.mu.Lock()
	why, ok := in.memo.open[folder]
	in.memo.mu.Unlock()
	if !ok {
		why = openProblem(in, folder)
		in.memo.mu.Lock()
		in.memo.open[folder] = why
		in.memo.mu.Unlock()
	}
	return why
}

// AlsoWriteProblem is why `jhon sandbox run --also-write folder` runs
// nothing, "" when the folder may open for the run: a folder that exists,
// that the fence lets open (OpenProblem), that holds no path the sandbox
// hides or keeps read-only and no PATH folder (the owner's setting may hold
// one, kept closed by its own mount inside or stopping the run,
// KeptProblem; a one-line opening is the agent's request and holds none),
// and one this user can write outside the sandbox. A run makes no folder
// for a one-line opening. An Input with a memo answers each folder once.
func AlsoWriteProblem(in Input, folder string) string {
	if in.memo == nil {
		return alsoWriteProblem(in, folder)
	}
	in.memo.mu.Lock()
	why, ok := in.memo.also[folder]
	in.memo.mu.Unlock()
	if !ok {
		why = alsoWriteProblem(in, folder)
		in.memo.mu.Lock()
		in.memo.also[folder] = why
		in.memo.mu.Unlock()
	}
	return why
}

// openedTops are the repository tops the folders the owner opened
// (sandbox.allow_write) and a run opened (--also-write) hold: each folder
// that has a .git entry, and each folder directly in it that has one
// (in.Entries; none without it), each once, by its real path. A deeper
// repository is not looked for. An Input with a memo reads them once.
func (in Input) openedTops() []openedTop {
	if in.memo == nil {
		return in.openedTopsNow()
	}
	// The tops depend on the folders opened, which a caller may set after
	// the Input was read (--also-write): they are part of the key.
	key := strings.Join(in.AllowWrite, "\x00") + "\x01" + strings.Join(in.AlsoWrite, "\x00")
	in.memo.mu.Lock()
	tops, ok := in.memo.tops[key]
	in.memo.mu.Unlock()
	if !ok {
		tops = in.openedTopsNow()
		in.memo.mu.Lock()
		in.memo.tops[key] = tops
		in.memo.mu.Unlock()
	}
	return slices.Clone(tops)
}
