package ldd

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// A Cleanup is one thing an archived change left behind (T80b, T347): a
// linked worktree with the branch checked out there, a worktree alone, or
// a branch alone. A change is archived when the default branch as fetched
// holds it in the layout's archive directory and not as active (K1).
type Cleanup struct {
	Change   string  `json:"change"`
	Worktree *string `json:"worktree"`
	Branch   *string `json:"branch"`
	// Merged is whether everything in it is on the default branch or is the
	// change's own record: what a main session's start removes (CleanArchived).
	Merged bool `json:"merged"`
	// Left is why it stays, each what removing it would lose; none when Merged.
	Left     []string `json:"left"`
	Commands []string `json:"commands"`
	// into is the default branch; head the commit checked; force that the
	// worktree holds the change's own uncommitted record.
	into, head string
	force      bool
	// off is that ldd.clean_archived is false: no session start removes it.
	off bool
	// local is that the default branch is a local one: with no
	// remote-tracking default ref no session start removes anything (B1).
	local bool
}

var archivedName = lazyregexp.New(`^[0-9]{4}-[0-9]{2}-[0-9]{2}-(.+)$`)

// archivedView is the default branch as fetched (defaultBaseRefs' first:
// origin/HEAD, origin/main, origin/master, main, master) and what it holds:
// the changes archived there and not active there, with their archive
// folders, the names that count as active, and the local branches.
type archivedView struct {
	tip, into string
	// remote is that tip is a remote-tracking ref, the only default branch
	// a removal reads (B1).
	remote   bool
	archived map[string][]string
	active   []string
	heads    []headRef
}

// headRef is a local branch: its commit and the worktree it is checked
// out in ("" when none).
type headRef struct{ name, sha, at string }

func readArchived(g gitReads, root string) (v archivedView, ok bool) {
	refs := []string{"refs/heads/"}
	for _, r := range defaultBaseRefs[:3] {
		refs = append(refs, r[0])
	}
	out, ok := g.git(root, append([]string{"for-each-ref", "--format=%(objectname) %(refname)%00%(worktreepath)%00%(symref:short)"}, refs...)...)
	if !ok {
		return v, false
	}
	sha, symref := map[string]string{}, map[string]string{}
	for _, l := range nonEmpty(out) {
		obj, rest, _ := strings.Cut(l, " ")
		f := strings.Split(rest, "\x00")
		if len(f) != 3 || len(obj) < 40 {
			return v, false
		}
		sha[f[0]], symref[f[0]] = obj, f[2]
		if b, isHead := strings.CutPrefix(f[0], "refs/heads/"); isHead {
			v.heads = append(v.heads, headRef{b, obj, f[1]})
		}
	}
	for _, r := range defaultBaseRefs {
		if s := sha[r[0]]; s != "" {
			// origin/HEAD by the branch it names: origin/main.
			v.tip, v.into = s, cmp.Or(symref[r[0]], r[1])
			v.remote = strings.HasPrefix(r[0], "refs/remotes/")
			break
		}
	}
	lay := layout.For(root)
	changes, archive := lay.ChangesDir()+"/", lay.ArchiveDir()+"/"
	if v.tip == "" {
		return v, false
	}
	tree, ok := g.git(root, "ls-tree", "-z", "-d", "--name-only", v.tip, "--", changes, archive)
	if !ok {
		return v, false
	}
	v.archived = map[string][]string{}
	for _, p := range strings.Split(tree, "\x00") {
		if name, in := strings.CutPrefix(p, archive); in {
			if m := archivedName.FindStringSubmatch(name); m != nil {
				v.archived[m[1]] = append(v.archived[m[1]], p)
			}
		} else if name, in := strings.CutPrefix(p, changes); in && name != "" && name+"/" != strings.TrimPrefix(archive, changes) {
			v.active = append(v.active, name)
		}
	}
	for _, c := range v.active {
		delete(v.archived, c)
	}
	// A change active here and archived there is not active (K6).
	local, _ := activeChanges(root)
	for _, c := range local {
		if _, gone := v.archived[c]; !gone && !slices.Contains(v.active, c) {
			v.active = append(v.active, c)
		}
	}
	return v, true
}

