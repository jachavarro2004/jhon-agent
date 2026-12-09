package ldd

import (
	"bytes"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
)

// This file is the risk tier of a change, by fixed rules over its diff
// (plan item 6A); `jhon risk`
// prints it, `jhon context` and `jhon deliver` read it.
//
// The diff is the working tree, untracked files included, against the base:
// a ref the caller names, else the merge base of HEAD with the default
// branch (origin/HEAD, origin/main, origin/master, main, master). Complete
// unrelated histories compare against the empty tree for risk only.
// Each is read by its full name (refs/remotes/origin/HEAD, …, refs/heads/main):
// git resolves a short name through $GIT_DIR/<name>, refs/tags/<name> and
// refs/heads/<name> first, so a tag or a branch named origin/HEAD would move
// the base with no gate judging it (T318).
//
// Each changed file gets a level and a reason:
//   - high: a migration or schema file (a .sql file, schema.prisma, any
//     file under a migrations, migration, alembic, flyway, liquibase or
//     db/migrate folder; outside vendor/ and node_modules/, any file under a
//     migrate folder and code, no test, whose base name starts with migrate
//     or migration) unless its text is clearly additive (risk_migration.go),
//     a destructive data statement added
//     (DROP, TRUNCATE, DELETE FROM), a security path (auth, permissions,
//     crypto, secrets, tokens, .env), a contract others consume (OpenAPI,
//     AsyncAPI, proto, GraphQL), delivery or infrastructure (CI, Dockerfile,
//     compose, Terraform, Helm, Kubernetes, deploy/, infra/), and code changed
//     when no test file is touched;
//   - passive: documentation, tests, and the change's own record files
//     (Markdown, JSON, YAML under openspec/changes/**, and the specs it is
//     archived into, openspec/specs/**), which never raise the tier or the
//     route; any other file there gets the rules above and below;
//   - medium: other code (with a test touched), dependency manifests, an
//     additive migration the other rules leave below high, and any other
//     file.
//
// A project's openspec/config.yaml `risk_rules` mapping (`"<glob>": <level>`,
// first match wins) replaces the default level of the files it matches. The
// tier is the highest level; no change is passive. A diff that cannot be
// read is high. Read-only.

// A Level is one of Levels.
type Level string

// The levels, lowest first.
const (
	Passive Level = "passive"
	Medium  Level = "medium"
	High    Level = "high"
)

// Levels are the risk levels in order.
var Levels = []Level{Passive, Medium, High}

// A Reason is the level of one changed file and why; File is "" for the
// change as a whole.
type Reason struct {
	Level Level  `json:"level"`
	File  string `json:"file"`
	Why   string `json:"why"`
}

// Risk is a change's tier, the base its diff was read against, and the reasons.
type Risk struct {
	Tier    Level    `json:"tier"`
	Base    string   `json:"base"`
	Reasons []Reason `json:"reasons"`
	// Facets are the Prism facets the diff calls for (facetsOf).
	Facets []string `json:"-"`
}

// A Changed file is its path, relative to the git top level, and the lines
// the change adds to it.
type Changed struct {
	File  string
	Added string
}

// riskGit runs read-only git in dir; ok is false when it cannot run or fails.
func riskGit(dir string, args ...string) (string, bool) {
	return gitReads(nil).git(dir, args...)
}

// gitReads is one reading of a repository (a `jhon status`): each read-only
// git it runs once, its answer remembered, so the route, its risk, and the
// slice in progress share one diff. nil remembers nothing. A reading never
// outlives its command, so a later one sees the repository as it is then.
type gitReads map[string]gitRead

type gitRead struct {
	out  string
	code int
}

func (g gitReads) git(dir string, args ...string) (string, bool) {
	r := g.result(dir, args...)
	return r.out, r.code == 0
}

// Keep Git's ordinary negative answer (1) distinct from inability to read.
func (g gitReads) result(dir string, args ...string) gitRead {
	key := ""
	if g != nil {
		key = dir + "\x00" + strings.Join(args, "\x00")
		if r, found := g[key]; found {
			return r
		}
	}
	cmd := project.ReadGitCmd(dir, args...)
	b, err := cmd.Output()
	r := gitRead{out: string(b)}
	if err != nil {
		r = gitRead{code: -1}
		if e, ok := err.(*exec.ExitError); ok && len(e.Stderr) == 0 {
			r.code = e.ExitCode()
		}
	}
	if g != nil {
		g[key] = r
	}
	return r
}

