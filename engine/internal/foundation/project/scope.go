// Package project says where a call stands: the project root of a
// directory, and the roots a write may land in without asking.
package project

import (
	"context"
	"errors"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Resolve is path.resolve(base, p): p made absolute against base, cleaned.
func Resolve(base, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

// Exists is whether p names something, through symlinks.
func Exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Realish is p with its deepest existing ancestor replaced by that ancestor's real path.
func Realish(p string) string {
	abs := Resolve("", p)
	head := abs
	var tail []string
	for !Exists(head) {
		up := filepath.Dir(head)
		if up == head {
			return abs
		}
		tail = append([]string{filepath.Base(head)}, tail...)
		head = up
	}
	real, err := filepath.EvalSymlinks(head)
	if err != nil {
		return abs
	}
	return filepath.Join(append([]string{real}, tail...)...)
}

// Within is whether p is r or inside it.
func Within(p, r string) bool {
	if p == r {
		return true
	}
	if !strings.HasSuffix(r, string(filepath.Separator)) {
		r += string(filepath.Separator)
	}
	return strings.HasPrefix(p, r)
}

// Home is the user's home directory: $HOME, as node's homedir() reads it.
func Home() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// ReadGitTime bounds one ReadGit (T301): git waits forever on a FIFO a
// sandboxed command planted as the repository's HEAD, config, commondir or
// an included config file, which the sandbox lets it write. Past it git is
// killed and the read fails, as git failing does ("no repository").
var ReadGitTime = 5 * time.Second

// ReadGit runs read-only git in dir, without inherited GIT_* variables; ok
// is false on failure, and past ReadGitTime.
func ReadGit(dir string, args ...string) (string, bool) {
	out, err := pinnedCmd(gitWithin(min(ReadGitTime, GitReadTime()), nil, dir, readArgs(args)...)).Output()
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(out))
	return s, s != ""
}

// Root is the project root of dir: the git toplevel of its nearest
// existing ancestor; "" for a folder in no git repository, which is no
// project (T57a), and for HOME and /, which are never a project's.
func Root(dir string) string {
	d := Realish(dir)
	for !Exists(d) && filepath.Dir(d) != d {
		d = filepath.Dir(d)
	}
	top, ok := ReadGit(d, "rev-parse", "--show-toplevel")
	if !ok {
		return ""
	}
	root := Realish(top)
	if root == string(filepath.Separator) || root == Realish(Home()) {
		return ""
	}
	return root
}

var gitDir = lazyregexp.New(`[\\/]\.git$`)

// MainWorktree is the main worktree of the repository root belongs to, or "" when git cannot tell.
func MainWorktree(root string) string {
	if !Exists(root) {
		return ""
	}
	common, ok := ReadGit(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if !ok {
		return ""
	}
	return mainOf(common)
}

// mainOf is the main worktree of the repository whose common dir is common:
// the folder that holds it when it is a .git, else "".
func mainOf(common string) string {
	if !gitDir.MatchString(common) {
		return ""
	}
	return Realish(filepath.Dir(common))
}

// RepoMain is r's main worktree, read from the disk as r is: the folder
// that holds its common dir when that is a .git, else its top; "" for no
// project.
func RepoMain(r Repo) string {
	if r.Top == "" {
		return ""
	}
	if main := mainOf(r.Common); main != "" {
		return main
	}
	return r.Top
}

// Roots are the project roots of dir: the root, the main worktree when the
// root is a linked one, and each one's sibling <root>-worktrees/.
func Roots(dir string) []string {
	root := Root(dir)
	if root == "" {
		return nil
	}
	return rootsOf(root, MainWorktree(root))
}

// rootsOf is Roots for a project root and its repository's main worktree.
func rootsOf(root, main string) []string {
	roots := []string{root}
	if main != "" && main != root {
		roots = append(roots, main)
	}
	out := append([]string{}, roots...)
	for _, r := range roots {
		out = append(out, r+"-worktrees")
	}
	return out
}

// TmpRoots are the scratch roots any write may land in: /tmp and $TMPDIR.
func TmpRoots() []string {
	out := []string{Realish("/tmp")}
	if t := os.Getenv("TMPDIR"); t != "" && filepath.IsAbs(t) {
		if r := Realish(t); r != out[0] {
			out = append(out, r)
		}
	}
	return out
}

var claudeSettings = lazyregexp.New(`(?i)(?:^|[\\/])\.claude[\\/]settings[^\\/]*\.json$`)

// IsClaudeSettings is whether abs is a Claude Code settings file, in HOME or a project.
func IsClaudeSettings(abs string) bool {
	return claudeSettings.MatchString(abs) || claudeSettings.MatchString(Realish(abs))
}

// GitReadEnv is the environment of a read-only git run that keeps the
// caller's GIT_* variables: this process's, with optional locks off, so a
// status or diff never takes .git/index.lock to refresh the index (L320),
// and with the keys that make git run a program neutralised (gitNeutral,
// T250): jhon's own git runs outside the sandbox, and a sandboxed command
// can write the repository's configuration. It knows no folder to read the
// filters' names in, so a command that may run a filter (filterCommands: a
// status, a diff, an archive) runs through ReadGitCmd instead. Nor does it
// honour a replace ref (GIT_NO_REPLACE_OBJECTS, gitNoReplace).
func GitReadEnv() []string {
	return WithGitConfig(append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat", gitNoReplace), neutralGit())
}

// gitNoReplace keeps jhon's own git from honouring refs/replace/* (T250,
// the final re-verify of 62839a7): a sandboxed command can run `git
// replace` in the writable .git and so choose what an object reads as, a
// commit's go.mod or its committed hook among them. jhon reads the objects
// themselves.
const gitNoReplace = "GIT_NO_REPLACE_OBJECTS=1"

// NeutralGitEnv is GitReadEnv with the filter drivers the configuration in
// dir names emptied too (gitFilters): the environment for a program of the
// repository's own that runs git there outside the sandbox, as `jhon
// publish` runs the committed pre-push hook (T250).
func NeutralGitEnv(dir string) []string {
	return WithGitConfig(GitReadEnv(), append(gitFilters(dir, []string{"status"}), gitDiffPrograms(dir)...))
}

// gitDiffPrograms are the diff programs the configuration in dir names
// (diff.external, a driver's textconv or command), each emptied: a program
// of the repository's own that runs git diff, log -p or show then runs
// none (an emptied external diff makes git diff fail instead, closed), as
// ReadGitCmd's --no-ext-diff --no-textconv does for jhon's own (T250). Only
// the keys the configuration names: an empty diff.external given always
// would break every git diff. Read with `git config --name-only`, which
// runs no program; nil when there are none.
func gitDiffPrograms(dir string) [][2]string {
	out, err := ReadGitCmd(dir, "config", "--name-only", "-z", "--get-regexp", `^diff\.(external|.*\.(textconv|command))$`).Output()
	if err != nil {
		return nil
	}
	var keys [][2]string
	for _, k := range strings.Split(string(out), "\x00") {
		if k = strings.TrimSpace(k); k != "" {
			keys = append(keys, [2]string{k, ""})
		}
	}
	return keys
}

// ReadGitCmd is the command ReadGit runs: git in dir, without inherited
// GIT_* variables, with optional locks off, and with the keys that make git
// run a program neutralised (gitNeutral, T250), the repository's filters
// among them for a command that may run one (gitFilters), and an external
// diff and a textconv off for a diff, log or show, and no replace ref
// honoured (gitNoReplace), and a status or a diff with
// --ignore-submodules=dirty (T293 B4). A `git config` runs as written otherwise: it
// runs no program, and a command-line value would stand in for the one it
// reads (core.hooksPath).
func ReadGitCmd(dir string, args ...string) *PinnedCmd {
	return pinnedCmd(gitWithin(GitReadTime(), nil, dir, readArgs(args)...))
}

// readArgs are args as every git of Jhon's runs them: a diff, log or show
// with no external diff or textconv, a status or diff with
// --ignore-submodules=dirty.
func readArgs(args []string) []string {
	if len(args) > 0 && (args[0] == "diff" || args[0] == "log" || args[0] == "show") {
		args = append([]string{args[0], "--no-ext-diff", "--no-textconv"}, args[1:]...)
	}
	// On the command line too, so no submodule.<name>.ignore stands for it (B4).
	if len(args) > 0 && (args[0] == "status" || args[0] == "diff") {
		args = append([]string{args[0], "--ignore-submodules=dirty"}, args[1:]...)
	}
	return args
}

// gitWithin is ReadGitCmd's command bounded by d, with env when it is not
// nil (else ReadGitCmd's).
func gitWithin(d time.Duration, env []string, dir string, args ...string) *exec.Cmd {
	// A folder whose git read stalled once fails at once after: each
	// read would wait the same way (the stall is said once).
	if d > 0 && stalledIn(dir) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Err = errStalled
		return cmd
	}
	if env == nil {
		env = []string{"GIT_OPTIONAL_LOCKS=0", gitNoReplace}
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "GIT_") {
				env = append(env, kv)
			}
		}
		if len(args) == 0 || args[0] != "config" {
			env = WithGitConfig(append(env, "GIT_PAGER=cat"), append(neutralGit(), gitFilters(dir, args)...))
		}
	}
	cmd := boundedGit(d, append([]string{"-C", dir}, args...))
	cmd.Env = env
	return cmd
}

