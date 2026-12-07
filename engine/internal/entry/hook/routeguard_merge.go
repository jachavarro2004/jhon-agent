package hook

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// mergeGate is why command, run from cwd in a session rooted at top, may
// not run, "" when it may (T219): it moves the default branch of a
// repository under LDD (ldd.DefaultBranches: main, master, origin/HEAD's)
// to a commit no ready `jhon deliver check <change> --action merge` on
// record covers (ldd.MergeChecked). The line is read before it runs, so a
// check on the same line never counts. A move is:
//   - a fetch or a push to `.` or a local path whose refspec writes the
//     default branch (`+`, refs/heads/, several refspecs, `--`), and a fetch
//     of it from a remote that is not its upstream's;
//   - `update-ref` of refs/heads/<default>, or of HEAD while on it, given
//     as arguments or as `--stdin` lines; `symbolic-ref refs/heads/<default>`;
//   - `branch` creating, forcing (-f), renaming (-m, -M) or copying (-c, -C)
//     onto it; `checkout -b|-B`, `switch -c|-C` and `worktree add -b|-B` of it;
//   - `merge`, `pull`, `reset <rev>` or `rebase` while on it (or after a
//     checkout or a switch to it earlier in the line), and `rebase <x> <it>`;
//   - a write or a deletion of the default branch's remote-tracking refs,
//     which the change's base is read from, or of where its remote fetches
//     from (routeguard_tracking.go, T318).
//
// Each program is read where it runs, as the safety guard reads the line
// (guard.Targets: a cd, git -C, sh -c, env, a variable the line assigns),
// with `jhon sandbox run -- <command>` and a git alias read as what they
// run. It allows a move to a commit the branch already holds and an update
// from its own upstream (the tip of refs/remotes/<its remote>/<it>, @{u},
// a pull or a fetch from its remote, FETCH_HEAD while the line's last fetch
// was of it). It fails closed: a refspec, a destination, a revision or
// input it cannot read is refused, and a program it cannot place runs at
// top with its branch unknown, as on the default. A repository without
// LDD's layout is not judged.
func mergeGate(command, cwd, top string) string {
	w := &mergeWalk{top: top, cwd: cwd, line: command, on: map[string]string{}, fetchHead: map[string]*fetched{},
		defaults: map[string][]string{}, gated: map[string]bool{}}
	ps, err := shellparse.JudgeString(command, nil, nil, shellparse.Opts{})
	if err != nil {
		if top != "" && w.isGated(top) {
			return w.codeWhy(top, command, command, "the line cannot be read")
		}
		return ""
	}
	want := 0
	for _, p := range ps {
		if mayMove(p) {
			want++
		}
	}
	if want == 0 {
		return ""
	}
	placed := 0
	for _, t := range guard.Targets(command, cwd) {
		if mayMove(t.Program) {
			placed++
		}
		if why := w.placed(t, 0); why != "" {
			return why
		}
	}
	// A program the walk did not reach runs at the session's root, unplaced.
	if placed < want {
		for _, p := range ps {
			if why := w.program(p, top, true, 0); why != "" {
				return why
			}
		}
	}
	return ""
}

// mayMove is whether p may move a branch: git, a program the reader cannot
// name, `jhon sandbox run`, or code and input it cannot see.
func mayMove(p shellparse.Program) bool {
	if len(p.Argv) == 0 {
		return false
	}
	return p.Name == "git" || p.Name == "jhon" || p.Name == "gh" || unnamed.MatchString(p.Argv[0]) || p.Code != nil || p.StdinOpaque != ""
}

// mergeWalk is what the line has done so far, per repository root: the
// branch a checkout or a switch left it on ("?" when unknown), and what
// the line's last fetch left in FETCH_HEAD.
type mergeWalk struct {
	top, cwd, line string
	on             map[string]string
	fetchHead      map[string]*fetched
	defaults       map[string][]string
	gated          map[string]bool
	// remotes is judgedRemotes per root, and config remoteConfig, read once
	// a hook run (T318).
	remotes map[string][]string
	config  map[string][][2]string
}

// fetched is what a fetch left in FETCH_HEAD for a merge: the default
// branch's own upstream, or revisions read in dir; nil when the guard
// cannot tell.
type fetched struct {
	upstream bool
	revs     []string
	dir      string
}

// placed judges t, a program the walk placed in its repository.
func (w *mergeWalk) placed(t guard.Target, depth int) string {
	root, lost := t.Root, t.Root == guard.UnknownRoot
	if lost {
		root = w.top
	}
	return w.program(t.Program, root, lost, depth)
}

// program judges p, run in the repository at root; lost is whether the
// walk lost where it runs.
func (w *mergeWalk) program(p shellparse.Program, root string, lost bool, depth int) string {
	if len(p.Argv) == 0 || root == "" || depth > 8 || !w.isGated(root) {
		return ""
	}
	form := strings.Join(p.Argv, " ")
	if p.Code != nil || p.StdinOpaque != "" {
		text := form
		if p.Code != nil {
			text += "\n" + *p.Code
		}
		if p.Raw != nil {
			text += "\n" + *p.Raw
		}
		return w.codeWhy(root, form, text, "its code or input is not read")
	}
	switch {
	case unnamed.MatchString(p.Argv[0]) || p.Name == "git":
		// A program the reader cannot name may be git.
		return w.git(p, p.Argv[1:], form, root, lost, depth)
	case p.Name == "gh":
		// A pull request merged on its host moves the default branch there (T272).
		return w.gh(p, form, root)
	case p.Name == "jhon":
		inner, ok := sandboxCommand(p.Argv[1:])
		if !ok {
			return ""
		}
		line := w.line
		w.line = inner
		defer func() { w.line = line }()
		for _, t := range guard.Targets(inner, root) {
			if lost && t.Root != guard.UnknownRoot {
				t.Root = guard.UnknownRoot
			}
			if why := w.placed(t, depth+1); why != "" {
				return why
			}
		}
	}
	return ""
}

// sandboxCommand is the command `jhon sandbox run [options] -- <command>`
// runs, its words quoted back into one line.
func sandboxCommand(args []string) (string, bool) {
	var subs []string
	for i, a := range args {
		if a == "--" {
			if len(subs) < 2 || subs[0] != "sandbox" || subs[1] != "run" || i+1 >= len(args) {
				return "", false
			}
			return strings.Join(quoteAll(args[i+1:]), " "), true
		}
		if !strings.HasPrefix(a, "-") && len(subs) < 2 {
			subs = append(subs, a)
		}
	}
	return "", false
}