// owner is the archived change branch names: the change's name, a slash
// naming a dash, or ends with it after a slash or a dash (feat/shipping-cost
// names shipping-cost, feat/hold names no `old`), when no longer active
// change is named by BranchChange's rule; never a default branch's name.
func (v archivedView) owner(g gitReads, root, branch string) string {
	if slices.Contains(g.defaultBranches(root), branch) {
		return ""
	}
	dashed, best := strings.ReplaceAll(branch, "/", "-"), ""
	for c := range v.archived {
		if (dashed == c || strings.HasSuffix(dashed, "-"+c)) && len(c) > len(best) {
			best = c
		}
	}
	if best == "" || len(branchNames(branch, v.active)) >= len(best) {
		return ""
	}
	return best
}

var shortSha = lazyregexp.New(`^[0-9a-f]{7,64}$`)

// worktreeChange is the archived change a linked worktree is the change's:
// its branch's, or, when its branch names no change or its HEAD is
// detached, by its directory: <change>, <change>-<sha>, or one in
// <change>-worktrees/.
func (v archivedView) worktreeChange(g gitReads, root string, w vcs.Worktree) string {
	if w.Branch != "" {
		if c := v.owner(g, root, w.Branch); c != "" {
			return c
		}
		if slices.Contains(g.defaultBranches(root), w.Branch) || branchNames(w.Branch, v.active) != "" {
			return ""
		}
	}
	base, parent := filepath.Base(w.Path), filepath.Base(filepath.Dir(w.Path))
	for c := range v.archived {
		if sha, ok := strings.CutPrefix(base, c+"-"); base == c || parent == c+"-worktrees" || ok && shortSha.MatchString(sha) {
			return c
		}
	}
	return ""
}

// ArchivedCleanup is what the archived changes of root's repository left
// behind, each with whether all of it is on the default branch and, when
// not, why it stays: only for a project that is its repository's top
// level. Nested worktrees come before the one holding them. Read-only.
func ArchivedCleanup(root string) []Cleanup { return planCleanup(gitReads{}, root, nil) }

// planCleanup is ArchivedCleanup for a session working in keep: those
// folders' worktrees stay.
func planCleanup(g gitReads, root string, keep []string) []Cleanup {
	if top := vcs.GitTopLevel(root); top == "" || project.Realish(top) != project.Realish(root) {
		return nil
	}
	v, ok := readArchived(g, root)
	if !ok || len(v.archived) == 0 {
		return nil
	}
	worktrees := vcs.LinkedWorktrees(root)
	// The deepest first: a worktree inside another is decided before it.
	slices.SortStableFunc(worktrees, func(a, b vcs.Worktree) int { return len(b.Path) - len(a.Path) })
	var out []Cleanup
	var stays, gone []string
	stashes, _ := g.git(root, "stash", "list", "--format=%gs")
	for _, w := range worktrees {
		c := v.worktreeChange(g, root, w)
		if c == "" || v.startedAfter(g, root, c, w.Head) {
			stays = append(stays, w.Path)
			continue
		}
		item := Cleanup{Change: c, Worktree: new(w.Path), into: v.into, head: w.Head}
		item.Left, item.force = v.worktreeLeft(g, root, w, c, keep, stays, gone)
		item.local = !v.remote
		if w.Branch != "" {
			item.Branch = new(w.Branch)
			item.Left = append(item.Left, stashed(stashes, w.Branch)...)
		}
		if len(item.Left) > 0 {
			stays = append(stays, w.Path)
		} else {
			gone = append(gone, w.Path)
		}
		out = append(out, item)
	}
	for _, h := range v.heads {
		c := v.owner(g, root, h.name)
		if c == "" || v.startedAfter(g, root, c, h.sha) || slices.ContainsFunc(worktrees, func(w vcs.Worktree) bool { return w.Branch == h.name }) {
			continue
		}
		item := Cleanup{Change: c, Branch: new(h.name), into: v.into, head: h.sha, local: !v.remote}
		if h.at != "" {
			item.Left = append(item.Left, "it is checked out in "+typed.Shown(h.at))
		}
		item.Left = append(item.Left, v.notOnDefault(g, root, h.sha, v.own(root, c))...)
		item.Left = append(item.Left, stashed(stashes, h.name)...)
		out = append(out, item)
	}
	off := !CleanArchivedOn()
	for i := range out {
		out[i].off = off
		out[i].Merged = len(out[i].Left) == 0
		out[i].Commands = out[i].commands()
		if out[i].Left == nil {
			out[i].Left = []string{}
		}
	}
	slices.SortStableFunc(out, func(a, b Cleanup) int { return jscompat.Compare(a.Change, b.Change) })
	return out
}