// errStalled is the error of a git read in a folder where one stalled.
var errStalled = errors.New("a git read in this folder did not answer before")

// stalledIn is whether a git read in dir was stopped at its deadline.
func stalledIn(dir string) bool {
	stallsMu.Lock()
	defer stallsMu.Unlock()
	return stalledDirs[dir]
}

// BoundedGitCmd is `git -C dir args` with env, bounded as ReadGitCmd is: for
// a read that keeps the caller's environment (GitReadEnv).
func BoundedGitCmd(env []string, dir string, args ...string) *PinnedCmd {
	cmd := boundedGit(GitReadTime(), append([]string{"-C", dir}, args...))
	cmd.Env = env
	return pinnedCmd(cmd)
}

// GitCmd is ReadGitCmd with no deadline: for git that writes (a config
// entry, a move, an update of a ref) or that may legitimately take long on
// the owner's own source checkout (jhon sync's archive and read-tree, jhon
// publish); never for a read on a hook's path.
func GitCmd(dir string, args ...string) *exec.Cmd { return gitWithin(0, nil, dir, readArgs(args)...) }

// gitReadTime is GitReadTime's value: under the 15 s the shell's status bar
// waits for `jhon status`, so a git Jhon stopped is never left behind by
// one Jhon did not end; GitReadTimeEnv shortens it (tests).
const (
	gitReadTime    = 10 * time.Second
	GitReadTimeEnv = "JHON_GIT_READ_MS"
)