// feedOf is what p reads on its standard input, as the line it came from
// gives it (shellparse.StdinOf: a literal echo or printf it is piped from, a
// here-string, a heredoc); nil when it reads none the reader can name.
func (w *mergeWalk) feedOf(p shellparse.Program) *shellparse.Feed {
	if p.Raw == nil {
		return nil
	}
	src := w.line
	if p.Script != nil {
		src = *p.Script
	}
	cmds, err := shellparse.Parse(src)
	if err != nil {
		return nil
	}
	for _, c := range cmds {
		if c.Raw == *p.Raw {
			return shellparse.StdinOf(c)
		}
	}
	return nil
}

// gitBuiltins are git commands a repository alias cannot shadow, read
// without asking git for one.
var gitBuiltins = map[string]bool{"status": true, "log": true, "diff": true, "show": true, "add": true, "commit": true, "rev-parse": true,
	"ls-files": true, "grep": true, "blame": true, "stash": true, "tag": true, "remote": true, "config": true, "worktree": true, "reset": true,
	"restore": true, "rebase": true, "cherry-pick": true, "revert": true, "init": true, "clone": true, "mv": true, "rm": true, "describe": true,
	"shortlog": true, "for-each-ref": true, "cat-file": true, "ls-tree": true, "symbolic-ref": true, "merge-base": true, "clean": true,
	"apply": true, "am": true, "format-patch": true, "notes": true, "reflog": true, "gc": true, "bisect": true, "submodule": true,
	"sparse-checkout": true, "version": true, "help": true, "rev-list": true, "show-ref": true, "branch": true, "checkout": true,
	"switch": true, "merge": true, "pull": true, "fetch": true, "push": true, "update-ref": true}

// git judges a git command line, args after `git`; p is the program.
func (w *mergeWalk) git(p shellparse.Program, args []string, form, root string, lost bool, depth int) string {
	g := shellparse.GitParts(args)
	if g.Sub == "" || slices.Contains(g.Globals, "--help") || slices.Contains(g.Globals, "-h") || slices.Contains(g.Rest, "--help") {
		return ""
	}
	if unnamed.MatchString(g.Sub) {
		if w.mentionsMove(root, "git "+strings.Join(g.Rest, " ")) || slices.ContainsFunc(g.Rest, func(a string) bool { return w.isDefault(root, a) }) {
			return w.unknown(root, form, w.defaultOf(root), "its subcommand is not written out", "")
		}
		if w.mentionsTracking(root, "git "+strings.Join(g.Rest, " ")) {
			return w.trackingUnknown(root, form, "its subcommand is not written out")
		}
		return ""
	}
	// An alias the line defines (-c alias.X=...) or the repository's, read as what it runs.
	def, aliased := "", false
	for _, c := range g.Configs {
		if name, value, _ := strings.Cut(c, "="); strings.EqualFold(name, "alias."+g.Sub) {
			def, aliased = value, true
		}
	}
	if !aliased && !gitBuiltins[g.Sub] {
		def, aliased = project.ReadGit(root, "config", "--get", "alias."+g.Sub)
	}
	if aliased {
		if unnamed.MatchString(def) || depth > 8 {
			return w.codeWhy(root, form, "git "+def+" "+strings.Join(g.Rest, " "), "its alias is not written out")
		}
		if body, ok := strings.CutPrefix(strings.TrimSpace(def), "!"); ok {
			ps, err := shellparse.JudgeString(body+" "+strings.Join(quoteAll(g.Rest), " "), nil, nil, shellparse.Opts{})
			if err != nil {
				return w.unknown(root, form, w.defaultOf(root), "its alias cannot be read", "")
			}
			for _, q := range ps {
				if why := w.program(q, root, lost, depth+1); why != "" {
					return why
				}
			}
			return ""
		}
		expanded := append(append(slices.Clone(g.Globals), shellparse.Words(def)...), g.Rest...)
		return w.git(p, expanded, form, root, lost, depth+1)
	}
	// A -c that changes where a remote fetches from, what it writes, or the
	// default branch's upstream; a variable that decides where a fetch
	// comes from; `push -u`, which sets an upstream (T318).
	if why := w.configOverride(g, form, root); why != "" {
		return why
	}
	if why := w.sourceWhy(p, g, form, root); why != "" {
		return why
	}
	if g.Sub == "push" {
		if a := parseGit(g.Rest, "o", "--repo", "--push-option", "--receive-pack", "--exec"); a.has("-u", "--set-upstream") && len(a.ops) > 0 {
			if why := w.upstreamPushed(root, form, a.ops[0], a.ops[1:]); why != "" {
				return why
			}
		}
	}
	switch g.Sub {
	case "remote":
		return w.remote(g, form, root)
	case "config":
		return w.configTracking(g, form, root)
	case "fetch", "pull":
		return w.fetch(g, form, root, lost)
	case "push":
		return w.push(g, form, root)
	case "update-ref":
		return w.updateRef(p, g, form, root, lost)
	case "symbolic-ref":
		return w.symbolicRef(g, form, root, lost)
	case "branch":
		return w.branch(g, form, root, lost)
	case "checkout", "switch":
		return w.checkout(g, form, root, lost)
	case "worktree":
		return w.worktreeAdd(g, form, root, lost)
	case "merge":
		return w.merge(g, form, root, lost)
	case "reset":
		return w.reset(g, form, root, lost)
	case "rebase":
		return w.rebase(g, form, root, lost)
	}
	return ""
}

func quoteAll(words []string) []string {
	out := make([]string, len(words))
	for i, x := range words {
		out[i] = shellQuote(x)
	}
	return out
}

// gitArgs are a subcommand's arguments split: its operands, each option
// with the values it was given, and where `--` stood among the operands
// (-1 when it did not).
type gitArgs struct {
	ops    []string
	opts   map[string][]string
	dashed int
}

func (a gitArgs) has(names ...string) bool {
	return slices.ContainsFunc(names, func(n string) bool { _, ok := a.opts[n]; return ok })
}

