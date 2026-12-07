package hook

import (
	"regexp"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// The merge on the host (T272): with delivery discipline a note at the
// commit and the PR, the merge to the default branch is the gate, and a
// pull request merged on GitHub moves it there, where git's own merge gate
// (mergehook.go) never sees it. So in a gated root (mergeWalk.isGated, the
// rule mergeGate has) `gh pr merge` and `gh api` PUT
// repos/<owner>/<repo>/pulls/<n>/merge are judged by the commit they name:
// gh's --match-head-commit, the API's `sha` field, which the host holds the
// merge to. They run when a ready `jhon deliver check <change> --action
// merge` covers that commit (ldd.MergeChecked), or when the default branch
// already holds it (nothing to deliver); one that names no commit is
// refused with the commands that name one. The API's other moves of the
// default branch are judged the same way (L72): a POST of
// repos/<owner>/<repo>/merges whose base is the default branch, by the
// commit its head names, and a PATCH or POST of the default branch's ref
// (git/refs/heads/<default>; git/refs with ref=refs/heads/<default>), by its
// sha; an endpoint written as a full URL (github.com's API, or a GitHub
// Enterprise host's /api/v3) is the same endpoint. A GraphQL mutation that
// merges a pull request, enables its auto-merge or updates or creates a
// ref names no commit the guard can check, and a query read from a file or
// --input cannot be read: both are refused with the form that names one,
// `gh pr merge <n> --match-head-commit <sha>`, ready check or not. A gh
// given a repository that is not of the session's working set (T281) is not
// judged here; a merge with --disable-auto merges nothing.

// ghMerge is what a gh program merges: the pull request it names, the
// commit it names (sha, with named whether one is given), and whether it
// merges with rebase; ok is false for a gh line that merges nothing.
type ghMerge struct {
	pr, sha, slug string
	named, rebase bool
	api           bool
	args          []string
	// kind is the API move (ghPulls, ghMerges, ghRef, ghRefs, ghGraphQL);
	// "" for `gh pr merge`.
	kind string
	// endpoint is the API endpoint as written; base the branch a merge or
	// a ref write moves ("" when its fields come from --input).
	endpoint, base string
	// unread is a GraphQL query the line does not hold; mutation the move
	// a query it holds makes.
	unread   bool
	mutation string
}

// The API's moves of a branch on the host.
const (
	ghPulls   = "pulls"   // PUT repos/<o>/<r>/pulls/<n>/merge
	ghMerges  = "merges"  // POST repos/<o>/<r>/merges
	ghRef     = "ref"     // PATCH or POST repos/<o>/<r>/git/refs/heads/<b>
	ghRefs    = "refs"    // POST repos/<o>/<r>/git/refs, ref=refs/heads/<b>
	ghGraphQL = "graphql" // graphql
)

// ghMergeValued are gh pr merge's options that take a value.
var ghMergeValued = map[string]bool{"-b": true, "--body": true, "-F": true, "--body-file": true, "-t": true, "--subject": true,
	"-A": true, "--author-email": true, "--match-head-commit": true}

var (
	// pullsMerge is the API endpoint of a pull request's merge.
	pullsMerge = regexp.MustCompile(`^repos/([^/]+)/([^/]+)/pulls/(\d+)/merge$`)
	// repoMerges is the endpoint of a merge of one branch into another.
	repoMerges = regexp.MustCompile(`^repos/([^/]+)/([^/]+)/merges$`)
	// headRef is the endpoint of a branch's ref; gitRefs of a new ref.
	headRef = regexp.MustCompile(`^repos/([^/]+)/([^/]+)/git/refs/heads/(.+)$`)
	gitRefs = regexp.MustCompile(`^repos/([^/]+)/([^/]+)/git/refs$`)
	// apiHost is an endpoint's host, when it is written as a URL: github.com's
	// API, or a GitHub Enterprise host's (/api/v3, /api/graphql).
	apiHost = regexp.MustCompile(`^https?://[^/]+/(?:api/v3/|api/)?`)
	// refMutation is a GraphQL mutation that merges a pull request, enables
	// its auto-merge, or merges into, updates or creates a ref.
	refMutation = regexp.MustCompile(`\b(mergePullRequest|enablePullRequestAutoMerge|mergeBranch|updateRefs?|createRef)\b`)
	gqlMutation = regexp.MustCompile(`\bmutation\b`)
	// shellValue is a value the shell gives: a variable, or a substitution.
	shellValue = regexp.MustCompile("^\\$\\{?\\w+\\}?$|\\$\\(…\\)|`…`")
)

// ghMergeOf reads argv, a gh program's words after `gh`.
func ghMergeOf(argv []string) (m ghMerge, ok bool) {
	var words []string
	k := 0
	for ; k < len(argv); k++ {
		a := argv[k]
		switch {
		case a == "-R" || a == "--repo":
			k++
			if k < len(argv) {
				m.slug = argv[k]
			}
		case strings.HasPrefix(a, "--repo="):
			m.slug = strings.TrimPrefix(a, "--repo=")
		case strings.HasPrefix(a, "-R") && len(a) > 2:
			m.slug = a[2:]
		case strings.HasPrefix(a, "-"):
		default:
			words = append(words, a)
		}
		if len(words) == 2 || len(words) == 1 && words[0] == "api" {
			k++
			break
		}
	}
	rest := argv[min(k, len(argv)):]
	if slices.Contains(rest, "--help") || slices.Contains(rest, "-h") {
		return m, false
	}
	switch {
	case len(words) == 2 && words[0] == "pr" && words[1] == "merge":
		return ghPRMerge(m, rest)
	case len(words) == 1 && words[0] == "api":
		return ghAPIMerge(m, rest)
	}
	return m, false
}

// ghPRMerge reads `gh pr merge`'s arguments after its words.
func ghPRMerge(m ghMerge, rest []string) (ghMerge, bool) {
	m.args = rest
	for k := 0; k < len(rest); k++ {
		a := rest[k]
		name, value, attached := strings.Cut(a, "=")
		switch {
		case a == "--disable-auto":
			return m, false
		case name == "--match-head-commit":
			m.named = true
			if !attached && k+1 < len(rest) {
				k++
				value = rest[k]
			}
			m.sha = value
		case a == "--rebase":
			m.rebase = true
		case a == "-R" || a == "--repo":
			k++
		case name == "--repo" || strings.HasPrefix(a, "-R"):
		case strings.HasPrefix(a, "--"):
			if ghMergeValued[name] && !attached {
				k++
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			// Short options, joined (-sd) or with a value (-bText, -b Text).
			for i := 1; i < len(a); i++ {
				c := "-" + string(a[i])
				if c == "-r" {
					m.rebase = true
				}
				if ghMergeValued[c] {
					if i == len(a)-1 {
						k++
					}
					break
				}
			}
		case m.pr == "":
			m.pr = a
		}
	}
	return m, true
}

// apiField is a field a gh api line sends: its name, its value, and whether
// gh reads the value from a file (-F name=@file).
type apiField struct {
	name, value string
	file        bool
}

// ghAPIMerge reads `gh api`'s arguments: a move of a branch on the host
// (the kinds above), the commit it names (the sha field; a merge's head).
func ghAPIMerge(m ghMerge, rest []string) (ghMerge, bool) {
	m.api = true
	endpoint, input := "", false
	var fields []apiField
	for k := 0; k < len(rest); k++ {
		a := rest[k]
		name, value, attached := strings.Cut(a, "=")
		field, typed := "", false
		switch {
		case a == "-f" || a == "-F" || a == "--field" || a == "--raw-field":
			k++
			if k < len(rest) {
				field, typed = rest[k], a == "-F" || a == "--field"
			}
		case (name == "--field" || name == "--raw-field") && attached:
			field, typed = value, name == "--field"
		case strings.HasPrefix(a, "-f") || strings.HasPrefix(a, "-F"):
			field, typed = a[2:], a[1] == 'F'
		case a == "--input":
			input = true
			k++
		case name == "--input" && attached:
			input = true
		case a == "-X" || a == "--method" || a == "-H" || a == "--header" || a == "-q" || a == "--jq" || a == "-t" || a == "--template" || a == "--hostname" || a == "-p" || a == "--preview" || a == "--cache":
			k++
		case strings.HasPrefix(a, "-"):
		case endpoint == "":
			endpoint = a
		}
		if field != "" {
			n, v, _ := strings.Cut(field, "=")
			fields = append(fields, apiField{n, v, typed && strings.HasPrefix(v, "@")})
		}
	}
	value := func(name string) (string, bool) {
		for _, f := range fields {
			if f.name == name {
				return f.value, true
			}
		}
		return "", false
	}
	method := ghAPIMethodOf(rest, len(fields) > 0 || input)
	m.endpoint = endpoint
	e, _, _ := strings.Cut(endpoint, "?")
	e = strings.TrimPrefix(apiHost.ReplaceAllString(e, ""), "/")
	if e == "graphql" {
		m.kind = ghGraphQL
		query, given := "", false
		for _, f := range fields {
			if f.name == "query" {
				given = true
				query += f.value + "\n"
				if f.file || shellValue.MatchString(f.value) {
					m.unread = true
				}
			}
		}
		if input && !given {
			m.unread = true
		}
		if g := refMutation.FindString(query); g != "" && gqlMutation.MatchString(query) {
			m.mutation = g
		}
		return m, m.unread || m.mutation != ""
	}
	var g []string
	switch {
	case method == "PUT" && pullsMerge.MatchString(e):
		g = pullsMerge.FindStringSubmatch(e)
		m.kind, m.pr = ghPulls, g[3]
		// The API's merge_method: rebase is the only one a `delivery: change` takes.
		mm, _ := value("merge_method")
		m.rebase = mm == "rebase"
	case method == "POST" && repoMerges.MatchString(e):
		g = repoMerges.FindStringSubmatch(e)
		m.kind = ghMerges
		base, ok := value("base")
		if !ok && !input {
			return m, false // the host merges nothing without a base
		}
		m.base = base
		if head, ok := value("head"); ok {
			m.named, m.sha = true, head
		}
	case (method == "PATCH" || method == "POST") && headRef.MatchString(e):
		g = headRef.FindStringSubmatch(e)
		m.kind, m.base = ghRef, g[3]
	case method == "POST" && gitRefs.MatchString(e):
		g = gitRefs.FindStringSubmatch(e)
		m.kind = ghRefs
		ref, ok := value("ref")
		switch {
		case !ok && !input:
			return m, false
		case ok && unnamed.MatchString(ref):
			m.base = ref
		case ok:
			b, branch := strings.CutPrefix(ref, "refs/heads/")
			if !branch {
				return m, false // a tag, or another ref: no branch moves
			}
			m.base = b
		}
	default:
		return m, false
	}
	if m.kind != ghMerges {
		if sha, ok := value("sha"); ok {
			m.named, m.sha = true, sha
		}
	}
	if g[1] != "{owner}" || g[2] != "{repo}" {
		m.slug = g[1] + "/" + g[2]
	}
	return m, true
}

// ghAPIMethodOf is a gh api line's method, as safety-guard reads it; with
// no method named, gh sends POST when the line sends fields (sends), else GET.
func ghAPIMethodOf(rest []string, sends bool) string {
	for k, a := range rest {
		switch {
		case a == "-X" || a == "--method":
			if k+1 < len(rest) {
				return strings.ToUpper(rest[k+1])
			}
		case strings.HasPrefix(a, "--method="):
			return strings.ToUpper(a[9:])
		case len(a) > 2 && strings.HasPrefix(a, "-X"):
			return strings.ToUpper(a[2:])
		}
	}
	if sends {
		return "POST"
	}
	return "GET"
}

// gh judges p, a gh program run in the repository at root.
func (w *mergeWalk) gh(p shellparse.Program, form, root string) string {
	m, ok := ghMergeOf(p.Argv[1:])
	if !ok {
		return ""
	}
	if !m.api {
		// -R and --repo anywhere on its line, as T281 reads them.
		m.slug = ""
		if slug, named := ghRepo(p, w.line); named {
			m.slug = slug
		}
	}
	if m.slug != "" {
		// T281: a gh given its repository merges there; one not of the
		// working set, or that root's remotes do not name, is not judged.
		if unnamed.MatchString(m.slug) {
			return w.ghRefusal(m, form, root, "the repository it merges in is not written out")
		}
		if set := workspace.WorkingSet(w.cwd); !set.Holds(root) || !remoteNames(root, m.slug) {
			return ""
		}
	}
	switch m.kind {
	case ghGraphQL:
		// No commit the guard can check, ready check or not.
		return w.ghRefusal(m, form, root, "")
	case ghMerges, ghRef, ghRefs:
		switch {
		case unnamed.MatchString(m.base):
			return w.ghRefusal(m, form, root, "the branch it moves is not written out")
		case m.base != "" && !w.isDefault(root, m.base):
			return ""
		}
	}
	switch {
	case !m.named:
		return w.ghRefusal(m, form, root, "")
	case m.sha == "" || unnamed.MatchString(m.sha):
		return w.ghRefusal(m, form, root, "the commit it names is not written out")
	}
	commit, ok := ghCommit(root, m)
	if !ok {
		return w.ghRefusal(m, form, root, "`"+m.sha+"` names no commit in "+root)
	}
	if w.heldByDefault(root, commit) {
		return ""
	}
	if ldd.MergeChecked(root, commit) {
		// A merge without rebase under `delivery: change` is then the merge
		// method's one refusal (mergeMethod).
		return ""
	}
	return w.ghRefusal(m, form, root, missingHostCheck(commit))
}

func missingHostCheck(commit string) string {
	return "no ready merge check of " + commit[:min(12, len(commit))] + " is on record"
}

// ghCommit is the commit m names, read in root: a merge's head may name a
// branch the host has and root only tracks.
func ghCommit(root string, m ghMerge) (string, bool) {
	commit, ok := project.ReadGit(root, "rev-parse", "--verify", "--quiet", "--end-of-options", m.sha+"^{commit}")
	if !ok && m.kind == ghMerges && !strings.HasPrefix(m.sha, "-") {
		remote, _ := project.ReadGit(root, "config", "--get", "branch."+m.sha+".remote")
		if remote == "" {
			remote = "origin"
		}
		commit, ok = project.ReadGit(root, "rev-parse", "--verify", "--quiet", "--end-of-options", "refs/remotes/"+remote+"/"+m.sha+"^{commit}")
	}
	return commit, ok
}

// heldByDefault is whether a default branch of root, or its remote-tracking
// branch, already holds commit: a merge of it delivers nothing new.
func (w *mergeWalk) heldByDefault(root, commit string) bool {
	for _, d := range w.defaultsOf(root) {
		remote, _ := project.ReadGit(root, "config", "--get", "branch."+d+".remote")
		if remote == "" {
			remote = "origin"
		}
		for _, ref := range []string{"refs/heads/" + d, "refs/remotes/" + remote + "/" + d} {
			if tip, ok := project.ReadGit(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); ok && (tip == commit || isAncestor(root, commit, tip)) {
				return true
			}
		}
	}
	return false
}

// ghRefusal is the refusal of m, a merge on the host from root: why, when
// it names a commit, or the commands that name one, paste-ready and in
// order, with the real pull request, change and commit where the guard can
// read them. Under `delivery: change` the merge it names merges with rebase,
// so the one refusal names both fixes.
func (w *mergeWalk) ghRefusal(m ghMerge, form, root, why string) string {
	unit := root
	if primary := memberPrimary(root); primary != "" {
		unit = primary
	}
	byChange := ldd.DeliveryUnit(unit) == "change"
	def := w.defaultOf(root)
	pr := m.pr
	if pr == "" || unnamed.MatchString(pr) {
		pr = "<n>"
	}
	base := m.base
	if base == "" || unnamed.MatchString(base) {
		base = def
	}
	merge := func(sha string) string {
		switch m.kind {
		case ghPulls:
			method := ""
			if byChange {
				method = " -f merge_method=rebase"
			}
			return "gh api -X PUT " + endpointWord(m.endpoint) + " -f sha=" + sha + method
		case ghMerges:
			return "gh api -X POST " + endpointWord(m.endpoint) + " -f " + pasteWord("base="+base) + " -f head=" + pasteWord(sha)
		case ghRef:
			return "gh api -X PATCH " + endpointWord(m.endpoint) + " -f sha=" + sha
		case ghRefs:
			return "gh api -X POST " + endpointWord(m.endpoint) + " -f " + pasteWord("ref=refs/heads/"+base) + " -f sha=" + sha
		case ghGraphQL:
			method := ""
			if byChange {
				method = " --rebase"
			}
			return "gh pr merge " + pr + method + " --match-head-commit " + sha
		}
		var args []string
		for k := 0; k < len(m.args); k++ {
			a := m.args[k]
			name, _, attached := strings.Cut(a, "=")
			switch {
			case name == "--match-head-commit":
				if !attached {
					k++
				}
				continue
			case byChange && (a == "--squash" || a == "-s" || a == "--merge" || a == "-m"):
				continue
			}
			args = append(args, pasteWord(a))
		}
		if byChange && !m.rebase {
			args = append(args, "--rebase")
		}
		repo := ""
		if m.slug != "" {
			repo = " --repo " + m.slug
		}
		return strings.TrimSpace("gh pr merge"+repo+" "+strings.Join(args, " ")) + " --match-head-commit " + sha
	}
	method := ""
	if byChange && !m.rebase && m.kind != ghMerges && m.kind != ghRef && m.kind != ghRefs {
		method = " delivery: change merges with rebase, so each slice stays its own commit."
	}
	lead := "`" + clipForm(form) + "` merges a pull request into the default branch " + def + " on its host, "
	none := "and names no commit a ready merge check covers (`--match-head-commit <sha>`; the API's `sha` field): the merge gate holds the commit it merges to that check."
	switch m.kind {
	case ghMerges:
		lead = "`" + clipForm(form) + "` merges into the default branch " + base + " on its host, "
		none = "and names no commit a ready merge check covers (the API's `head` field): the merge gate holds the commit it merges to that check."
	case ghRef, ghRefs:
		lead = "`" + clipForm(form) + "` moves the default branch " + base + " on its host, "
		none = "and names no commit a ready merge check covers (the API's `sha` field): the merge gate holds a move of the default branch to that check."
	case ghGraphQL:
		if m.unread {
			lead = "`" + clipForm(form) + "` sends a GraphQL query the guard cannot read (from a file, --input, or the shell), which may merge a pull request into the default branch " + def + " on its host, enable its auto-merge or move a ref, "
		} else {
			lead = "`" + clipForm(form) + "` runs the GraphQL mutation " + m.mutation + ", which merges a pull request, enables its auto-merge or moves a ref on its host, the default branch " + def + " among them, "
		}
		none = "and names no commit the guard can check (the merge gate holds the commit it merges to a ready merge check): use the form that names it, `gh pr merge <n> --match-head-commit <sha>`."
	}
	byPR := m.kind != ghMerges && m.kind != ghRef && m.kind != ghRefs
	if why != "" && m.named {
		// The commit it names: the check of it, then the same merge.
		commit, _ := project.ReadGit(root, "rev-parse", "--verify", "--quiet", "--end-of-options", m.sha+"^{commit}")
		change, branch, confirmed := "<change>", "", ""
		if commit != "" {
			if names, _ := project.ReadGit(root, "for-each-ref", "--points-at", commit, "--format=%(refname:short)", "refs/heads/"); names != "" {
				branch = strings.Split(names, "\n")[0]
				change = execution.ChangeOfBranch(branch)
				// Keep the legacy suggestion, but do not assert absence for a guessed source.
				if why == missingHostCheck(commit) && m.kind != ghGraphQL {
					if m.kind == ghMerges && m.sha != commit {
						confirmed = namedBranch(root, m.sha)
					} else if m.sha == commit && !strings.Contains(names, "\n") {
						confirmed = branch
					}
				}
			}
		}
		where := "in the worktree of the branch at " + m.sha
		if branch != "" {
			where = "in the worktree of " + typed.Shown(branch)
		}
		prefix := lead + "and " + why + " (the merge gate holds the commit it merges to a ready merge check)." + method
		if advice := missingBranchChangeAdvice(root, confirmed, byPR); advice != "" {
			return prefix + " " + advice
		}
		return prefix + " Run, in order:\n1. " + deliverMergeLine(change) + " " + where + ", on its own line, and fix what it reports\n2. `" + merge(m.sha) + "`"
	}
	if why != "" {
		lead += "and " + why + ";"
	} else {
		lead += none
	}
	branch, _ := project.ReadGit(root, "symbolic-ref", "--quiet", "--short", "HEAD")
	head, _ := project.ReadGit(root, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if branch != "" && head != "" && !w.isDefault(root, branch) {
		push := ": push it first if the pull request's head is not it.)"
		if !byPR {
			push = ": push it first if the host does not have it.)"
		}
		return lead + method + " Run, in order:\n1. " + deliverMergeLine(execution.ChangeOfBranch(branch)) + " on its own line, and fix what it reports\n2. `" + merge(head) + "`\n(" + head[:min(12, len(head))] + " is this worktree's HEAD on " + typed.Shown(branch) + push
	}
	if !byPR {
		return lead + method + " Run, in order:\n1. `jhon deliver check <change> --action merge` in the worktree of the branch it delivers (<change> is the branch's name, a slash a dash), on its own line, and fix what it reports\n2. `" + merge("<sha>") + "`, <sha> that branch's HEAD"
	}
	return lead + method + " From the default branch the guard cannot read the pull request's head. Run, in order:\n1. `gh pr view " + pr + " --json headRefName,headRefOid`\n2. `jhon deliver check <change> --action merge` in that branch's worktree (<change> is the branch's name, a slash a dash), on its own line, and fix what it reports\n3. `" + merge("<headRefOid>") + "`"
}

// plainWord is a word a shell reads as it is written.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// endpointWord is an API endpoint as a shell reads it: gh's {owner} and
// {repo} are no brace expansion.
func endpointWord(e string) string {
	if plainEndpoint.MatchString(e) {
		return e
	}
	return shellQuote(e)
}

var plainEndpoint = regexp.MustCompile(`^[A-Za-z0-9_@%+=:./{}-]+$`)

// pasteWord is a, quoted only when a shell would not read it as written.
func pasteWord(a string) string {
	if plainWord.MatchString(a) {
		return a
	}
	return shellQuote(a)
}