// GitReadTime bounds every git Jhon starts to read (ReadGitCmd, T301, L149
// B1): git waits forever on a FIFO or a device a sandboxed command left
// where git reads a file (HEAD, config and the files it includes, the
// index, refs, .gitignore, .gitattributes), and the sandbox lets it write
// them. Past it git's whole process group is killed, the read fails, and
// the stall is recorded (GitStalls), for the command to say which git
// stalled.
func GitReadTime() time.Duration {
	if ms, err := strconv.Atoi(strings.TrimSpace(os.Getenv(GitReadTimeEnv))); err == nil && ms > 0 {
		if d := time.Duration(ms) * time.Millisecond; d < gitReadTime {
			return d
		}
	}
	return gitReadTime
}

var (
	stallsMu    sync.Mutex
	stalls      []string
	stalledDirs = map[string]bool{}
)

// GitStalls are the git commands this process stopped at their deadline,
// each as "git <args> (in <dir>) did not answer in <d>", in order.
func GitStalls() []string {
	stallsMu.Lock()
	defer stallsMu.Unlock()
	return slices.Clone(stalls)
}

// boundedGit is git with args, ended with its whole process group when d
// passes (no bound for d of 0), the stall recorded.
func boundedGit(d time.Duration, args []string) *exec.Cmd {
	if d <= 0 {
		return exec.Command("git", args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), d)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.WaitDelay = time.Second
	shown, dir := "git "+strings.Join(args, " "), ""
	if len(args) > 1 && args[0] == "-C" {
		shown, dir = "git "+strings.Join(args[2:], " ")+" (in "+args[1]+")", args[1]
	}
	shown += " did not answer in " + d.String()
	stalled := func() {
		stallsMu.Lock()
		stalls = append(stalls, shown)
		stalledDirs[dir] = true
		stallsMu.Unlock()
		cancel()
	}
	groupKill(cmd, stalled)
	return cmd
}