// value is the last value given to any of names.
func (a gitArgs) value(names ...string) (string, bool) {
	v, found := "", false
	for _, n := range names {
		if vs, ok := a.opts[n]; ok && len(vs) > 0 {
			v, found = vs[len(vs)-1], true
		}
	}
	return v, found
}

// parseGit splits args: short options in letters and long ones in long
// take a value, attached or as the next word.
func parseGit(args []string, letters string, long ...string) gitArgs {
	a := gitArgs{opts: map[string][]string{}, dashed: -1}
	for k := 0; k < len(args); k++ {
		x := args[k]
		switch {
		case x == "--":
			a.dashed = len(a.ops)
			a.ops = append(a.ops, args[k+1:]...)
			return a
		case strings.HasPrefix(x, "--"):
			name, value, attached := strings.Cut(x, "=")
			if slices.Contains(long, name) && !attached && k+1 < len(args) {
				k++
				value = args[k]
			}
			a.opts[name] = append(a.opts[name], value)
		case strings.HasPrefix(x, "-") && len(x) > 1:
			for i := 1; i < len(x); i++ {
				c := string(x[i])
				if !strings.Contains(letters, c) {
					a.opts["-"+c] = append(a.opts["-"+c], "")
					continue
				}
				value := x[i+1:]
				if value == "" && k+1 < len(args) {
					k++
					value = args[k]
				}
				a.opts["-"+c] = append(a.opts["-"+c], value)
				break
			}
		default:
			a.ops = append(a.ops, x)
		}
	}
	return a
}

// fetch judges `git fetch` and `git pull`: a refspec that writes the
// default branch, what the fetch leaves in FETCH_HEAD, and for a pull what
// it merges into the branch it is on.
func (w *mergeWalk) fetch(g shellparse.Git, form, root string, lost bool) string {
	a := parseGit(g.Rest, "jos", "--depth", "--deepen", "--shallow-since", "--shallow-exclude", "--jobs", "--upload-pack",
		"--refmap", "--server-option", "--negotiation-tip", "--filter", "--recurse-submodules-default", "--submodule-prefix",
		"--strategy", "--strategy-option", "--cleanup")
	if a.has("--stdin") {
		return w.unknown(root, form, w.defaultOf(root), "it reads its refspecs from its input", "")
	}
	if why := w.fetchTracking(a, form, root); why != "" {
		return why
	}
	if a.has("--all", "--multiple") {
		w.fetchHead[root] = nil
		return ""
	}
	repo := ""
	if len(a.ops) > 0 {
		repo = a.ops[0]
	}
	specs := slices.Clone(a.ops[min(1, len(a.ops)):])
	if refmaps, ok := a.opts["--refmap"]; ok {
		specs = append(specs, refmaps...)
	}
	for _, c := range g.Configs {
		if name, value, _ := strings.Cut(c, "="); strings.HasPrefix(strings.ToLower(name), "remote.") && strings.HasSuffix(strings.ToLower(name), ".fetch") {
			specs = append(specs, value)
		}
	}
	// A pull merges into the branch it is on: is it the default one?
	cur, known := w.current(root, lost)
	onDefault := !known || w.isDefault(root, cur)
	branch := cur
	if !known {
		branch = w.defaultOf(root)
	}
	if unnamed.MatchString(repo) {
		w.fetchHead[root] = nil
		if g.Sub == "pull" && onDefault || slices.ContainsFunc(specs, func(s string) bool { return strings.Contains(s, ":") || unnamed.MatchString(s) }) {
			return w.unknown(root, form, branch, "the repository it fetches from is not written out", "")
		}
		return ""
	}
	dir, local := w.localRepo(root, repo)
	var srcs []string
	for k := 0; k < len(specs); k++ {
		if specs[k] == "tag" {
			k++
			continue
		}
		if unnamed.MatchString(specs[k]) {
			return w.unknown(root, form, branch, "its refspec `"+specs[k]+"` is not written out", "")
		}
		src, dst, mapped := strings.Cut(strings.TrimPrefix(specs[k], "+"), ":")
		if src == "" {
			src = "HEAD"
		}
		srcs = append(srcs, src)
		if !mapped {
			continue
		}
		to, why := w.defaultDest(root, dst)
		switch {
		case to == "":
		case why != "":
			return w.unknown(root, form, to, why, src)
		case local:
			if why := w.judge(root, form, to, src, dir, moveHeld); why != "" {
				return why
			}
		case !w.ownUpstream(root, to, repo, src):
			return w.unknown(root, form, to, "it fetches `"+src+"` from "+repo+", which the guard does not read before it runs and which is not "+to+"'s upstream", src)
		}
	}
	// What the fetch leaves in FETCH_HEAD for a merge.
	switch {
	case local && len(srcs) == 0:
		w.fetchHead[root] = &fetched{revs: []string{"HEAD"}, dir: dir}
	case local:
		w.fetchHead[root] = &fetched{revs: srcs, dir: dir}
	case len(srcs) > 0:
		w.fetchHead[root] = nil
		if !slices.ContainsFunc(srcs, func(s string) bool { return !w.ownUpstream(root, defaultNamed(s), repo, s) }) {
			w.fetchHead[root] = &fetched{upstream: true}
		}
	default:
		// No refspec: the branch's own upstream, when it fetches from its remote.
		w.fetchHead[root] = nil
		if remote, merge := w.upstreamOf(root, cur); known && remote != "" && (repo == "" || repo == remote) && w.ownUpstream(root, defaultNamed(merge), remote, merge) {
			w.fetchHead[root] = &fetched{upstream: true}
		}
	}
	if g.Sub == "fetch" || !onDefault || repo == "" {
		return ""
	}
	if local {
		if len(srcs) == 0 {
			srcs = []string{"HEAD"}
		}
		for _, src := range srcs {
			if why := w.judge(root, form, branch, src, dir, moveHeld); why != "" {
				return why
			}
		}
		return ""
	}
	for _, src := range srcs {
		if !w.ownUpstream(root, branch, repo, src) {
			return w.unknown(root, form, branch, "it pulls `"+src+"` from "+repo+", which the guard does not read before it runs and which is not "+branch+"'s upstream", src)
		}
	}
	return ""
}

// defaultNamed is the branch a remote's ref names: refs/heads/ and heads/
// taken off.
func defaultNamed(src string) string {
	return strings.TrimPrefix(strings.TrimPrefix(src, "refs/heads/"), "heads/")
}