// ── rules ───────────────────────────────────────────────────────────────────

// The case-insensitive rules match the path lowered in ASCII only, which is
// JavaScript's i flag without u: Go's (?i) also folds ſ to s and K (Kelvin)
// to k.
var (
	migration   = lazyregexp.New(`(^|/)(migrations?|alembic|flyway|liquibase)/|(^|/)db/migrate/|(^|/)schema\.prisma$|\.sql$`)
	migrateDir  = lazyregexp.New(`(^|/)migrate/`)
	migrateName = lazyregexp.New(`(^|/)migrat(e|ion)[^/]*$`)
	vendored    = lazyregexp.New(`(^|/)(vendor|node_modules)/`)
	destructive = lazyregexp.New(`\b(?:drop` + jscompat.Space + `+(?:table|column|database|schema|index)|truncate` + jscompat.Space + `+(?:table` + jscompat.Space + `+)?\w|delete` + jscompat.Space + `+from)\b`)
	contractRe  = lazyregexp.New(`(^|/)[^/]*(openapi|swagger|asyncapi)[^/]*\.(ya?ml|json)$|\.proto$|\.(graphql|gql)$`)
	delivery    = lazyregexp.New(`(^|/)dockerfile[^/]*$|(^|/)(docker-)?compose[^/]*\.ya?ml$|(^|/)\.github/workflows/|(^|/)\.gitlab-ci\.ya?ml$|(^|/)jenkinsfile$|(^|/)\.circleci/|(^|/)azure-pipelines[^/]*\.ya?ml$|\.tf$|\.tfvars$|(^|/)(helm|k8s|kubernetes|kustomize|deploy|infra)/`)
	manifest    = lazyregexp.New(`(^|/)(package\.json|go\.mod|requirements[^/]*\.txt|pyproject\.toml|Pipfile|Cargo\.toml|pom\.xml|build\.gradle(\.kts)?|Gemfile|composer\.json|[^/]*\.csproj)$`)
	docs        = lazyregexp.New(`\.(md|mdx|txt|rst|adoc)$|(^|/)docs?/|(^|/)(license|changelog|notice)[^/]*$`)
	testRe      = lazyregexp.New(`(^|/)(tests?|__tests__|specs?)/|\.(test|spec)\.[^/]+$|_test\.[a-z]+$|(^|/)test_[^/]+\.py$`)
	code        = lazyregexp.New(`\.(ts|tsx|js|jsx|mjs|cjs|go|py|java|kt|kts|rb|rs|cs|php|swift|scala|c|cc|cpp|h|hpp|m|ex|exs|erl|clj|dart|lua|sh|vue|svelte)$`)
	record      = lazyregexp.New(`^(?:` + layout.DirsPattern() + `)/(changes|specs)/.*\.(md|json|ya?ml)$`)
	dotEnv      = lazyregexp.New(`(^|/)\.env(\.|$)`)
	wordSep     = lazyregexp.New(`[/._-]`)
)

var securityWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`auth authn authz authentication authorization security permission permissions rbac acl
		crypto secret secrets token tokens session sessions password passwords oauth jwt iam policy policies credentials`) {
		securityWords[w] = true
	}
}

// asciiLower lowers A-Z only.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// matchI is a case-insensitive rule's test of s.
func matchI(re interface{ MatchString(string) bool }, s string) bool {
	return re.MatchString(asciiLower(s))
}

// destructiveWords and resilienceWords are the words every match of
// destructive and of resilienceCode holds, lowered in ASCII: a text without
// any of them cannot match, and is never given to the regexp, which reads a
// text at about 1 MB/s (T268: the owner's 3366 untracked build files took
// `jhon risk` over 60 s). Go's (?i) also folds ſ to s and K (Kelvin) to k,
// the only letters outside ASCII it folds to an ASCII one, so the words are
// looked for with those folded too (destructive's words hold neither).
var (
	destructiveWords = []string{"drop", "truncate", "delete"}
	resilienceWords  = []string{"exec.command", "subprocess", "child_process", "spawn(", "go func", "sync.", "asyncio", "threading", "promise.all", "retr", "backoff", "timeout", "withdeadline"}
)

// destructiveIn is matchI(destructive, text), sparing the regexp a text
// with no destructive word.
func destructiveIn(text string) bool {
	return holdsAny(folded(text), destructiveWords) && matchI(destructive, text)
}