// gitNeutral are the keys jhon's own git, run outside the sandbox, runs
// with whatever the repository's configuration says (T250, L1732: a
// sandboxed command can write .git/config, and a core.fsmonitor there ran
// under jhon's own `git status`): no fsmonitor, hook, pager, editor, ssh
// command but ssh, askpass, ext:: transport, or automatic gc or maintenance
// in the background. Given through GIT_CONFIG_COUNT, after every
// configuration file, they win. An alias never stands for a command git
// has (jhon runs only those), so no alias needs one.
var gitNeutral = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", "/dev/null"},
	{"core.pager", "cat"},
	{"core.editor", "true"},
	{"sequence.editor", "true"},
	{"core.sshCommand", "ssh"},
	{"core.askPass", ""},
	{"protocol.ext.allow", "never"},
	{"gc.auto", "0"},
	{"gc.autoDetach", "false"},
	{"maintenance.auto", "false"},
	// A submodule is a git of its own, whose filter drivers gitFilters never
	// reads: a status or a diff does not look into a submodule's work tree,
	// nor recurses into one, nor summarizes one (T293 B4). A submodule dirty
	// only in its work tree is then not listed.
	{"diff.ignoreSubmodules", "dirty"},
	{"submodule.recurse", "false"},
	{"status.submoduleSummary", "false"},
}

// GitHookEvents are the hook events of githooks(5) (git 2.56). Since git
// 2.54 a hook may be named in the configuration (hook.<name>.command with
// hook.<name>.event), which core.hooksPath does not turn off, so a git run
// that must run no hook sets hook.<event>.enabled=false for each (L1318 b);
// an older git ignores the key.
var GitHookEvents = []string{
	"applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit", "prepare-commit-msg", "commit-msg", "post-commit",
	"pre-rebase", "post-checkout", "post-merge", "pre-push", "pre-receive", "update", "proc-receive", "post-receive", "post-update",
	"reference-transaction", "push-to-checkout", "pre-auto-gc", "post-rewrite", "sendemail-validate", "fsmonitor-watchman", "post-index-change",
}

// neutralGit is gitNeutral and every hook event turned off.
func neutralGit() [][2]string {
	out := slices.Clone(gitNeutral)
	for _, e := range GitHookEvents {
		out = append(out, [2]string{"hook." + e + ".enabled", "false"})
	}
	return out
}