// own is whether p, relative to the top level, is change's own record (its
// folder, its record files, its archive folders on the default branch) or
// CodeGraph's index, which is rebuilt. Engram's and jhon-studio's data are
// work, whatever ToolData says for other readers (B3).
func (v archivedView) own(root, change string) func(string) bool {
	paths := ChangeOwnPaths(root, change)
	for _, a := range v.archived[change] {
		paths[a] = true
	}
	return func(p string) bool {
		return owned(paths, strings.TrimSuffix(p, "/")) || layout.RebuiltToolData(p)
	}
}

// startedAfter is whether head's merge base with the default branch holds
// change's archive already: a branch cut after the archive, a new change
// of the same name, no leftover of it (B4).
func (v archivedView) startedAfter(g gitReads, root, change, head string) bool {
	base, ok := g.git(root, "merge-base", head, v.tip)
	for _, a := range v.archived[change] {
		if _, in := g.git(root, "rev-parse", "--verify", "--quiet", jscompat.Trim(base)+":"+a); ok && head != "" && in {
			return true
		}
	}
	return false
}

// inProgress are the files a worktree's git folder holds while an operation
// waits to be finished there.
var inProgress = [][2]string{{"rebase-merge", "a rebase"}, {"rebase-apply", "a rebase"}, {"MERGE_HEAD", "a merge"},
	{"BISECT_LOG", "a bisect"}, {"CHERRY_PICK_HEAD", "a cherry-pick"}, {"REVERT_HEAD", "a revert"}}