// ownUpstream is whether src, fetched from remote, is branch's own
// upstream: branch is a default one, remote is its upstream's remote
// (branch.<branch>.remote), and src names branch (or the remote's HEAD).
func (w *mergeWalk) ownUpstream(root, branch, remote, src string) bool {
	if !w.isDefault(root, branch) || remote == "" {
		return false
	}
	own, _ := project.ReadGit(root, "config", "--get", "branch."+branch+".remote")
	if own == "" {
		own = "origin"
	}
	return own == remote && (src == "HEAD" || defaultNamed(src) == branch)
}

// upstreamOf is the remote and the ref branch's upstream names.
func (w *mergeWalk) upstreamOf(root, branch string) (remote, merge string) {
	if branch == "" {
		return "", ""
	}
	remote, _ = project.ReadGit(root, "config", "--get", "branch."+branch+".remote")
	merge, _ = project.ReadGit(root, "config", "--get", "branch."+branch+".merge")
	return remote, merge
}

// push judges `git push` to `.` or a local path; a push to a remote is the
// safety guard's to ask.
func (w *mergeWalk) push(g shellparse.Git, form, root string) string {
	a := parseGit(g.Rest, "o", "--repo", "--push-option", "--receive-pack", "--exec")
	if len(a.ops) < 2 {
		return w.pushUpstream(a, form, root)
	}
	repo := a.ops[0]
	// A push to a repository the guard cannot name may be a local one.
	somewhere := unnamed.MatchString(repo)
	if _, local := w.localRepo(root, repo); !local && !somewhere {
		return w.pushRemote(a, form, root)
	}
	for _, spec := range a.ops[1:] {
		if unnamed.MatchString(spec) {
			return w.unknown(root, form, w.defaultOf(root), "its refspec `"+spec+"` is not written out", "")
		}
		src, dst, mapped := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		if !mapped {
			dst = src
		}
		if src == "" {
			continue
		}
		if why := w.pushTracking(root, form, repo, src, dst, somewhere); why != "" {
			return why
		}
		branch, why := w.defaultDest(root, dst)
		if branch == "" {
			continue
		}
		if somewhere {
			why = "the repository it pushes to is not written out"
		}
		if why != "" {
			return w.unknown(root, form, branch, why, src)
		}
		if why := w.judge(root, form, branch, src, root, moveHeld); why != "" {
			return why
		}
	}
	return ""
}

// pushRemote judges `git push <remote> <refspec>...` (T272): a refspec
// whose destination is a default branch moves it on the remote, which the
// merge gate holds as it holds a local move: to a commit the default branch
// or its remote-tracking branch already holds, or one a ready merge check
// covers. A deletion is the safety guard's.
func (w *mergeWalk) pushRemote(a gitArgs, form, root string) string {
	if a.has("--all", "--mirror", "--tags", "-d", "--delete", "--dry-run", "-n") {
		return ""
	}
	for _, spec := range a.ops[1:] {
		if unnamed.MatchString(spec) {
			return w.unknown(root, form, w.defaultOf(root), "its refspec `"+spec+"` is not written out", "")
		}
		src, dst, mapped := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		if !mapped {
			dst = src
		}
		if src == "" {
			continue
		}
		branch, why := w.defaultDest(root, dst)
		if branch == "" {
			continue
		}
		if why != "" {
			return w.unknown(root, form, branch, why, src)
		}
		if why := w.judgePushed(root, form, branch, src); why != "" {
			return why
		}
	}
	return ""
}

// pushUpstream judges a `git push` that names no refspec: it pushes the
// branch it is on to its upstream, which moves a default branch when that
// upstream is one and the branch is another.
func (w *mergeWalk) pushUpstream(a gitArgs, form, root string) string {
	if a.has("--all", "--mirror", "--tags", "-d", "--delete", "--dry-run", "-n") {
		return ""
	}
	cur, known := w.current(root, false)
	if !known || cur == "" || w.isDefault(root, cur) {
		return ""
	}
	_, merge := w.upstreamOf(root, cur)
	if branch := defaultNamed(merge); merge != "" && w.isDefault(root, branch) {
		return w.judgePushed(root, form, branch, "refs/heads/"+cur)
	}
	return ""
}