// resilient is resilienceCode.MatchString(text), sparing the regexp a text
// with no resilience word.
func resilient(text string) bool {
	return holdsAny(folded(text), resilienceWords) && resilienceCode.MatchString(text)
}

// holdsAny is whether lowered holds one of words.
func holdsAny(lowered []byte, words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return bytes.Contains(lowered, []byte(w)) })
}

// folded is text for the word test, byte by byte, never decoded (T268:
// asciiLower's rune by rune pass was most of what was left): A-Z lowered,
// and ſ (U+017F) and K (U+212A), the two letters outside ASCII (?i) matches
// with an ASCII one, folded to s and k.
func folded(text string) []byte {
	b := []byte(text)
	j := 0
	for i := 0; i < len(b); i++ {
		c := lowerByte[b[i]]
		if c == 0xc5 && i+1 < len(b) && b[i+1] == 0xbf {
			c, i = 's', i+1
		} else if c == 0xe2 && i+2 < len(b) && b[i+1] == 0x84 && b[i+2] == 0xaa {
			c, i = 'k', i+2
		}
		b[j] = c
		j++
	}
	return b[:j]
}

// lowerByte is each byte with A-Z lowered.
var lowerByte = func() (t [256]byte) {
	for i := range t {
		t[i] = byte(i)
		if i >= 'A' && i <= 'Z' {
			t[i] += 'a' - 'A'
		}
	}
	return t
}()

// isMigration is a data migration the folder and SQL rules miss: a file
// under a migrate folder at any depth, or code whose base name starts with
// migrate or migration and is no test; vendored code is not the change's.
func isMigration(f string) bool {
	if matchI(vendored, f) {
		return false
	}
	return matchI(migrateDir, f) || matchI(migrateName, f) && code.MatchString(f) && !testRe.MatchString(f)
}

func isSecurityPath(f string) bool {
	if dotEnv.MatchString(f) {
		return true
	}
	return slices.ContainsFunc(wordSep.Split(jscompat.Lower(f), -1), func(w string) bool { return securityWords[w] })
}

// globRegexes are the globs GlobRegex has compiled, each once (T268): the
// risk of every changed path asks for the same few.
var globRegexes sync.Map

// GlobRegex is a glob over a repository path as a regexp: `**` any depth
// (a following `/` included), `*` and `?` within one segment. Each glob is
// compiled once; the regexp is shared, as a regexp may be.
func GlobRegex(glob string) *regexp.Regexp {
	if re, ok := globRegexes.Load(glob); ok {
		return re.(*regexp.Regexp)
	}
	re := globRegex(glob)
	globRegexes.Store(glob, re)
	return re
}