// worktreeLeft is why the worktree w of change stays (K2), and whether
// removing it needs --force for the change's own uncommitted record.
func (v archivedView) worktreeLeft(g gitReads, root string, w vcs.Worktree, change string, keep, stays, gone []string) (why []string, force bool) {
	inside := func(p, dir string) bool {
		p, dir = project.Realish(p), project.Realish(dir)
		return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
	}
	if w.Locked {
		why = append(why, "it is locked (`git worktree unlock` it first)")
	}
	if slices.ContainsFunc(keep, func(k string) bool { return k != "" && inside(k, w.Path) }) {
		why = append(why, "this session works in it")
	}
	for _, s := range stays {
		if s != w.Path && inside(s, w.Path) {
			why = append(why, "the worktree "+typed.Shown(s)+" inside it stays")
		}
	}
	if pid := busy(w.Path); pid > 0 {
		why = append(why, fmt.Sprintf("a process works in it (pid %d)", pid))
	}
	if project.Exists(filepath.Join(w.Path, ".gitmodules")) {
		why = append(why, "it holds submodules, which Jhon does not judge")
	}
	if dir, ok := g.git(w.Path, "rev-parse", "--absolute-git-dir"); ok {
		for _, f := range inProgress {
			if project.Exists(filepath.Join(jscompat.Trim(dir), f[0])) {
				why = append(why, f[1]+" is in progress there")
				break
			}
		}
	}
	ownPath := v.own(root, change)
	// A worktree inside it that goes first is no file of its own.
	own := func(p string) bool {
		return ownPath(p) || slices.Contains(gone, filepath.Join(w.Path, filepath.FromSlash(strings.TrimSuffix(p, "/"))))
	}
	st, ok1 := g.git(w.Path, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none", "--", ":/")
	ig, ok2 := g.git(w.Path, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory", "--", ":/")
	if !ok1 || !ok2 {
		return append(why, "git cannot read its files"), false
	}
	var untracked, modified, ignored []string
	fields := strings.Split(st, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		paths := []string{f[3:]}
		if (f[0] == 'R' || f[0] == 'C') && i+1 < len(fields) {
			i++
			paths = append(paths, fields[i])
		}
		for _, p := range paths {
			switch {
			case own(p):
				force = true
			case f[:2] == "??":
				untracked = append(untracked, p)
			default:
				modified = append(modified, p)
			}
		}
	}
	for _, p := range strings.Split(ig, "\x00") {
		if p != "" && !own(p) {
			ignored = append(ignored, p)
		}
	}
	why = append(why, counted(untracked, "untracked file", " outside the change")...)
	why = append(why, counted(modified, "modified file", " outside the change")...)
	why = append(why, counted(ignored, "ignored file", " git would delete with it")...)
	if w.Head == "" {
		return append(why, "its HEAD has no commit"), force
	}
	why = append(why, v.notOnDefault(g, root, w.Head, ownPath)...)
	return why, force || len(untracked)+len(modified)+len(ignored) > 0
}

// counted is "<n> <noun>s<where> (a, b, c, and 2 more)", or none for no paths.
func counted(paths []string, noun, where string) []string {
	if len(paths) == 0 {
		return nil
	}
	if len(paths) > 1 {
		noun += "s"
	}
	return []string{fmt.Sprintf("%d %s%s (%s)", len(paths), noun, where, shownPaths(paths))}
}

// shownPaths is "a, b, c, and 2 more", each path as typed.Shown shows it.
func shownPaths(paths []string) string {
	shown := make([]string, 0, 4)
	for _, p := range paths[:min(3, len(paths))] {
		shown = append(shown, typed.Shown(p))
	}
	if len(paths) > 3 {
		shown = append(shown, fmt.Sprintf("and %d more", len(paths)-3))
	}
	return strings.Join(shown, ", ")
}

// notOnDefault is none when every path head changed since its merge base
// with the default branch, but own's, holds the default branch's content
// (K2 c), and every path a commit since that base touched is among them
// (B2: a path added then dropped, or changed then put back, is history its
// tip no longer has); else what is not there. A path head did not change
// holds the merge base's content, which the default branch's history
// holds. Not covered, on purpose: an intermediate content of a path whose
// final content is upstream (any squash merge loses it), and commits only
// a reflog holds.
func (v archivedView) notOnDefault(g gitReads, root, head string, own func(string) bool) []string {
	base, ok := g.git(root, "merge-base", head, v.tip)
	if !ok {
		return []string{"it shares no history with " + v.into}
	}
	changed, ok1 := g.git(root, "diff", "--name-only", "--no-renames", "--ignore-submodules=none", "-z", jscompat.Trim(base), head, "--")
	differ, ok2 := g.git(root, "diff", "--name-only", "--no-renames", "--ignore-submodules=none", "-z", head, v.tip, "--")
	touched, ok3 := g.git(root, "log", "--format=", "--name-only", "--no-renames", "-z", jscompat.Trim(base)+".."+head, "--")
	if !ok1 || !ok2 || !ok3 {
		return []string{"git cannot compare it with " + v.into}
	}
	differs, changes := strings.Split(differ, "\x00"), strings.Split(changed, "\x00")
	var bad, gaps []string
	for _, p := range changes {
		if p != "" && !own(p) && slices.Contains(differs, p) {
			bad = append(bad, p)
		}
	}
	for _, p := range strings.Split(touched, "\x00") {
		if p = strings.TrimSpace(p); p != "" && !own(p) && !slices.Contains(changes, p) && !slices.Contains(gaps, p) {
			gaps = append(gaps, p)
		}
	}
	var out []string
	if len(gaps) > 0 {
		out = append(out, "its history holds changes to "+shownPaths(gaps)+" that its tip no longer has")
	}
	if len(bad) == 0 {
		return out
	}
	spec := []string{"log", "--no-merges", "--format=%s", v.tip + ".." + head, "--"}
	for _, p := range bad[:min(20, len(bad))] {
		spec = append(spec, ":(top,literal)"+p)
	}
	subjects, _ := g.git(root, spec...)
	if s := nonEmpty(subjects); len(s) > 0 {
		shown := make([]string, 0, 3)
		for _, x := range s[:min(3, len(s))] {
			shown = append(shown, typed.Shown(x))
		}
		if len(s) > 3 {
			shown = append(shown, fmt.Sprintf("and %d more", len(s)-3))
		}
		n := strconv.Itoa(len(s)) + " commit"
		if len(s) > 1 {
			n += "s"
		}
		return append(out, n+" not on "+v.into+": "+strings.Join(shown, "; "))
	}
	return append(out, counted(bad, "file", " whose content is not on "+v.into)[0])
}

// stashed is a branch's stash entries as a reason to keep it: a stash names
// the branch it was made on (`WIP on <branch>:`, `On <branch>:`).
func stashed(list, branch string) []string {
	n := 0
	for _, l := range nonEmpty(list) {
		if strings.HasPrefix(l, "WIP on "+branch+": ") || strings.HasPrefix(l, "On "+branch+": ") {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%d stash %s made on it (`git stash list`)", n, map[bool]string{true: "entry", false: "entries"}[n == 1])}
}

// busy is a process of this user's other than this one working in dir (its
// current folder inside it), or 0: Linux's /proc, nothing elsewhere.
func busy(dir string) int {
	entries, _ := os.ReadDir("/proc")
	dir = project.Realish(dir)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		if cwd, err := os.Readlink("/proc/" + e.Name() + "/cwd"); err == nil && (cwd == dir || strings.HasPrefix(cwd, dir+"/")) {
			return pid
		}
	}
	return 0
}

// commands are the lines that remove it, each value typed.Word's; none for
// a value that cannot be typed safely, which Note names in words (T308).
func (c Cleanup) commands() []string {
	out := []string{}
	if c.Worktree != nil && typed.Typable(*c.Worktree) {
		out = append(out, c.removeWorktree())
	}
	if c.Branch != nil && typed.Typable(*c.Branch) {
		out = append(out, "git branch -D "+typed.Word(*c.Branch))
	}
	return out
}

func (c Cleanup) removeWorktree() string {
	if c.force {
		return "git worktree remove --force " + typed.Word(*c.Worktree)
	}
	return "git worktree remove " + typed.Word(*c.Worktree)
}

// Note is the cleanup as a `jhon status` note.
func (c Cleanup) Note() string {
	var has []string
	if c.Worktree != nil {
		has = append(has, "its worktree "+typed.Shown(*c.Worktree))
	}
	if c.Branch != nil {
		has = append(has, "its branch "+typed.Shown(*c.Branch))
	}
	what := "it"
	if len(has) > 1 {
		what = "them"
	}
	note := "archived change " + typed.Shown(c.Change) + " still has " + strings.Join(has, " and ")
	switch {
	case c.Merged && c.local:
		note += ", all of it on " + c.into + ": no remote-tracking default branch (origin/HEAD, origin/main, origin/master), so no session start removes " + what
	case c.Merged && c.off:
		note += ", all of it on " + c.into + ": " + CleanArchivedSetting + " is off, so no session start removes " + what
	case c.Merged:
		note += ", all of it on " + c.into + ": the next session start removes " + what
	default:
		note += ", left: " + strings.Join(c.Left, "; ")
	}
	var cmds []string
	if c.Worktree != nil {
		cmds = append(cmds, typed.Code(c.removeWorktree(), *c.Worktree))
	}
	if c.Branch != nil {
		cmds = append(cmds, typed.Code("git branch -D "+typed.Word(*c.Branch), *c.Branch))
	}
	if c.Merged && c.force {
		cmds[0] += " (--force drops its uncommitted edits to the change's own record)"
	}
	if c.Merged && (c.off || c.local) {
		return note + "; remove " + what + " with " + strings.Join(cmds, " and ")
	}
	if c.Merged {
		return note + ", or now " + strings.Join(cmds, " and ")
	}
	return note + "; " + strings.Join(cmds, " and ") + " would remove " + what + " and lose that"
}