// judgePushed is why pushing src to the default branch on a remote is
// refused: allowed when the default branch, or its remote-tracking branch,
// already holds the commit, or a ready merge check covers it.
func (w *mergeWalk) judgePushed(root, form, branch, src string) string {
	if unnamed.MatchString(src) {
		return w.unknown(root, form, branch, "the revision it pushes is not written out", "")
	}
	rev := w.inLine(root, src)
	commit, ok := project.ReadGit(root, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if !ok {
		return w.unknown(root, form, branch, "`"+src+"` names no commit in "+root, "")
	}
	if w.heldByDefault(root, commit) || ldd.MergeChecked(root, commit) {
		return ""
	}
	source, confirmed := w.branchPushed(root, rev, commit)
	if !confirmed {
		return w.refusal(form, branch, commit, mergeChangeName(source))
	}
	return w.branchRefusal(form, branch, commit, root, source)
}

// branchPushed is the source branch used for advice, empty when not known.
func (w *mergeWalk) branchPushed(root, rev, commit string) (string, bool) {
	if b := namedBranch(root, rev); b != "" {
		return b, true
	}
	names, _ := project.ReadGit(root, "for-each-ref", "--points-at", commit, "--format=%(refname:short)", "refs/heads/")
	for _, b := range nonEmptyLines(names) {
		if !w.isDefault(root, b) {
			return b, !strings.Contains(names, "\n")
		}
	}
	if strings.HasPrefix(rev, "HEAD") {
		if b, _ := project.ReadGit(root, "symbolic-ref", "--quiet", "--short", "HEAD"); b != "" && !w.isDefault(root, b) {
			return b, rev == "HEAD"
		}
	}
	return "", false
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// mentionsDefault is whether s names one of root's default branches.
func (w *mergeWalk) mentionsDefault(root, s string) bool {
	return slices.ContainsFunc(w.defaultsOf(root), func(d string) bool { return strings.Contains(s, d) })
}

// updateRef judges `git update-ref <ref> <new>`, and each `update` or
// `create` line `--stdin` reads; input the guard cannot read is refused.
func (w *mergeWalk) updateRef(p shellparse.Program, g shellparse.Git, form, root string, lost bool) string {
	a := parseGit(g.Rest, "m")
	if a.has("--stdin") {
		feed := w.feedOf(p)
		if feed == nil || feed.Text == nil {
			return w.unknown(root, form, w.defaultOf(root), "it reads its updates from input the guard cannot read", "")
		}
		if a.has("-z") {
			if w.mentionsDefault(root, *feed.Text) || strings.Contains(*feed.Text, "HEAD") || w.mentionsTracking(root, "git "+*feed.Text) {
				return w.unknown(root, form, w.defaultOf(root), "it reads its updates NUL-separated", "")
			}
			return ""
		}
		for _, line := range strings.Split(*feed.Text, "\n") {
			f := strings.Fields(line)
			if why := w.stdinTracking(form, root, f); why != "" {
				return why
			}
			if len(f) < 3 || f[0] != "update" && f[0] != "create" {
				continue
			}
			if why := w.refWrite(form, root, lost, f[1], f[2], a.has("--no-deref")); why != "" {
				return why
			}
		}
		return ""
	}
	if a.has("-d") {
		// Deleting a remote-tracking ref the base is read from (T318).
		switch {
		case len(a.ops) == 0:
		case unnamed.MatchString(a.ops[0]):
			return w.trackingUnknown(root, form, "the ref it deletes is not written out")
		case w.tracking(root, a.ops[0]):
			return w.trackingDelete(root, form, a.ops[0])
		case strings.HasPrefix(a.ops[0], "refs/heads/"):
			return w.defaultGone(root, form, strings.TrimPrefix(a.ops[0], "refs/heads/"), "deletes")
		}
		return ""
	}
	if len(a.ops) < 2 {
		return ""
	}
	return w.refWrite(form, root, lost, a.ops[0], a.ops[1], a.has("--no-deref"))
}

// refWrite judges writing ref, refs/heads/<default> or HEAD while on it,
// to rev.
func (w *mergeWalk) refWrite(form, root string, lost bool, ref, rev string, noDeref bool) string {
	branch := ""
	switch name, ok := strings.CutPrefix(ref, "refs/heads/"); {
	case unnamed.MatchString(ref):
		return w.unknown(root, form, w.defaultOf(root), "the ref it writes is not written out", rev)
	case w.tracking(root, ref):
		// A remote-tracking ref the base is read from (T318).
		if _, symbolic := project.ReadGit(root, "symbolic-ref", "--quiet", ref); noDeref && symbolic {
			return w.trackingStop(root, form, ref, "makes "+strings.TrimPrefix(ref, "refs/remotes/")+" a plain ref, no longer the remote's default branch")
		}
		return w.trackingMove(root, form, ref, rev, root)
	case ok && w.isDefault(root, name):
		branch = name
	case ref == "HEAD" && !noDeref:
		if cur, known := w.current(root, lost); !known {
			branch = w.defaultOf(root)
		} else if w.isDefault(root, cur) {
			branch = cur
		}
	}
	if branch == "" {
		return ""
	}
	return w.judge(root, form, branch, rev, root, moveHeld)
}

// symbolicRef judges `git symbolic-ref refs/heads/<default> <ref>`, which
// makes the default branch read as ref; `symbolic-ref HEAD <ref>` moves
// HEAD to ref, as a checkout does.
func (w *mergeWalk) symbolicRef(g shellparse.Git, form, root string, lost bool) string {
	a := parseGit(g.Rest, "m")
	if a.has("-d", "--delete") {
		// Deleting a remote-tracking ref the base is read from (T318).
		switch {
		case len(a.ops) == 0:
		case unnamed.MatchString(a.ops[0]):
			return w.trackingUnknown(root, form, "the ref it deletes is not written out")
		case w.tracking(root, a.ops[0]):
			return w.trackingDelete(root, form, a.ops[0])
		}
		return ""
	}
	if len(a.ops) < 2 {
		return ""
	}
	name, ref := a.ops[0], a.ops[1]
	if unnamed.MatchString(name) || unnamed.MatchString(ref) {
		return w.unknown(root, form, w.defaultOf(root), "the ref it writes is not written out", "")
	}
	if w.tracking(root, name) {
		return w.trackingSymbolic(root, form, name, ref)
	}
	if name == "HEAD" {
		if !lost {
			w.on[root] = strings.TrimPrefix(ref, "refs/heads/")
		}
		return ""
	}
	if b, ok := strings.CutPrefix(name, "refs/heads/"); ok && w.isDefault(root, b) {
		return w.judge(root, form, b, ref, root, moveHeld)
	}
	return ""
}

// branch judges `git branch` creating, forcing, renaming or copying onto
// the default branch.
func (w *mergeWalk) branch(g shellparse.Git, form, root string, lost bool) string {
	a := parseGit(g.Rest, "u", "--set-upstream-to", "--contains", "--no-contains", "--merged", "--no-merged", "--points-at", "--format", "--sort")
	if why := w.branchRemoteDelete(a, form, root); why != "" {
		return why
	}
	// The default branch's upstream, which the gate trusts (T318 B2).
	target := func() string {
		if len(a.ops) > 0 {
			return a.ops[len(a.ops)-1]
		}
		if b, known := w.current(root, lost); known && b != "" {
			return b
		}
		return w.defaultOf(root)
	}
	if up, ok := a.value("-u", "--set-upstream-to"); ok {
		return w.upstreamSet(root, form, target(), up)
	}
	if a.has("--unset-upstream") {
		if b := target(); w.isDefault(root, b) {
			if r, m := w.upstreamOf(root, b); r != "" || m != "" {
				return w.upstreamStop(root, form, b, "unsets the upstream of "+typed.Shown(b))
			}
		}
		return ""
	}
	// Deleting the local default branch, the base where no remote-tracking
	// ref of it is (T318 B4).
	if a.has("-d", "-D", "--delete") && !a.has("-r", "--remotes") {
		for _, op := range a.ops {
			if why := w.defaultGone(root, form, op, "deletes"); why != "" {
				return why
			}
		}
		return ""
	}
	if a.has("-d", "-D", "--delete", "-l", "--list", "-a", "--all", "-r", "--remotes", "--show-current", "-v", "--verbose",
		"--edit-description", "--unset-upstream", "-u", "--set-upstream-to", "--contains", "--no-contains", "--merged", "--no-merged", "--points-at") {
		return ""
	}
	if a.has("-m", "-M", "--move", "-c", "-C", "--copy") {
		old, name := w.headRev(root, lost), ""
		switch len(a.ops) {
		case 1:
			name = a.ops[0]
		case 2:
			old, name = "refs/heads/"+a.ops[0], a.ops[1]
		default:
			return ""
		}
		if a.has("-m", "-M", "--move") {
			from := strings.TrimPrefix(old, "refs/heads/")
			if from == "HEAD" {
				from = w.defaultOf(root)
			}
			// One default name for another that does not exist yet (main to
			// master): the commit stays a default branch's, read as the base
			// as before, and no commit moves onto a default line (T318).
			if !unnamed.MatchString(name) && w.isDefault(root, name) && w.isDefault(root, from) &&
				!refExists(root, "refs/heads/"+name) && refExists(root, "refs/heads/"+from) {
				return ""
			}
			if why := w.defaultGone(root, form, from, "renames"); why != "" {
				return why
			}
		}
		if unnamed.MatchString(name) {
			return w.unknown(root, form, w.defaultOf(root), "the branch it names is not written out", old)
		}
		if !w.isDefault(root, name) {
			return ""
		}
		return w.judge(root, form, name, old, root, moveHeld)
	}
	if len(a.ops) == 0 {
		return ""
	}
	name, start := a.ops[0], w.headRev(root, lost)
	if len(a.ops) > 1 {
		start = a.ops[1]
	}
	if why := w.create(form, root, name, start, a.has("-f", "--force")); why != "" {
		return why
	}
	return w.createTracks(root, form, name, start, a, a.has("-f", "--force"))
}

// create judges creating branch name at start, or forcing it there: a
// default branch that exists is moved only when forced (git refuses
// otherwise); a name the guard cannot read is refused when it could be.
func (w *mergeWalk) create(form, root, name, start string, force bool) string {
	if unnamed.MatchString(name) {
		if force || !refExists(root, "refs/heads/"+w.defaultOf(root)) {
			return w.unknown(root, form, w.defaultOf(root), "the branch it names is not written out", start)
		}
		return ""
	}
	if !w.isDefault(root, name) || !force && refExists(root, "refs/heads/"+name) {
		return ""
	}
	return w.judge(root, form, name, start, root, moveHeld)
}

// checkout judges `git checkout -b|-B` and `git switch -c|-C` of the
// default branch, and keeps the branch a checkout or a switch moves to.
func (w *mergeWalk) checkout(g shellparse.Git, form, root string, lost bool) string {
	var a gitArgs
	var create, force []string
	if g.Sub == "checkout" {
		a, create, force = parseGit(g.Rest, "bB", "--orphan", "--conflict", "--pathspec-from-file"), []string{"-b"}, []string{"-B"}
	} else {
		a, create, force = parseGit(g.Rest, "cC", "--create", "--force-create", "--orphan", "--conflict"), []string{"-c", "--create"}, []string{"-C", "--force-create"}
	}
	set := func(b string) {
		if !lost {
			w.on[root] = b
		}
	}
	name, forced := a.value(force...)
	if !forced {
		name, _ = a.value(create...)
	}
	if name != "" || a.has(append(create, force...)...) {
		start := w.headRev(root, lost)
		if len(a.ops) > 0 {
			start = a.ops[0]
		}
		why := w.create(form, root, name, start, forced)
		if why == "" {
			why = w.createTracks(root, form, name, start, a, forced)
		}
		set(name)
		return why
	}
	if b, ok := a.value("--orphan"); ok {
		set(b)
		return ""
	}
	if a.has("--detach") || g.Sub == "switch" && a.has("-d") {
		set("")
		return ""
	}
	if len(a.ops) == 0 || a.dashed == 0 {
		return ""
	}
	switch op := a.ops[0]; {
	case op == "-" || unnamed.MatchString(op):
		set("?")
	case w.isDefault(root, op) || refExists(root, "refs/heads/"+op) || g.Sub == "switch":
		set(op)
	case resolves(root, op):
		set("")
	}
	return ""
}

// worktreeAdd judges `git worktree add -b|-B <default>`.
func (w *mergeWalk) worktreeAdd(g shellparse.Git, form, root string, lost bool) string {
	if len(g.Rest) == 0 || g.Rest[0] != "add" {
		return ""
	}
	a := parseGit(g.Rest[1:], "bB", "--reason")
	name, forced := a.value("-B")
	if !forced {
		name, _ = a.value("-b")
	}
	if !a.has("-b", "-B") {
		return ""
	}
	start := w.headRev(root, lost)
	if len(a.ops) > 1 {
		start = a.ops[1]
	}
	if why := w.create(form, root, name, start, forced); why != "" {
		return why
	}
	return w.createTracks(root, form, name, start, a, forced)
}

// onDefault is the default branch a command run at root works on, "" when
// it is on another; unknown is the default one, failing closed.
func (w *mergeWalk) onDefault(root string, lost bool) string {
	cur, known := w.current(root, lost)
	switch {
	case !known:
		return w.defaultOf(root)
	case w.isDefault(root, cur):
		return cur
	}
	return ""
}

// merge judges `git merge` of another commit into the default branch.
func (w *mergeWalk) merge(g shellparse.Git, form, root string, lost bool) string {
	a := parseGit(g.Rest, "mFsX", "--file", "--strategy", "--strategy-option", "--into-name", "--cleanup", "--message")
	if a.has("--abort", "--continue", "--quit") || len(a.ops) == 0 {
		return ""
	}
	branch := w.onDefault(root, lost)
	if branch == "" {
		return ""
	}
	for _, op := range a.ops {
		if op == "FETCH_HEAD" {
			if f, ok := w.fetchHead[root]; ok {
				if f == nil {
					return w.unknown(root, form, branch, "FETCH_HEAD holds what an earlier fetch on the line wrote, which the guard cannot read", "")
				}
				if f.upstream {
					continue
				}
				for _, rev := range f.revs {
					if why := w.judge(root, form, branch, rev, f.dir, moveHeld); why != "" {
						return why
					}
				}
				continue
			}
		}
		if op == "-" {
			op = "@{-1}"
		}
		if why := w.judge(root, form, branch, op, root, moveHeld); why != "" {
			return why
		}
	}
	return ""
}

// reset judges `git reset [<mode>] <rev>` on the default branch; a reset
// of paths, or with no revision, moves no branch.
func (w *mergeWalk) reset(g shellparse.Git, form, root string, lost bool) string {
	a := parseGit(g.Rest, "", "--pathspec-from-file")
	if a.has("-p", "--patch", "--pathspec-from-file") {
		return ""
	}
	before := a.ops
	if a.dashed >= 0 {
		if a.dashed < len(a.ops) {
			return ""
		}
		before = a.ops[:a.dashed]
	}
	if len(before) != 1 {
		return ""
	}
	rev := before[0]
	branch := w.onDefault(root, lost)
	if branch == "" {
		return ""
	}
	if !unnamed.MatchString(rev) && !resolves(root, w.inLine(root, rev)) {
		// A path, not a revision.
		return ""
	}
	return w.judge(root, form, branch, rev, root, moveHeld)
}

// rebase judges `git rebase [--onto <new>] [<upstream> [<branch>]]` of the
// default branch: onto its own upstream, a commit it already holds (but
// interactively), or by fast-forward to a checked commit.
func (w *mergeWalk) rebase(g shellparse.Git, form, root string, lost bool) string {
	a := parseGit(g.Rest, "sXx", "--onto", "--strategy", "--strategy-option", "--exec", "--empty")
	if a.has("--continue", "--abort", "--skip", "--quit", "--edit-todo", "--show-current-patch") {
		return ""
	}
	branch := ""
	if len(a.ops) >= 2 {
		branch = a.ops[1]
		if unnamed.MatchString(branch) {
			return w.unknown(root, form, w.defaultOf(root), "the branch it rebases is not written out", "")
		}
		if !lost {
			w.on[root] = branch
		}
		if !w.isDefault(root, branch) {
			return ""
		}
	} else if branch = w.onDefault(root, lost); branch == "" {
		return ""
	}
	base, onto := "", false
	if v, ok := a.value("--onto"); ok {
		base, onto = v, true
	} else if len(a.ops) > 0 {
		base = a.ops[0]
	}
	if base == "" {
		if a.has("--root") {
			return w.unknown(root, form, branch, "it rewrites the whole branch", "")
		}
		return "" // onto its upstream
	}
	rewrites := onto || a.has("-i", "--interactive", "--root", "-x", "--exec")
	return w.judgeRebase(root, form, branch, base, rewrites)
}

// Moves: moveHeld allows a commit the branch already holds.
const moveHeld = 1

// judge is why moving branch at root to rev (read in dir) is refused: it
// moves it to a commit no ready merge check covers. The commit it is at,
// one it already holds, and its own upstream's tip move nothing to
// deliver.
func (w *mergeWalk) judge(root, form, branch, rev, dir string, mode int) string {
	if unnamed.MatchString(rev) {
		return w.unknown(root, form, branch, "the revision it moves to is not written out", "")
	}
	if dir == root {
		rev = w.inLine(root, rev)
	}
	commit, ok := project.ReadGit(dir, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if !ok {
		return w.unknown(root, form, branch, "`"+rev+"` names no commit in "+dir, "")
	}
	cur, _ := project.ReadGit(root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	switch {
	case commit == cur:
		return ""
	case mode == moveHeld && cur != "" && isAncestor(root, commit, cur):
		return ""
	case w.upstreamTip(root, branch, commit):
		return ""
	case ldd.MergeChecked(root, commit):
		return ""
	}
	source := namedBranch(dir, rev)
	if dir != root {
		return w.refusal(form, branch, commit, mergeChangeName(source))
	}
	return w.branchRefusal(form, branch, commit, root, source)
}

// judgeRebase is why rebasing branch onto base is refused: allowed onto
// its own upstream's tip, onto a commit it holds when nothing is rewritten
// (a no-op), and by fast-forward to a checked commit.
func (w *mergeWalk) judgeRebase(root, form, branch, base string, rewrites bool) string {
	if unnamed.MatchString(base) {
		return w.unknown(root, form, branch, "the revision it rebases onto is not written out", "")
	}
	base = w.inLine(root, base)
	commit, ok := project.ReadGit(root, "rev-parse", "--verify", "--quiet", "--end-of-options", base+"^{commit}")
	if !ok {
		return w.unknown(root, form, branch, "`"+base+"` names no commit in "+root, "")
	}
	cur, _ := project.ReadGit(root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	switch {
	case commit == cur && !rewrites:
		return ""
	case w.upstreamTip(root, branch, commit):
		return ""
	case cur != "" && isAncestor(root, commit, cur) && !rewrites:
		return ""
	case cur != "" && isAncestor(root, cur, commit) && ldd.MergeChecked(root, commit):
		return ""
	}
	return w.branchRefusal(form, branch, commit, root, namedBranch(root, base))
}

func moveRefusalLead(form, branch, commit string) string {
	return "`" + clipForm(form) + "` moves the default branch " + typed.Shown(branch) + " to " + commit[:min(12, len(commit))] + ", and no ready merge check of that commit is on record (a check on the same line never counts: the guard reads the line before it runs)"
}

func (w *mergeWalk) branchRefusal(form, branch, commit, root, source string) string {
	if advice := missingBranchChangeAdvice(root, source, false); advice != "" {
		return moveRefusalLead(form, branch, commit) + ". " + advice
	}
	return w.refusal(form, branch, commit, mergeChangeName(source))
}

func (w *mergeWalk) refusal(form, branch, commit, change string) string {
	return moveRefusalLead(form, branch, commit) + ": run " +
		deliverMergeLine(change) + " on its own line, fix what it reports, then merge."
}

// inLine is rev as the line reads it so far: HEAD is the branch a
// checkout or a switch earlier in the line moved to.
func (w *mergeWalk) inLine(root, rev string) string {
	b, ok := w.on[root]
	if !ok || b == "" || b == "?" {
		return rev
	}
	if rest, ok := strings.CutPrefix(rev, "HEAD"); ok && (rest == "" || strings.ContainsAny(rest[:1], "~^@")) {
		return "refs/heads/" + b + rest
	}
	return rev
}

func isAncestor(root, a, b string) bool {
	return project.ReadGitCmd(root, "merge-base", "--is-ancestor", a, b).Run() == nil
}

// unknown is the refusal of a move whose commit the guard cannot read.
func (w *mergeWalk) unknown(root, form, branch, why, rev string) string {
	source := ""
	if rev != "" && root != "" {
		source = namedBranch(root, rev)
	}
	lead := "`" + clipForm(form) + "` may move the default branch " + typed.Shown(branch) + ", and the guard cannot read to which commit: " + why
	return lead + ". Name the branch and the commit plainly: run " + deliverMergeLine(mergeChangeName(source)) + " on its own line, fix what it reports, then merge."
}

func clipForm(s string) string {
	// In words: a control in the command shows escaped (T317).
	s = typed.Shown(strings.Join(strings.Fields(s), " "))
	if len(s) > 160 {
		return s[:159] + "…"
	}
	return s
}

func mergeChangeName(source string) string {
	if source == "" {
		return "<change>"
	}
	return execution.ChangeOfBranch(source)
}

// namedBranch keeps the actual branch spelling for diagnostic attribution.
func namedBranch(dir, rev string) string {
	name := strings.TrimPrefix(rev, "refs/heads/")
	if name != "" && !unnamed.MatchString(name) && refExists(dir, "refs/heads/"+name) {
		return name
	}
	return ""
}

func refExists(dir, ref string) bool {
	return project.ReadGitCmd(dir, "show-ref", "--verify", "--quiet", ref).Run() == nil
}

func resolves(dir, rev string) bool {
	_, ok := project.ReadGit(dir, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	return ok
}

// upstreamTip is whether commit is the tip of branch's own upstream: the
// remote-tracking branch of its remote (branch.<branch>.remote, origin
// when none is set) of the same name; an upstream that merges another
// branch is not trusted, and a line that changes it is refused (T318 B2).
func (w *mergeWalk) upstreamTip(root, branch, commit string) bool {
	remote, merge := w.upstream(root, branch)
	// Trusted only as the judged remote's tracking ref of the branch itself
	// (T318 B2): branch.<branch>.merge names refs/heads/<branch>, or none.
	if remote == "." || unnamed.MatchString(remote) || merge != "" && merge != "refs/heads/"+branch {
		return false
	}
	tip, ok := project.ReadGit(root, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+branch+"^{commit}")
	return ok && tip == commit
}

// current is the branch the line leaves root on so far; known is false when
// the walk lost where the program runs or a checkout it cannot read moved
// it. A detached HEAD is "".
func (w *mergeWalk) current(root string, lost bool) (string, bool) {
	if lost {
		return "", false
	}
	if b, ok := w.on[root]; ok {
		return b, b != "?"
	}
	b, _ := project.ReadGit(root, "symbolic-ref", "--quiet", "--short", "HEAD")
	return b, true
}

// headRev is HEAD as the line leaves root so far.
func (w *mergeWalk) headRev(root string, lost bool) string {
	if b, known := w.current(root, lost); known && b != "" {
		return "refs/heads/" + b
	}
	return "HEAD"
}

// localRepo is the directory repo, a fetch's or a push's repository, names
// when it is `.` or a local path rather than a remote.
func (w *mergeWalk) localRepo(root, repo string) (string, bool) {
	switch {
	case repo == "" || unnamed.MatchString(repo):
		return "", false
	case repo == ".":
		return root, true
	}
	if _, remote := project.ReadGit(root, "config", "--get", "remote."+repo+".url"); remote {
		return "", false
	}
	p := strings.TrimPrefix(repo, "file://")
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		p = filepath.Join(project.Home(), rest)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		return p, true
	}
	return "", false
}

// defaultDest is the default branch dst, a refspec's destination, writes,
// "" for another; why says when the guard cannot read it.
func (w *mergeWalk) defaultDest(root, dst string) (branch, why string) {
	switch {
	case dst == "":
		return "", ""
	case unnamed.MatchString(dst):
		return w.defaultOf(root), "its destination is not written out"
	case strings.Contains(dst, "*"):
		re, err := regexp.Compile("^" + strings.ReplaceAll(regexp.QuoteMeta(dst), `\*`, ".*") + "$")
		for _, d := range w.defaultsOf(root) {
			if err != nil || re.MatchString("refs/heads/"+d) || re.MatchString(d) {
				return d, "its destination is a pattern"
			}
		}
		return "", ""
	case strings.HasPrefix(dst, "refs/") && !strings.HasPrefix(dst, "refs/heads/"):
		return "", ""
	}
	if name := defaultNamed(dst); w.isDefault(root, name) {
		return name, ""
	}
	return "", ""
}

func (w *mergeWalk) isDefault(root, name string) bool {
	return slices.Contains(w.defaultsOf(root), name)
}

func (w *mergeWalk) defaultsOf(root string) []string {
	d, ok := w.defaults[root]
	if !ok {
		d = ldd.DefaultBranches(root)
		w.defaults[root] = d
	}
	return d
}

// defaultOf is the default branch root has, the first of its names that is
// a branch.
func (w *mergeWalk) defaultOf(root string) string {
	ds := w.defaultsOf(root)
	for _, d := range ds {
		if refExists(root, "refs/heads/"+d) {
			return d
		}
	}
	return ds[0]
}

// isGated is whether root is judged: a repository under LDD, or a joined
// member of a workspace whose primary is.
func (w *mergeWalk) isGated(root string) bool {
	g, ok := w.gated[root]
	if !ok {
		g = project.UsesLdd(root) || memberPrimary(root) != ""
		w.gated[root] = g
	}
	return g
}

var gitWord = regexp.MustCompile(`\bgit\b`)

// mentionsMove is whether text, code or a line the reader cannot read,
// names git and a write of root's default branch.
func (w *mergeWalk) mentionsMove(root, text string) bool {
	if !gitWord.MatchString(text) {
		return false
	}
	var names []string
	for _, d := range w.defaultsOf(root) {
		names = append(names, regexp.QuoteMeta(d))
	}
	d := "(?:" + strings.Join(names, "|") + ")"
	return regexp.MustCompile(`:\+?(?:refs/heads/)?(?:heads/)?` + d + `\b|refs/heads/` + d + `\b|(?:-[BCMfc]|--force|--force-create)\s+` + d + `\b`).MatchString(text)
}