func globRegex(glob string) *regexp.Regexp {
	glob = strings.ToValidUTF8(glob, "�")
	var re strings.Builder
	for i := 0; i < len(glob); i++ {
		c := glob[i]
		switch {
		case c == '*' && i+1 < len(glob) && glob[i+1] == '*':
			re.WriteString(jscompat.Dot + "*")
			i++
			if i+1 < len(glob) && glob[i+1] == '/' {
				i++
			}
		case c == '*':
			re.WriteString("[^/]*")
		case c == '?':
			re.WriteString("[^/]")
		default:
			re.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	// QuoteMeta of single bytes leaves a multi-byte character whole.
	return regexp.MustCompile("^" + re.String() + "$")
}

type defaulted struct {
	Reason
	code bool
}

// A content is a changed file's whole text; ok is false when it cannot be read.
type content func(Changed) (b []byte, ok bool)

// addedText is a file's content as its added lines.
func addedText(c Changed) ([]byte, bool) { return []byte(c.Added), true }

// defaultLevel is the level and reason of one file by the default rules, and whether it is code.
func defaultLevel(c Changed) defaulted { return defaultLevelOf(c, addedText) }

func defaultLevelOf(c Changed, read content) defaulted {
	f := c.File
	r := func(level Level, why string) defaulted { return defaulted{Reason{level, f, why}, false} }
	// A migration is high wherever it lives, except as a record file, unless
	// its whole text is clearly additive: then the other rules judge it, its
	// down part left out as there, and below high it is medium; a test or a document is passive even under a
	// security path, since only code there changes behavior.
	switch {
	case record.MatchString(f):
		return r(Passive, "change record")
	case matchI(migration, f), isMigration(f):
		if b, ok := read(c); !additiveMigration(f, b, ok) {
			return r(High, "migration or schema")
		}
		d := otherLevel(Changed{f, upPart(c.Added)})
		if d.Level != High {
			d.Level, d.Why = Medium, "migration (additive)"
		}
		return d
	}
	return otherLevel(c)
}

// otherLevel is defaultLevelOf for a file that is no migration or record.
func otherLevel(c Changed) defaulted {
	f := c.File
	r := func(level Level, why string) defaulted { return defaulted{Reason{level, f, why}, false} }
	switch {
	case testRe.MatchString(f):
		return r(Passive, "test")
	case matchI(docs, f) && !matchI(contractRe, f):
		return r(Passive, "documentation")
	case isSecurityPath(f):
		return r(High, "security path")
	case matchI(contractRe, f):
		return r(High, "contract others consume")
	case matchI(delivery, f):
		return r(High, "delivery or infrastructure")
	case destructiveIn(c.Added):
		return r(High, "destructive data statement")
	case manifest.MatchString(f):
		return r(Medium, "dependency manifest")
	case code.MatchString(f):
		return defaulted{Reason{Medium, f, "code"}, true}
	}
	return r(Medium, "other file")
}

// A Rule is one `risk_rules` entry: a glob and the level of the files it matches.
type Rule struct {
	Glob  string
	Level Level
}

// Classify is the risk of a set of changed files under a project's rules, in
// order; a migration's content is its added lines.
func Classify(changed []Changed, rules []Rule) []Reason {
	return classify(changed, rules, addedText)
}

// classify is Classify, a migration's content read by read.
func classify(changed []Changed, rules []Rule, read content) []Reason {
	testTouched := slices.ContainsFunc(changed, func(c Changed) bool { return testRe.MatchString(c.File) })
	out := make([]Reason, 0, len(changed))
	for _, c := range changed {
		if i := slices.IndexFunc(rules, func(r Rule) bool { return GlobRegex(r.Glob).MatchString(c.File) }); i >= 0 {
			out = append(out, Reason{rules[i].Level, c.File, "project rule " + rules[i].Glob})
			continue
		}
		d := defaultLevelOf(c, read)
		if d.code && !testTouched {
			out = append(out, Reason{High, c.File, "code changed and no test touched (add the test; keep the code)"})
			continue
		}
		out = append(out, d.Reason)
	}
	return out
}

func tierOf(reasons []Reason) Level {
	t := Passive
	for _, r := range reasons {
		if slices.Index(Levels, r.Level) > slices.Index(Levels, t) {
			t = r.Level
		}
	}
	return t
}

// ── the diff ────────────────────────────────────────────────────────────────

// baseOf is the base to diff against: the commit and its label; ok is false
// when the asked ref, or HEAD, is not a commit, or when the base cannot be
// named (BaseUnreadable).
func baseOf(top string, asked *string) (commit, label string, ok bool) {
	return gitReads(nil).baseOf(top, asked)
}

func (g gitReads) baseOf(top string, asked *string) (commit, label string, ok bool) {
	commit, label, why := g.baseRead(top, asked)
	return commit, label, why == ""
}

// baseRead is baseOf with why there is no base: the asked ref or HEAD is not
// a commit (label ""), or the repository is shallow and no default ref
// that exists gives a merge base with HEAD (label the first such ref's,
// T318 B1): the shallow boundary hides the commit the change shares with
// the default branch, so the change would read as empty; every reader says
// so instead, naming `git fetch --unshallow <remote>`. A default ref that
// shares no commit with HEAD in a repository that is not shallow (an
// orphan branch, an unrelated old master) is skipped, as it always was.
// A short name asked that is one of the default refs' labels is read by
// its full name, as the default base is (BaseRef).
func (g gitReads) baseRead(top string, asked *string) (commit, label, why string) {
	return g.baseReadAt(top, "HEAD", asked, false)
}

// baseReadAt is baseRead for the commit tip names (HEAD, or a branch's full
// ref that is not checked out, T331). Only risk diffs accept a tree rather
// than a commit as their base.
func (g gitReads) baseReadAt(top, tip string, asked *string, riskDiff bool) (commit, label, why string) {
	if asked != nil {
		c, ok := g.git(top, "rev-parse", "--verify", "--quiet", BaseRef(top, *asked)+"^{commit}")
		if !ok || c == "" {
			if *asked == "" {
				return "", "", "HEAD has no commit"
			}
			return "", "", *asked + " is not a commit"
		}
		// From where tip left it, as the default base is (T346): an asked
		// branch that moved on since brings none of its later files in.
		return g.asOf(top, jscompat.Trim(c), tip), *asked, ""
	}
	head, ok := g.git(top, "rev-parse", "--verify", "--quiet", tip+"^{commit}")
	if head = jscompat.Trim(head); !ok || head == "" {
		return "", "", tipName(tip) + " has no commit"
	}
	cut, merged, uncertain := "", false, false
	for _, ref := range defaultBaseRefs {
		if r := g.result(top, "rev-parse", "--verify", "--quiet", ref[0]+"^{commit}"); r.code != 0 {
			// rev-parse warns on stderr for a dangling symbolic origin/HEAD.
			// Confirm its target is absent; do not dismiss other read errors.
			if r.code != 1 && !(ref[1] == "origin/HEAD" && g.missingDefaultTarget(top)) {
				uncertain = true
			}
			continue
		}
		r := g.result(top, "merge-base", tip, ref[0])
		mb := jscompat.Trim(r.out)
		if r.code != 0 || mb == "" {
			uncertain = uncertain || r.code != 1
			if cut == "" {
				cut = ref[1]
			}
			continue
		}
		merged = true
		if mb != head {
			return mb, ref[1], ""
		}
	}
	if !merged {
		s, ok := g.git(top, "rev-parse", "--is-shallow-repository")
		switch {
		case ok && jscompat.Trim(s) == "true" && cut != "":
			return "", cut, g.noMergeBase(top, tipName(tip), cut)
		case ok && jscompat.Trim(s) == "true" && !uncertain:
			if names, read := g.git(top, "remote"); read && slices.Contains(nonEmpty(names), "origin") {
				why, _ := g.missingDefaultFetch(top)
				return "", missingDefault, why
			}
		case riskDiff && cut != "" && ok && jscompat.Trim(s) == "false" && !uncertain:
			// Use this repository's object format; --stdin reads EOF, without -w.
			if tree, read := g.git(top, "hash-object", "-t", "tree", "--stdin"); read && jscompat.Trim(tree) != "" {
				return jscompat.Trim(tree), "empty tree", ""
			}
		}
	}
	return head, tipName(tip), ""
}

// asOf is base, a change's base, as of commit c of the change's branch:
// their merge base, which is base itself unless c precedes a merge of
// the default branch into that branch (T346); base when git finds none
// (an orphan branch, a shallow boundary), as before.
func (g gitReads) asOf(top, base, c string) string {
	if mb, ok := g.git(top, "merge-base", base, c); ok && jscompat.Trim(mb) != "" {
		return jscompat.Trim(mb)
	}
	return base
}

// notMerged is files, what changed on the change's branch from its commit
// from to tip (a later commit of it, or the working tree when tip is ""),
// but those the default branch changed after from left it and a merge of
// it brought in since, which the change itself does not change as of tip
// (T346): what the default branch gained is never a slice's. files as
// they are when no such merge lies between, or git cannot say.
func (g gitReads) notMerged(top, from, tip string, files []string) []string {
	if len(files) == 0 {
		return files
	}
	base, _, ok := g.baseOf(top, nil)
	if !ok {
		return files
	}
	before, after := g.asOf(top, base, from), base
	if tip != "" {
		after = g.asOf(top, base, tip)
	}
	if before == after {
		return files
	}
	gained, ok := g.git(top, "diff", "--name-only", "--no-renames", before, after, "--")
	own, ok2 := []string(nil), true
	if tip == "" {
		own, _ = g.addedOutsideRecord(top, after)
	} else {
		var names string
		names, ok2 = g.git(top, "diff", "--name-only", "--no-renames", after, tip, "--")
		own = nonEmpty(names)
	}
	if !ok || !ok2 {
		return files
	}
	theirs, mine := map[string]bool{}, map[string]bool{}
	for _, f := range nonEmpty(gained) {
		theirs[f] = true
	}
	for _, f := range own {
		mine[f] = true
	}
	return slices.DeleteFunc(slices.Clone(files), func(f string) bool { return theirs[f] && !mine[f] })
}

// tipName is how a message names tip: HEAD, or a branch by its name.
func tipName(tip string) string { return strings.TrimPrefix(tip, "refs/heads/") }

// baseUnnamed begins why a change's base cannot be named (noMergeBase),
// and shallow is its cause there.
const (
	baseUnnamed = "the change's base cannot be named"
	shallow     = "the repository is shallow"
)

// noMergeBase is why the change's base cannot be named in a shallow
// repository where git finds no merge base of tip (HEAD) and the default
// ref label names, with what clears it.
func (g gitReads) noMergeBase(top, tip, label string) string {
	remote := g.unshallowRemote(top, label)
	return baseUnnamed + ": " + shallow + ", and git sees no commit " + tip + " and " + label +
		" share, so the change would read as empty: run " + typed.Code("git fetch --unshallow "+typed.Word(remote), remote) + ", then check again"
}

// unshallowRemote is the remote whose history clears a shallow base: origin
// for origin's refs, else the local default branch's own remote.
func (g gitReads) unshallowRemote(top, label string) string {
	if !strings.HasPrefix(label, "origin/") {
		if r, ok := g.git(top, "config", "--get", "branch."+label+".remote"); ok && jscompat.Trim(r) != "" && jscompat.Trim(r) != "." {
			return jscompat.Trim(r)
		}
	}
	return "origin"
}

const missingDefault = "remote default branch"

func (g gitReads) missingDefaultTarget(top string) bool {
	target, ok := g.git(top, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	target = strings.TrimSuffix(target, "\n")
	return ok && strings.HasPrefix(target, "refs/remotes/origin/") &&
		g.result(top, "show-ref", "--verify", "--quiet", target).code == 1
}

func (g gitReads) missingDefaultFetch(top string) (string, string) {
	const prefix = "refs/remotes/origin/"
	const why = baseUnnamed + ": the remote default branch has not been fetched"
	target, ok := g.git(top, "symbolic-ref", "--quiet", prefix+"HEAD")
	branch, local := strings.CutPrefix(strings.TrimSuffix(target, "\n"), prefix)
	if ok && local && branch != "" && branch != "HEAD" && typed.Typable(branch) {
		cmd := "git fetch --unshallow origin " + typed.Word("refs/heads/"+branch+":"+prefix+branch)
		return why + ": run " + typed.Code(cmd, branch) + ", then check again", cmd
	}
	return why + "; replace <default branch> on both sides of this template: git fetch --unshallow origin refs/heads/<default branch>:refs/remotes/origin/<default branch>; then identify the fetched default with git remote set-head origin <default branch>", ""
}

// BaseFix is a safe command to recover a missing base, or empty when there
// is none to run without first identifying the default branch.
func BaseFix(top string) string {
	g := gitReads{}
	if _, label, why := g.baseRead(top, nil); why != "" && label != "" {
		if label == missingDefault {
			_, cmd := g.missingDefaultFetch(top)
			return cmd
		}
		remote := g.unshallowRemote(top, label)
		if !typed.Typable(remote) {
			return ""
		}
		return "git fetch --unshallow " + typed.Word(remote)
	}
	return ""
}

// BaseUnreadable is why the change's base in the repository at top cannot
// be named (baseRead's merge-base case, with its fix), "" when it can or
// when HEAD has no commit.
func BaseUnreadable(top string) string { return gitReads(nil).baseUnreadable(top) }

func (g gitReads) baseUnreadable(top string) string {
	if _, label, why := g.baseRead(top, nil); why != "" && label != "" {
		return why
	}
	return ""
}

// BaseRef is the ref name to read for name, a base a command was given: the
// full name of a default ref (refs/remotes/origin/HEAD, …, refs/heads/master)
// when name is its label and that ref exists, since git resolves a short
// name through $GIT_DIR/<name>, refs/tags and refs/heads first and the
// command a message names must measure from the base Jhon read (T318 A1);
// else name as given.
func BaseRef(top, name string) string {
	for _, ref := range defaultBaseRefs {
		if ref[1] == name {
			if _, ok := gitReads(nil).git(top, "rev-parse", "--verify", "--quiet", ref[0]+"^{commit}"); ok {
				return ref[0]
			}
		}
	}
	return name
}

// defaultBaseRefs are the refs baseOf reads, in order, each by its full
// name and with the label it reports (T318).
var defaultBaseRefs = [][2]string{{"refs/remotes/origin/HEAD", "origin/HEAD"}, {"refs/remotes/origin/main", "origin/main"},
	{"refs/remotes/origin/master", "origin/master"}, {"refs/heads/main", "main"}, {"refs/heads/master", "master"}}

func nonEmpty(s string) []string {
	return slices.DeleteFunc(strings.Split(s, "\n"), func(l string) bool { return l == "" })
}

// notToolData is the pathspec, from the git top level, that leaves a tool's
// own data out of what git lists (layout.ToolData, T268): it is never read.
func notToolData() []string { return append([]string{"--", ":/"}, layout.ToolDataExcludes()...) }

// changedFilesBudgeted is the files changed against base, untracked ones included,
// with their added lines, but for a tool's own data (layout.ToolData:
// jhon-studio's working output, CodeGraph's index), which carries no risk
// of the change; ok is false when git cannot say. Untracked files over the
// budget a reading hashes (vcs.UntrackedOverBudget, T268) are not read nor
// listed: large says so, and only the tracked changes are judged.
func (g gitReads) changedFilesBudgeted(top, base string) (out []Changed, large *vcs.LargeError, ok bool) {
	names, ok1 := g.git(top, append([]string{"diff", "--name-only", "--no-renames", base}, notToolData()...)...)
	untracked, ok2 := g.git(top, append([]string{"ls-files", "--others", "--exclude-standard"}, notToolData()...)...)
	patch, ok3 := g.git(top, append([]string{"diff", "-U0", "--no-renames", base}, notToolData()...)...)
	if !ok1 || !ok2 || !ok3 {
		return nil, nil, false
	}
	out = changedOf(names, patch)
	others := slices.DeleteFunc(nonEmpty(untracked), layout.ToolData)
	if large = vcs.UntrackedOverBudget(top, others); large != nil {
		return out, large, true
	}
	for _, f := range others {
		p := filepath.Join(top, f)
		text := ""
		// Unreadable, or larger than 1 MiB: no content rule. Nor a binary
		// file, as git tells one (a NUL in its first 8000 bytes): a tracked
		// one's diff adds no line either (T268: the content rules read the
		// owner's untracked build output at about 1 MB/s).
		if st, err := os.Stat(p); err == nil && st.Size() <= 1024*1024 {
			if b, err := boundedfile.ReadFile(p); err == nil && bytes.IndexByte(b[:min(len(b), 8000)], 0) < 0 {
				text = string(b)
			}
		}
		out = append(out, Changed{f, text})
	}
	return out, nil, true
}

// changedOf is the files names lists, but for a tool's own data, each with
// the lines patch (`git diff -U0`) adds to it.
func changedOf(names, patch string) []Changed {
	// One builder per file (T301): appending to a string made a file of
	// a million added lines (a planted LDD config of 1 MiB) take minutes.
	added := map[string]*strings.Builder{}
	cur := ""
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "+++ ") {
			cur = ""
			if line != "+++ /dev/null" && len(line) > 6 {
				cur = line[6:]
			}
			continue
		}
		if cur != "" && strings.HasPrefix(line, "+") {
			if added[cur] == nil {
				added[cur] = &strings.Builder{}
			}
			added[cur].WriteString(line[1:])
			added[cur].WriteByte('\n')
		}
	}
	out := []Changed{}
	for _, f := range nonEmpty(names) {
		if !layout.ToolData(f) {
			text := ""
			if b := added[f]; b != nil {
				text = b.String()
			}
			out = append(out, Changed{f, text})
		}
	}
	return out
}

// readWhole is a changed file's whole text in the working tree: none (ok
// false) when it is gone, no regular file, larger than 1 MiB or unreadable.
func readWhole(top, f string) ([]byte, bool) {
	p := filepath.Join(top, f)
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1024*1024 {
		return nil, false
	}
	b, err := boundedfile.ReadFile(p)
	return b, err == nil
}

// rulesOf is the project's risk_rules whose level is one of Levels.
func rulesOf(top string) ([]Rule, error) {
	if !project.UsesLdd(top) {
		return nil, nil
	}
	b, err := project.ReadLddConfig(top)
	if err != nil {
		return nil, err
	}
	m := discover.ConfigMap(b, "risk_rules")
	var out []Rule
	if m != nil {
		for _, k := range m.Keys {
			if l := Level(m.Values[k]); slices.Contains(Levels, l) {
				out = append(out, Rule{k, l})
			}
		}
	}
	return out, nil
}

// RiskOf is the risk of the change in the repository holding dir, against
// asked (nil: the default branch's merge base). The error is a config that
// exists and cannot be read.
func RiskOf(dir string, asked *string) (Risk, error) {
	return gitReads(nil).riskOf(dir, asked)
}

// diffUnread begins the reason of a change whose diff cannot be read.
const diffUnread = "the diff cannot be read"

func (g gitReads) riskOf(dir string, asked *string) (Risk, error) {
	unreadable := func(why string) Risk {
		base := ""
		if asked != nil {
			base = *asked
		}
		reasons := []Reason{{High, "", diffUnread + ": " + why}}
		return Risk{Tier: High, Base: base, Reasons: reasons, Facets: facetsOf(nil, reasons)}
	}
	top, _ := g.git(dir, "rev-parse", "--show-toplevel")
	if top = jscompat.Trim(top); top == "" {
		return unreadable("not a git repository"), nil
	}
	commit, label, why := g.baseReadAt(top, "HEAD", asked, true)
	if why != "" {
		return unreadable(why), nil
	}
	changed, large, ok := g.changedFilesBudgeted(top, commit)
	if !ok {
		return unreadable("git diff failed"), nil
	}
	reasons := []Reason{{Passive, "", "no change"}}
	if len(changed) > 0 {
		rules, err := rulesOf(top)
		if err != nil {
			return Risk{}, err
		}
		reasons = classify(changed, rules, func(c Changed) ([]byte, bool) { return readWhole(top, c.File) })
	}
	// Untracked files past the budget are not judged: once, what to ignore,
	// at the level an unknown file gets (T268).
	if large != nil {
		note := Reason{Medium, "", large.Error() + "; its untracked files are not judged"}
		if len(changed) == 0 {
			reasons = nil
		}
		reasons = append(reasons, note)
	}
	return Risk{Tier: tierOf(reasons), Base: label, Reasons: reasons, Facets: facetsOf(changed, reasons)}, nil
}

// branchRisk is riskOf for the committed tree of branch, a branch of the
// repository holding dir that is not checked out (T331), against its own
// base (baseReadAt). It is read with git's plumbing alone (rev-parse,
// merge-base, a diff of two commits, cat-file of a blob): nothing is
// checked out, written or added in the repository, and its working tree is
// not read but for its risk rules (rulesOf), as the checked-out one's are.
func (g gitReads) branchRisk(dir, branch string) (Risk, error) {
	tip := "refs/heads/" + branch
	unreadable := func(why string) Risk {
		reasons := []Reason{{High, "", diffUnread + ": " + why}}
		return Risk{Tier: High, Reasons: reasons, Facets: facetsOf(nil, reasons)}
	}
	top, _ := g.git(dir, "rev-parse", "--show-toplevel")
	if top = jscompat.Trim(top); top == "" {
		return unreadable("not a git repository"), nil
	}
	commit, label, why := g.baseReadAt(top, tip, nil, true)
	if why != "" {
		return unreadable(why), nil
	}
	names, ok1 := g.git(top, append([]string{"diff", "--name-only", "--no-renames", commit, tip}, notToolData()...)...)
	patch, ok2 := g.git(top, append([]string{"diff", "-U0", "--no-renames", commit, tip}, notToolData()...)...)
	if !ok1 || !ok2 {
		return unreadable("git diff failed"), nil
	}
	changed := changedOf(names, patch)
	reasons := []Reason{{Passive, "", "no change"}}
	if len(changed) > 0 {
		rules, err := rulesOf(top)
		if err != nil {
			return Risk{}, err
		}
		reasons = classify(changed, rules, func(c Changed) ([]byte, bool) { return g.blobAt(top, tip, c.File) })
	}
	return Risk{Tier: tierOf(reasons), Base: label, Reasons: reasons, Facets: facetsOf(changed, reasons)}, nil
}

// blobAt is file's whole text in tip's tree, as readWhole reads it in the
// working tree: none (ok false) when it is no blob there, larger than 1
// MiB, or unreadable.
func (g gitReads) blobAt(top, tip, file string) ([]byte, bool) {
	obj := tip + ":" + file
	if kind, ok := g.git(top, "cat-file", "-t", obj); !ok || jscompat.Trim(kind) != "blob" {
		return nil, false
	}
	size, ok := g.git(top, "cat-file", "-s", obj)
	if n, err := strconv.Atoi(jscompat.Trim(size)); !ok || err != nil || n > 1024*1024 {
		return nil, false
	}
	b, ok := g.git(top, "cat-file", "blob", obj)
	return []byte(b), ok
}
