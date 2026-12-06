//go:build !windows

package ldd

// T317 (odd/tasks/phase2-guards.md; S11, S10): a value the project or a
// sandboxed command chooses (a change folder, the project's folder, a
// branch, a file, a workspace member, the test command, a remote) never
// reaches the owner's terminal raw inside a message's words: a carriage
// return or an escape sequence would draw a fake line over a refusal, a
// newline would start a line Jhon never wrote, a bidi override would
// reorder it. The plain output escapes every control and format character
// of such a value as Go writes it (`\x1b`, `\u202e`, `\n`); the --json
// output is the JSON encoder's, which escapes the controls itself.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/jachavarro2004/jhon-agent/test/support"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// hostileValue is a value holding an OSC title sequence (ESC, BEL), a carriage
// return, a C1 control (U+009B, CSI), a bidi override (U+202E) and a
// newline that would start a line reading FAKE.
const hostileValue = "X\x1b]0;own\x07-\r-\u009b-\u202e-\nFAKE"

// credsFile is the name of a credentials file a guard refuses to read.
const credsFile = "." + "env"

// hostileRef is the same for a git ref, which refuses C0 controls: the C1
// control and the bidi override.
const hostileRef = "b-\u009b-\u202e-x"

// dryRunQuote is s as the dry run quotes a command after `sh -c` (typed.Quote):
// in single quotes, a quote inside as '"'"' and a backslash as '"\\"', read
// literally in fish, bash, zsh and sh.
func dryRunQuote(s string) string {
	return "'" + strings.NewReplacer(`'`, `'"'"'`, `\`, `'"\\"'`).Replace(s) + "'"
}

// rawControls are the lines of s holding a character the owner's terminal
// would act on or hide: a control (but a line end and a tab), DEL, a C1
// control, a format character, a line or paragraph separator, an invalid
// UTF-8 byte; and each line a value's newline started. In a JSON document
// only the raw C0 and DEL bytes count: the encoder escapes the rest as it
// chooses.
func rawControls(s string, asJSON bool) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "FAKE") {
			out = append(out, l)
		} else if _, bad := firstRawControl(l, asJSON); bad {
			out = append(out, l)
		}
	}
	return out
}

// firstRawControl is the first character of l rawControls counts.
func firstRawControl(s string, asJSON bool) (rune, bool) {
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		bad := false
		switch {
		case r == '\n' || r == '\t':
		case r < 0x20 || r == 0x7f:
			bad = true
		case asJSON:
		case r == utf8.RuneError && n == 1,
			r >= 0x80 && r <= 0x9f,
			unicode.Is(unicode.Cf, r),
			r == '\u2028' || r == '\u2029':
			bad = true
		}
		if bad {
			return r, true
		}
		i += n
	}
	return 0, false
}

// noRawControl fails t when r's stdout or stderr holds what rawControls finds;
// with asJSON, stdout must also be one JSON document (or one per line).
func noRawControl(t *testing.T, label string, r support.Result, asJSON bool) {
	t.Helper()
	if asJSON {
		out := strings.TrimSpace(r.Stdout)
		if !json.Valid([]byte(out)) {
			for _, l := range strings.Split(out, "\n") {
				if l != "" && !json.Valid([]byte(l)) {
					t.Errorf("%s: stdout is not JSON: %q", label, l)
					break
				}
			}
		}
	}
	for _, s := range []struct {
		name, text string
		asJSON     bool
	}{{"stdout", r.Stdout, asJSON}, {"stderr", r.Stderr, false}} {
		for _, l := range rawControls(s.text, s.asJSON) {
			t.Errorf("%s (exit %d): %s holds a raw control or format character: %q", label, r.Code, s.name, l)
		}
	}
	t.Logf("%s (exit %d):\nstdout %q\nstderr %q", label, r.Code, r.Stdout, r.Stderr)
}

// hostileRepo is a git repository whose folder, change folder, a file, a
// project, a workspace member and the test command hold hostileValue (or what of
// it each can hold), on a branch holding hostileRef, with a remote whose name
// and URL hold them too. It returns the repository and the change's name.
func hostileRepo(t *testing.T) (string, string) {
	t.Helper()
	base := temp(t)
	root := filepath.Join(base, "p"+hostileValue)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	support.GitRepo(t, root)
	change := "c" + hostileValue
	// A YAML key or a quoted scalar holds no line break: the member and the
	// command hold the rest.
	inline := strings.NewReplacer("\r", "", "\n", "").Replace(hostileValue)
	support.Write(t, root, map[string]string{
		"a/go.mod":                           "module example.com/a\n",
		"a/a.go":                             "package a\n",
		"a/f" + hostileValue + ".txt":        "x\n",
		"u" + hostileValue + "/package.json": "{}\n",
		"openspec/changes/" + change + "/tasks.md":        "- [x] done\n",
		"openspec/changes/" + change + "/design.md":       "# Design\n",
		"openspec/changes/k/tasks.md":                     "- [x] done\n",
		"openspec/changes/archive/2026-01-01-k2/tasks.md": "- [x] done\n",
		"q" + hostileValue + "/pyproject.toml":            "[project]\nname = \"q\"\n\n[project.optional-dependencies]\n\"e\\u001b]0;x\\u0007-\\u009b-\\u202e\" = [\"pytest\"]\n\n[tool.pytest.ini_options]\naddopts = \"-q\"\n",
		"q" + hostileValue + "/uv.lock":                   "version = 1\n",
		"openspec/config.yaml": "test_command_override:\n  a: \"true '" + inline + "'\"\n" +
			"workspace:\n  w" + inline + ": ../w" + inline + "\n",
	})
	commit(t, root, "base")
	// What the archived change k2 left behind: its branch, checked out in a
	// linked worktree whose folder holds what of hostileValue git lists (a line
	// break ends git's list).
	support.Git(t, root, "branch", "k2")
	support.Git(t, root, "worktree", "add", "-q", filepath.Join(base, "wt"+inline), "k2")
	support.Git(t, root, "checkout", "-q", "-b", hostileRef)
	support.Git(t, root, "remote", "add", "o"+hostileRef, "file://"+filepath.Join(base, "r"+hostileValue))
	return root, change
}

// TestNoProjectValueReachesTheTerminalRaw runs every command that prints
// a value the project chose over hostileRepo and holds its output to noRawControl.
func TestNoProjectValueReachesTheTerminalRaw(t *testing.T) {
	t.Parallel()
	root, change := hostileRepo(t)
	home := temp(t)
	env := support.Env("JHON_EXECUTIONS_REPORT=", "HOME="+home)
	run := func(args ...string) support.Result { return support.Jhon(t, root, env, args...) }
	for _, c := range []struct {
		label  string
		args   []string
		asJSON bool
	}{
		{"status", []string{"status"}, false},
		{"status change", []string{"status", change}, false},
		{"status --brief", []string{"status", "--brief"}, false},
		{"status --json", []string{"status", "--json"}, true},
		{"init", []string{"init"}, false},
		{"init --json", []string{"init", "--json"}, true},
		{"context", []string{"context", change, "--phase", "apply"}, true},
		{"executions run --dry-run", []string{"executions", "run", change, "--dry-run"}, false},
		{"executions run --affected --dry-run", []string{"executions", "run", change, "--affected", "main", "--dry-run"}, false},
		{"executions run --json", []string{"executions", "run", change, "--json", "--force"}, true},
		{"executions run", []string{"executions", "run", change, "--force"}, false},
		{"executions run --affected", []string{"executions", "run", change, "--affected", "main", "--force"}, false},
		{"executions run unknown change", []string{"executions", "run", "n" + hostileValue}, false},
		{"executions verify", []string{"executions", "verify", change, "--verdict", "pass", "--note", "n"}, false},
		{"deliver check", []string{"deliver", "check", change}, false},
		{"deliver check --json", []string{"deliver", "check", change, "--json"}, true},
		{"deliver check --action merge", []string{"deliver", "check", change, "--action", "merge"}, false},
		{"deliver check unknown change", []string{"deliver", "check", "n" + hostileValue}, false},
		{"risk", []string{"risk", "--base", "main"}, false},
		{"grant", []string{"grant", "push", "--root", root}, false},
		{"grant --list", []string{"grant", "--list"}, false},
		{"grant --revoke", []string{"grant", "--revoke", "push", "--root", root}, false},
		{"mode", []string{"mode", "--root", root}, false},
		{"workspace list", []string{"workspace", "list"}, false},
		{"doctor", []string{"doctor"}, false},
		{"status k (cleanup)", []string{"status", "k"}, false},
		{"archive refused", []string{"archive", "k", "2026-12-01"}, false},
		// T317's adversarial round: the settings' project line, the sandbox's
		// project, a review step's subject, a usage error's argument.
		{"settings", []string{"settings"}, false},
		{"sandbox status", []string{"sandbox", "status"}, false},
		{"review refute", []string{"review", "refute", "--subject", "s" + hostileValue}, false},
		{"unknown command", []string{"z" + hostileValue}, false},
		{"publish usage", []string{"publish", "z" + hostileValue}, false},
	} {
		noRawControl(t, c.label, run(c.args...), c.asJSON)
	}
	// A transcript whose change, working folder, branch and session kind
	// hold hostileValue (the change's name what of it a prompt's line holds).
	esc := func(s string) string { b, _ := json.Marshal(s); return string(b[1 : len(b)-1]) }
	inline := strings.NewReplacer("\r", "", "\n", "").Replace(hostileValue)
	src := support.Fixture("audit", "apply-bypass-archive", "09d545d6-5c4b-4ce1-9282-bb265f244184.jsonl")
	transcript := strings.NewReplacer("add-single-route-test", esc("a"+inline), "/work/testing-jhon", esc(root), `"gitBranch":"main"`, `"gitBranch":"`+esc(hostileValue)+`"`, `"sessionKind":"bg"`, `"sessionKind":"`+esc(hostileValue)+`"`).Replace(support.Read(t, src))
	dir := filepath.Join(temp(t), "s"+hostileValue)
	support.Write(t, dir, map[string]string{"09d545d6-5c4b-4ce1-9282-bb265f244184.jsonl": transcript})
	noRawControl(t, "audit", run("audit", filepath.Join(dir, "09d545d6-5c4b-4ce1-9282-bb265f244184.jsonl")), false)
	// publish over a source with no commit, in a folder holding hostileValue: it
	// names the folder, and pushes nothing (no HEAD).
	source := filepath.Join(temp(t), "j"+hostileValue)
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	support.GitInit(t, source)
	noRawControl(t, "publish", support.Jhon(t, root, support.Env("JHON_ROOT="+source, "HOME="+home), "publish"), false)
}

// TestTheHooksWordsHoldNoRawControl holds the guards' refusals, asks
// and notes over a project folder and a branch holding hostileValue to noRawControl.
func TestTheHooksWordsHoldNoRawControl(t *testing.T) {
	t.Parallel()
	root, _ := hostileRepo(t)
	env := support.Env("JHON_SANDBOX=off", "HOME="+temp(t))
	for _, c := range []struct {
		label string
		hook  string
		args  []string
		input map[string]any
		tool  string
	}{
		{"pre-tool vcs-guard", "pre-tool", []string{"--agent", "worker", "safety-guard", "vcs-guard", ".git", ".hg", ".svn", "scope-guard"}, map[string]any{"file_path": filepath.Join(root, ".git", "config"), "content": "x"}, "Write"},
		{"pre-tool safety-guard", "pre-tool", []string{"--agent", "worker", "safety-guard", "vcs-guard", ".git", ".hg", ".svn", "scope-guard"}, map[string]any{"command": "cat " + filepath.Join(root, ".env")}, "Bash"},
		{"route-guard merge", "route-guard", nil, map[string]any{"command": "gh pr merge 1 --squash"}, "Bash"},
		{"route-guard commit", "route-guard", nil, map[string]any{"command": "git commit -m x"}, "Bash"},
		// T317's adversarial round: every guard's refusal names a path in words.
		{"secrets-guard read", "secrets-guard", nil, map[string]any{"file_path": filepath.Join(root, credsFile)}, "Read"},
		{"pre-tool secrets-guard", "pre-tool", []string{"--agent", "worker", "secrets-guard"}, map[string]any{"file_path": filepath.Join(root, "a", credsFile)}, "Read"},
		{"scope-guard write", "scope-guard", nil, map[string]any{"file_path": filepath.Join(root, "x"+hostileValue, "y.go"), "content": "x"}, "Write"},
		{"framework-guard write", "framework-guard", []string{filepath.Join(root, "fw")}, map[string]any{"file_path": filepath.Join(root, "fw", "x"+hostileValue), "content": "x"}, "Write"},
	} {
		payload := map[string]any{"tool_name": c.tool, "cwd": root, "permission_mode": "default", "tool_input": c.input}
		noRawControl(t, c.label, support.Hook(t, env, c.hook, payload, c.args...), true)
	}
}

// T318 under T317's rule (odd/tasks/phase2-guards.md): every refusal,
// ask and note the base's guard builds, and the shallow no-base reason
// risk, status and deliver check give, interpolates values an agent's line
// or a repository's configuration chooses (a remote's name, a URL, a
// branch, a ref, a refspec, a config key and value, the ssh command). Each
// shows in words with its controls escaped (typed.Shown), and a line to
// type quotes it as a word (typed.Word) or, when it cannot be typed
// safely, gives no line and names it in words (typed.Untypable).

// baseGatedRepo is a repository under LDD on a feature branch, main at its
// base, origin's remote-tracking refs at main and origin/HEAD at
// origin/main.
func baseGatedRepo(t *testing.T) string {
	t.Helper()
	root := filepath.Join(temp(t), "p")
	support.Write(t, root, map[string]string{
		"openspec/config.yaml": "test_command_override:\n  a: \"true\"\n",
		"a/go.mod":             "module example.com/a\n",
		"a/a.go":               "package a\n",
	})
	support.GitInit(t, root)
	commit(t, root, "base")
	support.Git(t, root, "branch", "-M", "main")
	support.Git(t, root, "remote", "add", "origin", "https://github.com/acme/app.git")
	support.Git(t, root, "update-ref", "refs/remotes/origin/main", "main")
	support.Git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "- [ ] 1.1 a\n", "a/a.go": "package a\n\nconst X = 1\n"})
	commit(t, root, "change")
	return root
}

// TestTheBaseGuardsWordsHoldNoRawControl holds route-guard's refusals
// of the base's moves, with hostileValue in what the line or the configuration
// names, to noRawControl, and wants each refused.
func TestTheBaseGuardsWordsHoldNoRawControl(t *testing.T) {
	t.Parallel()
	root := baseGatedRepo(t)
	// A remote the configuration names as main's upstream (a judged one),
	// and a default branch whose name holds what a ref can (hostileRef).
	support.Git(t, root, "config", "branch.main.remote", hostileValue)
	support.Git(t, root, "update-ref", "refs/remotes/origin/"+hostileRef, "main")
	env := support.Env("JHON_SANDBOX=off", "HOME="+temp(t))
	q := dryRunQuote(hostileValue)
	for _, c := range []struct{ label, command string }{
		{"a write to the tracking ref", "git update-ref refs/remotes/origin/main " + q},
		{"a remote renamed", "git remote rename " + q + " other"},
		{"a remote removed", "git remote remove " + q},
		{"a set-url to a local path", "git remote set-url origin " + dryRunQuote("/tmp/r"+hostileValue)},
		{"a set-url --delete", "git remote set-url --delete " + q + " x"},
		{"a shallow fetch from another remote", "git fetch --depth=1 " + dryRunQuote("r"+hostileValue)},
		{"GIT_SSH_COMMAND on a fetch", "GIT_SSH_COMMAND=" + q + " git fetch origin"},
		{"core.sshCommand written", "git config core.sshCommand " + q},
		{"branch.main.remote changed", "git config branch.main.remote " + dryRunQuote("o"+hostileValue)},
		{"main's upstream set", "git branch --set-upstream-to=" + q + " main"},
		{"a fetch refspec from another source", "git fetch origin " + dryRunQuote("s"+hostileValue) + ":refs/remotes/origin/main"},
		{"a URL rewritten", "git config " + dryRunQuote("url./tmp/u"+hostileValue+".insteadOf") + " https://github.com/"},
		{"a section changed", "git config --remove-section " + dryRunQuote("remote."+hostileValue)},
		{"set-head to a branch", "git remote set-head origin " + q},
	} {
		payload := map[string]any{"tool_name": "Bash", "cwd": root, "permission_mode": "default", "tool_input": map[string]any{"command": c.command}}
		r := support.Hook(t, env, "route-guard", payload)
		if r.Code != 2 {
			t.Errorf("%s: exit %d, want 2: %q", c.label, r.Code, r.Stderr)
		}
		noRawControl(t, c.label, r, true)
	}
	// origin/HEAD pointed at a branch whose name holds hostileRef, deleted:
	// the subject names it.
	support.Git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+hostileRef)
	payload := map[string]any{"tool_name": "Bash", "cwd": root, "permission_mode": "default", "tool_input": map[string]any{"command": "git update-ref -d refs/remotes/origin/" + hostileRef}}
	r := support.Hook(t, env, "route-guard", payload)
	if r.Code != 2 {
		t.Errorf("a default named with hostileRef deleted: exit %d: %q", r.Code, r.Stderr)
	}
	noRawControl(t, "a default named with hostileRef deleted", r, true)
	// A fetch mapping the configuration holds, from a branch named with hostileValue.
	support.Git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	support.Git(t, root, "config", "--add", "remote.origin.fetch", "+refs/heads/"+hostileValue+":refs/remotes/origin/main")
	payload["tool_input"] = map[string]any{"command": "git fetch origin"}
	r = support.Hook(t, env, "route-guard", payload)
	if r.Code != 2 {
		t.Errorf("a configured mapping: exit %d: %q", r.Code, r.Stderr)
	}
	noRawControl(t, "a configured mapping", r, true)
}

// shallowCloneRepo is a shallow clone, on a feature branch, of a repository
// whose main and feature share their base, with origin's refs gone and
// main's upstream remote named remote: its base cannot be named, and the
// fix names that remote. It returns the clone and the change's name.
func shallowCloneRepo(t *testing.T, remote string) (string, string) {
	t.Helper()
	src := baseGatedRepo(t)
	scratch := temp(t)
	bare := filepath.Join(scratch, "origin.git")
	support.Git(t, scratch, "clone", "-q", "--bare", src, bare)
	support.Git(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
	clone := filepath.Join(scratch, "ci")
	support.Git(t, scratch, "-c", "protocol.file.allow=always", "clone", "-q", "--depth=1", "--no-single-branch", "file://"+bare, clone)
	support.Git(t, clone, "checkout", "-q", "main")
	support.Git(t, clone, "checkout", "-q", "feat")
	support.Git(t, clone, "update-ref", "--no-deref", "-d", "refs/remotes/origin/HEAD")
	for _, r := range []string{"main", "feat"} {
		support.Git(t, clone, "update-ref", "-d", "refs/remotes/origin/"+r)
	}
	support.Git(t, clone, "config", "branch.main.remote", remote)
	return clone, "c1"
}

// TestTheShallowReasonHoldsNoRawControl: risk, status and deliver
// check in the shallow no-base state, main's remote named with hostileValue, give
// no raw control and no line to type for it (the remote named in words).
func TestTheShallowReasonHoldsNoRawControl(t *testing.T) {
	t.Parallel()
	clone, change := shallowCloneRepo(t, hostileValue)
	env := support.Env("JHON_EXECUTIONS_REPORT=", "HOME="+temp(t))
	for _, c := range []struct {
		label  string
		args   []string
		asJSON bool
	}{
		{"risk", []string{"risk"}, false},
		{"risk --json", []string{"risk", "--json"}, true},
		{"status", []string{"status", change}, false},
		{"status --json", []string{"status", change, "--json"}, true},
		{"deliver check", []string{"deliver", "check", change}, false},
		{"deliver check --action merge", []string{"deliver", "check", change, "--action", "merge"}, false},
		{"executions run --affected --dry-run", []string{"executions", "run", change, "--affected", "--dry-run"}, false},
	} {
		r := support.Jhon(t, clone, env, c.args...)
		if !strings.Contains(r.Stdout+r.Stderr, "the change's base cannot be named") {
			t.Errorf("%s: the reason is not given: %q %q", c.label, r.Stdout, r.Stderr)
		}
		if strings.Contains(r.Stdout+r.Stderr, "git fetch --unshallow") {
			t.Errorf("%s: a line to type names a remote that cannot be typed safely: %q %q", c.label, r.Stdout, r.Stderr)
		}
		noRawControl(t, c.label, r, c.asJSON)
	}
}

// TestTheUnshallowLineRunsWhenPasted: with main's remote named with a
// space and a quote (a folder holding the repository, as git reads a
// remote that is not configured), the line risk names runs when pasted in
// each shell installed, and unshallows the clone.
func TestTheUnshallowLineRunsWhenPasted(t *testing.T) {
	t.Parallel()
	const remote = "o p'q"
	unshallow := regexp.MustCompile("`(git fetch --unshallow [^`]*)`")
	for _, shell := range []string{"sh", "bash", "zsh", "fish"} {
		if _, err := exec.LookPath(shell); err != nil {
			t.Logf("%s is not installed: skipped", shell)
			continue
		}
		clone, change := shallowCloneRepo(t, remote)
		support.Git(t, filepath.Dir(clone), "clone", "-q", "--bare", filepath.Join(filepath.Dir(clone), "origin.git"), filepath.Join(clone, remote))
		env := support.Env("HOME=" + temp(t))
		r := support.Jhon(t, clone, env, "risk")
		m := unshallow.FindStringSubmatch(r.Stdout)
		if m == nil {
			t.Fatalf("%s: risk names no unshallow line: %q", shell, r.Stdout)
		}
		if want := "git fetch --unshallow 'o p'\"'\"'q'"; m[1] != want {
			t.Errorf("%s: the line %q, want %q", shell, m[1], want)
		}
		s := support.Jhon(t, clone, env, "status", change)
		if !strings.Contains(s.Stdout, "\ncommand     "+m[1]+"\n") {
			t.Errorf("%s: status's command: %q", shell, s.Stdout)
		}
		p := support.Run(t, support.Cmd{Args: []string{shell, "-c", m[1]}, Dir: clone, Env: support.Env("HOME=" + temp(t))})
		if p.Code != 0 {
			t.Errorf("%s: the pasted line failed: exit %d: %q", shell, p.Code, p.Stderr)
		}
		if got := strings.TrimSpace(support.Git(t, clone, "rev-parse", "--is-shallow-repository")); got != "false" {
			t.Errorf("%s: still shallow after the pasted line", shell)
		}
		if _, err := os.Stat(filepath.Join(clone, remote, "HEAD")); err != nil {
			t.Errorf("%s: the remote folder: %v", shell, err)
		}
	}
}

// T317 over T274a (odd/tasks/phase2-guards.md): what T274a added prints a
// folder or a command word the owner or the agent chose: `jhon grant
// --always --folder`'s lines and refusals, `--list`'s always lines, the
// ask's always line (a line the owner types: T308's rule, a typable folder
// quoted literally, an untypable one named in words, never on a line), and
// the owner-act refusal naming the program word it read.

// askedReason is the reason of the ask r's stdout holds; the test fails on
// none.
func askedReason(t *testing.T, label string, r support.Result) string {
	t.Helper()
	var j struct {
		Out struct {
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &j); err != nil || j.Out.Decision != "ask" {
		t.Fatalf("%s: no ask (exit %d, %v): %q %q", label, r.Code, err, r.Stdout, r.Stderr)
	}
	return j.Out.Reason
}

func TestTheAlwaysLinesAndTheOwnerActsHoldNoRawControl(t *testing.T) {
	t.Parallel()
	root, _ := hostileRepo(t)
	// Outside the scratch roots (/tmp, $TMPDIR), where a write is asked.
	out, err := os.MkdirTemp("/var/tmp", "jhon-t317-")
	if err != nil {
		t.Skipf("no folder outside the scratch roots: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(out) })
	if out, err = filepath.EvalSymlinks(out); err != nil {
		t.Fatal(err)
	}
	odd, bad := filepath.Join(out, "o d'ñ"), filepath.Join(out, "b"+hostileValue)
	askOdd, askBad := filepath.Join(out, "q d'ñ"), filepath.Join(out, "a"+hostileValue)
	for _, d := range []string{odd, bad, askOdd, askBad} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	settings := filepath.Join(temp(t), "settings.toml")
	support.Write(t, filepath.Dir(settings), map[string]string{"settings.toml": "[sandbox]\nmode = \"off\"\n"})
	env := support.Env("HOME="+temp(t), "XDG_STATE_HOME="+temp(t), "JHON_SETTINGS="+settings)
	run := func(args ...string) support.Result { return support.Jhon(t, root, env, args...) }

	// A typable folder holding a space, a quote and a non-ASCII letter: granted
	// and listed as it is.
	r := run("grant", "outside-write", "--always", "--folder", odd)
	if r.Code != 0 || !strings.Contains(r.Stdout, ": writes in "+odd+" (until revoked)") {
		t.Errorf("grant --always --folder %q: exit %d %q %q", odd, r.Code, r.Stdout, r.Stderr)
	}
	noRawControl(t, "grant --always --folder (odd)", r, false)
	// A folder holding controls: granted or refused, in words.
	noRawControl(t, "grant --always --folder (controls)", run("grant", "outside-write", "--always", "--folder", bad), false)
	list := run("grant", "--list")
	noRawControl(t, "grant --list (always)", list, false)
	if !strings.Contains(list.Stdout, "always, writes in "+odd+" (until revoked)") {
		t.Errorf("grant --list does not name %q as it is: %q", odd, list.Stdout)
	}
	noRawControl(t, "grant --revoke --always --folder (controls)", run("grant", "--revoke", "outside-write", "--always", "--folder", bad), false)
	noRawControl(t, "grant --always --folder (not a folder)", run("grant", "outside-write", "--always", "--folder", filepath.Join(out, "n"+hostileValue)), false)

	// The ask of a write outside the project ends with the always line.
	ask := func(label, dir string) string {
		payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Write", "session_id": "s", "cwd": root,
			"permission_mode": "default", "tool_input": map[string]any{"file_path": filepath.Join(dir, "x.txt"), "content": "x"}}
		r := support.Hook(t, env, "pre-tool", payload, "--agent", "*", "safety-guard", "vcs-guard", ".git", "secrets-guard")
		why := askedReason(t, label, r)
		for _, l := range rawControls(why, false) {
			t.Errorf("%s: the ask holds a raw control or format character: %q", label, l)
		}
		return why
	}
	why := ask("ask under a folder holding controls", askBad)
	if !strings.Contains(why, "\nalways, until the owner revokes it: ") || !strings.Contains(why, "cannot be typed safely") || strings.Contains(why, "--folder "+askBad) {
		t.Errorf("the always line names a folder holding controls other than in words: %q", why)
	}
	// A typable folder's line, typed in fish, bash, zsh or sh, grants exactly it.
	why = ask("ask under an odd folder", askOdd)
	if !strings.Contains(why, "\nalways, until the owner revokes it: `jhon grant outside-write --always --folder ") {
		t.Errorf("the always line is not a line of its own: %q", why)
	}
	shells.Literal(t, shells.Cut(t, why, "jhon grant outside-write", "`"),
		[][]string{{"jhon", "grant", "outside-write", "--always", "--folder", askOdd}}, shells.Options{Stubs: []string{"jhon"}})

	// An owner's act by a program word holding controls is refused in words
	// (no `;` in it: the shell would end the command there).
	word := "/tmp/x\x1b[2J\x07-\r-\u009b-\u202e"
	payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "session_id": "s", "cwd": root,
		"permission_mode": "default", "tool_input": map[string]any{"command": word + " grant {--always,push}"}}
	refused := support.Hook(t, env, "safety-guard", payload)
	if refused.Code != 2 || !strings.Contains(refused.Stderr, "jhon under another name") {
		t.Errorf("the owner's act is not refused as one: exit %d %q", refused.Code, refused.Stderr)
	}
	noRawControl(t, "owner act by a program word holding controls", refused, true)
}