// filterCommands are the git commands that may run a filter driver's
// clean, smudge or process program, checked against git 2.5x (T250 B4): a
// status compares a changed file through its clean filter, mv, rm (with
// --cached too), add and commit clean, checkout-index, read-tree -u and
// worktree add smudge.
var filterCommands = []string{"mv", "rm", "checkout-index", "read-tree", "worktree", "update-index", "status", "diff", "log", "show", "blame", "grep", "add", "checkout", "switch", "restore", "reset", "stash", "merge", "cherry-pick", "rebase", "commit", "archive", "apply", "am", "ls-files"}

// gitFilters are the filter drivers' programs the configuration in dir
// names, each emptied, for a command that may run one (filterCommands):
// git then filters nothing. The names are read with `git config
// --name-only --get-regexp`, which runs no program; nil when there are
// none or they cannot be read.
func gitFilters(dir string, args []string) [][2]string {
	if len(args) == 0 || !slices.Contains(filterCommands, args[0]) {
		return nil
	}
	out, err := ReadGitCmd(dir, "config", "--name-only", "-z", "--get-regexp", `^filter\..*\.(clean|smudge|process)$`).Output()
	if err != nil {
		return nil
	}
	var keys [][2]string
	for _, k := range strings.Split(string(out), "\x00") {
		if k = strings.TrimSpace(k); k != "" {
			keys = append(keys, [2]string{k, ""})
		}
	}
	return keys
}

// WithGitConfig is env with entries given as GIT_CONFIG_KEY_<n> and
// GIT_CONFIG_VALUE_<n> after the env's own GIT_CONFIG_COUNT entries (none
// when the count is not a number), and the count raised to cover them.
func WithGitConfig(env []string, entries [][2]string) []string {
	n := 0
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GIT_CONFIG_COUNT="); ok {
			if c, err := strconv.Atoi(v); err == nil && c > 0 {
				n = c
			}
		}
	}
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == "GIT_CONFIG_COUNT" {
			continue
		}
		if i, ok := gitConfigIndex(k); ok && i >= n {
			continue
		}
		out = append(out, kv)
	}
	for i, e := range entries {
		out = append(out, "GIT_CONFIG_KEY_"+strconv.Itoa(n+i)+"="+e[0], "GIT_CONFIG_VALUE_"+strconv.Itoa(n+i)+"="+e[1])
	}
	return append(out, "GIT_CONFIG_COUNT="+strconv.Itoa(n+len(entries)))
}

// OwnerGitConfig are the entries of the owner's own git configuration, the
// system's then the global ones, whose keys match pattern (a `git config
// --get-regexp` pattern), as git lists them from those files alone: asked
// in / with no repository variable, at most 5 s each. Those files lie where
// no sandboxed command may write (the sandbox keeps the home read-only and
// refuses a line whose global configuration includes one it may change), so
// a key set there is the owner's choice, which a line that neutralises the
// repository's keys adds back after them. git lists each key in lower case,
// and an empty value alone.
func OwnerGitConfig(pattern string) [][2]string {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "GIT_DIR" || k == "GIT_WORK_TREE" || k == "GIT_CONFIG_PARAMETERS" || strings.HasPrefix(k, "GIT_CONFIG_COUNT") || strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
			continue
		}
		env = append(env, kv)
	}
	var out [][2]string
	for _, scope := range []string{"--system", "--global"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, git, "config", scope, "--get-regexp", pattern)
		cmd.Dir, cmd.Env = "/", env
		listing, _ := cmd.Output()
		cancel()
		for _, line := range strings.Split(string(listing), "\n") {
			if line == "" {
				continue
			}
			k, v, _ := strings.Cut(line, " ")
			out = append(out, [2]string{k, v})
		}
	}
	return out
}

// gitConfigIndex is the n of GIT_CONFIG_KEY_<n> or GIT_CONFIG_VALUE_<n>.
func gitConfigIndex(key string) (int, bool) {
	for _, prefix := range []string{"GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"} {
		if v, ok := strings.CutPrefix(key, prefix); ok {
			i, err := strconv.Atoi(v)
			return i, err == nil
		}
	}
	return 0, false
}
