package hook

import (
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// A delivery is what a Bash command delivers: a commit, a PR, or both.
type delivery struct{ commit, pr bool }

// deliveryOf reads command's delivery from its parsed programs (T109 WU2,
// L784 a), unwrapped as safety-guard reads them (shellparse.JudgeString: env,
// command, sudo, a shell's -c string, eval, xargs, find -exec): a simple
// command is a commit when its program is git and its subcommand, after
// git's global options and an alias the line defines with -c, is commit;
// a PR when its program is gh and its words are `pr create` or `pr new`,
// after gh's -R. Text that only names a commit or a PR (an echo, a grep,
// a heredoc, a comment, `git commit-tree`, `--help`) delivers nothing.
// It fails closed: a line the reader cannot read, a program or a git
// subcommand it cannot name, and code or input it cannot see are judged as
// delivery whenever their text names a commit or a PR.
func deliveryOf(command string) delivery {
	ps, err := shellparse.JudgeString(command, nil, nil, shellparse.Opts{})
	if err != nil {
		return mentions(command)
	}
	var d delivery
	for _, p := range ps {
		d = d.or(programDelivery(p, 0))
	}
	return d
}

func (d delivery) or(e delivery) delivery { return delivery{d.commit || e.commit, d.pr || e.pr} }

// any is whether d delivers anything.
func (d delivery) any() bool { return d.commit || d.pr }

// mentions is the delivery text names, loosely: the fail-closed reading of
// what the reader cannot see.
func mentions(text string) delivery {
	return delivery{commit: mentionsCommit.MatchString(text), pr: mentionsPR.MatchString(text)}
}

var (
	mentionsCommit = lazyregexp.New(`\bgit\b[\s\S]*\bcommit\b|\bcommit\b[\s\S]*\bgit\b`)
	mentionsPR     = lazyregexp.New(`\bgh\b[\s\S]*\bpr\b|\bpr\b[\s\S]*\bgh\b`)
	// unnamed is a word whose value the reader does not know: an expansion
	// or a substitution.
	unnamed = lazyregexp.New("[$`]|\\(…\\)")
)

// programDelivery is what one program delivers; depth bounds alias chains.
func programDelivery(p shellparse.Program, depth int) delivery {
	if len(p.Argv) == 0 {
		return delivery{}
	}
	text := strings.Join(p.Argv, " ")
	if p.Code != nil {
		text += "\n" + *p.Code
	}
	if p.StdinOpaque != "" || p.Code != nil {
		// Code or input the reader does not show: judged by its text, and
		// by the whole line's when the input is unseen.
		if p.StdinOpaque != "" && p.Raw != nil {
			text += "\n" + *p.Raw
		}
		return mentions(text)
	}
	if unnamed.MatchString(p.Argv[0]) {
		// A program the reader cannot name may be git or gh.
		d := mentions(text)
		d.commit = d.commit || slices.Contains(p.Argv[1:], "commit")
		d.pr = d.pr || ghPR(p.Argv[1:])
		return d
	}
	switch p.Name {
	case "git":
		return gitDelivery(p, depth)
	case "gh":
		return delivery{pr: ghPR(p.Argv[1:])}
	case "jhon":
		// What Jhon's own wrappers run is the line's (T293 U6), as what env
		// and sh -c run is: `jhon sandbox run|enter [options] -- <argv>` and
		// `jhon mutate … -- <argv>`.
		if inner, ok := jhonWrapped(p.Argv[1:]); ok && depth < 8 {
			ps, err := shellparse.JudgeString(inner, nil, nil, shellparse.Opts{})
			if err != nil {
				return mentions(inner)
			}
			var d delivery
			for _, q := range ps {
				d = d.or(programDelivery(q, depth+1))
			}
			return d
		}
	}
	return delivery{}
}

// jhonWrapped is the line Jhon's own wrapper runs, its words quoted back
// into one: the argv after the first `--` of `jhon sandbox run|enter` and of
// `jhon mutate`.
func jhonWrapped(args []string) (string, bool) {
	word := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	if word(0) == "sandbox" && (word(1) == "run" || word(1) == "enter") || word(0) == "mutate" {
		if i := slices.Index(args, "--"); i >= 0 && i+1 < len(args) {
			return strings.Join(quoteAll(args[i+1:]), " "), true
		}
	}
	return "", false
}

// gitDelivery reads a git command line: its subcommand after the global
// options, an alias the line itself defines (-c alias.X=...) resolved.
func gitDelivery(p shellparse.Program, depth int) delivery {
	g := shellparse.GitParts(p.Argv[1:])
	if slices.Contains(g.Globals, "--help") || slices.Contains(g.Globals, "-h") || g.Sub == "help" {
		return delivery{}
	}
	if g.Sub == "" {
		return delivery{}
	}
	if unnamed.MatchString(g.Sub) {
		return delivery{commit: true}
	}
	for i, c := range g.Configs {
		name, value, _ := strings.Cut(c, "=")
		if !strings.EqualFold(name, "alias."+g.Sub) {
			continue
		}
		// --config-env takes its value from a variable the reader cannot see.
		if isConfigEnv(g.Globals, i) || unnamed.MatchString(value) || depth > 8 {
			return delivery{commit: true}
		}
		if strings.HasPrefix(value, "!") {
			ps, err := shellparse.JudgeString(value[1:]+" "+strings.Join(g.Rest, " "), nil, nil, shellparse.Opts{})
			if err != nil {
				return mentions(value)
			}
			var d delivery
			for _, q := range ps {
				d = d.or(programDelivery(q, depth+1))
			}
			return d
		}
		words := shellparse.Words(value)
		argv := append(append([]string{"git"}, g.Globals...), append(words, g.Rest...)...)
		q := p
		q.Argv = argv
		return gitDelivery(q, depth+1)
	}
	if g.Sub != "commit" {
		return delivery{}
	}
	for _, a := range g.Rest {
		if a == "--" {
			break
		}
		if a == "--help" {
			return delivery{}
		}
	}
	if len(g.Rest) == 1 && g.Rest[0] == "-h" {
		return delivery{}
	}
	return delivery{commit: true}
}

// isConfigEnv is whether the i-th configuration git was given came from
// --config-env.
func isConfigEnv(globals []string, i int) bool {
	n := -1
	for k := 0; k+1 < len(globals); k++ {
		if globals[k] == "-c" || globals[k] == "--config-env" {
			n++
			if n == i {
				return globals[k] == "--config-env"
			}
			k++
		}
	}
	return false
}

// ghPR is whether gh's arguments open a PR: `pr create` or `pr new`, with
// -R/--repo (and --hostname) anywhere before it, and no --help.
func ghPR(args []string) bool {
	var words []string
	for k := 0; k < len(args); k++ {
		a := args[k]
		switch {
		case a == "--help" || a == "-h":
			return false
		case a == "-R" || a == "--repo" || a == "--hostname":
			k++
		case strings.HasPrefix(a, "-"):
		default:
			words = append(words, a)
		}
	}
	if len(words) < 2 {
		return false
	}
	// A word the reader cannot name may be either one (fail closed).
	opens := func(w string) bool { return w == "create" || w == "new" || unnamed.MatchString(w) }
	return (words[0] == "pr" || unnamed.MatchString(words[0])) && opens(words[1])
}

// deliveryRoots are the project roots of the repositories command, run in
// cwd, commits in (pr false) or opens a PR from (pr true), each once (T140,
// L1085): where each git or gh program runs as the safety guard reads the
// line (guard.Targets: a cd, a pushd, a subshell, env -C, git -C). A
// repository without LDD's layout is a root too: it is judged as a session
// rooted there (L957). It fails closed to top, the session's root, today's
// answer, for a delivery it cannot place: a directory the guard cannot tell
// (`cd "$X"`), one outside any repository, a program it cannot name (code,
// input it cannot see, a line it cannot read, a git alias), gh given its
// repository (-R, --repo, GH_REPO), and a delivery the walk does not reach.
func deliveryRoots(command, cwd, top string, pr bool) []string {
	of := func(d delivery) bool { return d.pr && pr || d.commit && !pr }
	var roots []string
	add := func(r string) {
		if !slices.Contains(roots, r) {
			roots = append(roots, r)
		}
	}
	ps, err := shellparse.JudgeString(command, nil, nil, shellparse.Opts{})
	if err != nil {
		return []string{top}
	}
	want := 0
	for _, p := range ps {
		if of(programDelivery(p, 0)) {
			want++
			// A gh given its repository is placed below, by where it runs.
			if _, named := ghRepo(p, command); !placeable(p, command) && !named {
				add(top)
			}
		}
	}
	placed := 0
	var set *workspace.Set
	for _, t := range guard.Targets(command, cwd) {
		if !of(programDelivery(t.Program, 0)) {
			continue
		}
		placed++
		r := t.Root
		ok := placeable(t.Program, command)
		// A gh given its repository (-R, --repo) delivers in the repository
		// it runs in when that one is of the session's working set and one
		// of its remotes is the repository named (T281); else at the root.
		if slug, named := ghRepo(t.Program, command); named && r != guard.UnknownRoot && r != "" {
			if set == nil {
				s := workspace.WorkingSet(cwd)
				set = &s
			}
			ok = set.Holds(r) && remoteNames(r, slug)
		}
		if !ok || r == guard.UnknownRoot || r == "" {
			r = top
		}
		add(r)
	}
	if placed < want || len(roots) == 0 {
		add(top)
	}
	return roots
}

// placeable is whether p, a delivering program of command, delivers in the
// repository of the directory it runs in (or git's -C, --git-dir,
// --work-tree): a git or gh the reader names, with no code or unseen input,
// no git alias, and no repository gh is given.
func placeable(p shellparse.Program, command string) bool {
	if p.Code != nil || p.StdinOpaque != "" || len(p.Argv) == 0 || unnamed.MatchString(p.Argv[0]) {
		return false
	}
	switch p.Name {
	case "git":
		g := shellparse.GitParts(p.Argv[1:])
		return !unnamed.MatchString(g.Sub) && !slices.ContainsFunc(g.Configs, func(c string) bool {
			return strings.HasPrefix(strings.ToLower(c), "alias.")
		})
	case "gh":
		return !strings.Contains(command, "GH_REPO") && !slices.ContainsFunc(p.Argv[1:], func(a string) bool {
			return strings.HasPrefix(a, "-R") || strings.HasPrefix(a, "--repo")
		})
	}
	return false
}

// ghRepo is the repository a gh program of command is given with -R or
// --repo, when that is all that keeps it from being placeable: no code,
// unseen input or GH_REPO, and the value named once, as written.
func ghRepo(p shellparse.Program, command string) (slug string, named bool) {
	if p.Name != "gh" || p.Code != nil || p.StdinOpaque != "" || len(p.Argv) == 0 || unnamed.MatchString(p.Argv[0]) || strings.Contains(command, "GH_REPO") {
		return "", false
	}
	args := p.Argv[1:]
	for i := 0; i < len(args); i++ {
		var v string
		switch a := args[i]; {
		case a == "-R" || a == "--repo":
			if i+1 >= len(args) {
				return "", false
			}
			i++
			v = args[i]
		case strings.HasPrefix(a, "--repo="):
			v = strings.TrimPrefix(a, "--repo=")
		case strings.HasPrefix(a, "-R"):
			v = strings.TrimPrefix(a, "-R")
		case strings.HasPrefix(a, "--repo"):
			return "", false
		default:
			continue
		}
		if slug != "" || v == "" || unnamed.MatchString(v) {
			return "", false
		}
		slug = v
	}
	return slug, slug != ""
}

// remoteNames is whether one of the remotes of the repository at root is
// the GitHub repository slug names ([HOST/]OWNER/REPO, or a URL), compared
// by owner and name, case aside.
func remoteNames(root, slug string) bool {
	want := ownerRepo(slug)
	if want == "" {
		return false
	}
	out, _ := project.ReadGit(root, "remote", "-v")
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) >= 2 && ownerRepo(f[1]) == want {
			return true
		}
	}
	return false
}

// ownerRepo is the owner/name a GitHub repository's slug or URL ends with,
// lowercase; "" when it names fewer than two parts.
func ownerRepo(s string) string {
	s = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(s), "/"), ".git")
	if _, rest, ok := strings.Cut(s, "://"); ok {
		s = rest
	}
	s = strings.ReplaceAll(s, ":", "/")
	parts := strings.Split(s, "/")
	if len(parts) < 2 || parts[len(parts)-1] == "" || parts[len(parts)-2] == "" {
		return ""
	}
	return strings.ToLower(parts[len(parts)-2] + "/" + parts[len(parts)-1])
}
