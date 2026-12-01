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
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t317H is a value holding an OSC title sequence (ESC, BEL), a carriage
// return, a C1 control (U+009B, CSI), a bidi override (U+202E) and a
// newline that would start a line reading FAKE.
const t317H = "X\x1b]0;own\x07-\r-\u009b-\u202e-\nFAKE"

// t317Creds is the name of a credentials file a guard refuses to read.
const t317Creds = "." + "env"

// t317Ref is the same for a git ref, which refuses C0 controls: the C1
// control and the bidi override.
const t317Ref = "b-\u009b-\u202e-x"

// t317Quote is s as the dry run quotes a command after `sh -c` (typed.Quote):
// in single quotes, a quote inside as '"'"' and a backslash as '"\\"', read
// literally in fish, bash, zsh and sh.
func t317Quote(s string) string {
	return "'" + strings.NewReplacer(`'`, `'"'"'`, `\`, `'"\\"'`).Replace(s) + "'"
}

// t317Bad are the lines of s holding a character the owner's terminal
// would act on or hide: a control (but a line end and a tab), DEL, a C1
// control, a format character, a line or paragraph separator, an invalid
// UTF-8 byte; and each line a value's newline started. In a JSON document
// only the raw C0 and DEL bytes count: the encoder escapes the rest as it
// chooses.
func t317Bad(s string, asJSON bool) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "FAKE") {
			out = append(out, l)
		} else if _, bad := t317BadChar(l, asJSON); bad {
			out = append(out, l)
		}
	}
	return out
}

// t317BadChar is the first character of l t317Bad counts.
func t317BadChar(s string, asJSON bool) (rune, bool) {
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

// t317Clean fails t when r's stdout or stderr holds what t317Bad finds;
// with asJSON, stdout must also be one JSON document (or one per line).
func t317Clean(t *testing.T, label string, r support.Result, asJSON bool) {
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
		for _, l := range t317Bad(s.text, s.asJSON) {
			t.Errorf("%s (exit %d): %s holds a raw control or format character: %q", label, r.Code, s.name, l)
		}
	}
	t.Logf("%s (exit %d):\nstdout %q\nstderr %q", label, r.Code, r.Stdout, r.Stderr)
}

// t317Repo is a git repository whose folder, change folder, a file, a
// project, a workspace member and the test command hold t317H (or what of
// it each can hold), on a branch holding t317Ref, with a remote whose name
// and URL hold them too. It returns the repository and the change's name.
func t317Repo(t *testing.T) (string, string) {
	t.Helper()
	base := temp(t)
	root := filepath.Join(base, "p"+t317H)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	support.GitRepo(t, root)
	change := "c" + t317H
	// A YAML key or a quoted scalar holds no line break: the member and the
	// command hold the rest.
	inline := strings.NewReplacer("\r", "", "\n", "").Replace(t317H)
	support.Write(t, root, map[string]string{
		"a/go.mod":                    "module example.com/a\n",
		"a/a.go":                      "package a\n",
		"a/f" + t317H + ".txt":        "x\n",
		"u" + t317H + "/package.json": "{}\n",
		"openspec/changes/" + change + "/tasks.md":        "- [x] done\n",
		"openspec/changes/" + change + "/design.md":       "# Design\n",
		"openspec/changes/k/tasks.md":                     "- [x] done\n",
		"openspec/changes/archive/2026-01-01-k2/tasks.md": "- [x] done\n",
		"q" + t317H + "/pyproject.toml":                   "[project]\nname = \"q\"\n\n[project.optional-dependencies]\n\"e\\u001b]0;x\\u0007-\\u009b-\\u202e\" = [\"pytest\"]\n\n[tool.pytest.ini_options]\naddopts = \"-q\"\n",
		"q" + t317H + "/uv.lock":                          "version = 1\n",
		"openspec/config.yaml": "test_command_override:\n  a: \"true '" + inline + "'\"\n" +
			"workspace:\n  w" + inline + ": ../w" + inline + "\n",
	})
	commit(t, root, "base")
	// What the archived change k2 left behind: its branch, checked out in a
	// linked worktree whose folder holds what of t317H git lists (a line
	// break ends git's list).
	support.Git(t, root, "branch", "k2")
	support.Git(t, root, "worktree", "add", "-q", filepath.Join(base, "wt"+inline), "k2")
	support.Git(t, root, "checkout", "-q", "-b", t317Ref)
	support.Git(t, root, "remote", "add", "o"+t317Ref, "file://"+filepath.Join(base, "r"+t317H))
	return root, change
}

// TestT317NoProjectValueReachesTheTerminalRaw runs every command that prints
// a value the project chose over t317Repo and holds its output to t317Clean.
func TestT317NoProjectValueReachesTheTerminalRaw(t *testing.T) {
	t.Parallel()
	root, change := t317Repo(t)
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
		{"executions run unknown change", []string{"executions", "run", "n" + t317H}, false},
		{"executions verify", []string{"executions", "verify", change, "--verdict", "pass", "--note", "n"}, false},
		{"deliver check", []string{"deliver", "check", change}, false},
		{"deliver check --json", []string{"deliver", "check", change, "--json"}, true},
		{"deliver check --action merge", []string{"deliver", "check", change, "--action", "merge"}, false},
		{"deliver check unknown change", []string{"deliver", "check", "n" + t317H}, false},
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
		{"review refute", []string{"review", "refute", "--subject", "s" + t317H}, false},
		{"unknown command", []string{"z" + t317H}, false},
		{"publish usage", []string{"publish", "z" + t317H}, false},
	} {
		t317Clean(t, c.label, run(c.args...), c.asJSON)
	}
	// A transcript whose change, working folder, branch and session kind
	// hold t317H (the change's name what of it a prompt's line holds).
	esc := func(s string) string { b, _ := json.Marshal(s); return string(b[1 : len(b)-1]) }
	inline := strings.NewReplacer("\r", "", "\n", "").Replace(t317H)
	src := support.Fixture("audit", "apply-bypass-archive", "09d545d6-5c4b-4ce1-9282-bb265f244184.jsonl")
	transcript := strings.NewReplacer("add-single-route-test", esc("a"+inline), "/work/testing-jhon", esc(root), `"gitBranch":"main"`, `"gitBranch":"`+esc(t317H)+`"`, `"sessionKind":"bg"`, `"sessionKind":"`+esc(t317H)+`"`).Replace(support.Read(t, src))
	dir := filepath.Join(temp(t), "s"+t317H)
	support.Write(t, dir, map[string]string{"09d545d6-5c4b-4ce1-9282-bb265f244184.jsonl": transcript})
	t317Clean(t, "audit", run("audit", filepath.Join(dir, "09d545d6-5c4b-4ce1-9282-bb265f244184.jsonl")), false)
	// publish over a source with no commit, in a folder holding t317H: it
	// names the folder, and pushes nothing (no HEAD).
	source := filepath.Join(temp(t), "j"+t317H)
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	support.GitInit(t, source)
	t317Clean(t, "publish", support.Jhon(t, root, support.Env("JHON_ROOT="+source, "HOME="+home), "publish"), false)
}

// TestT317TheHooksWordsHoldNoRawControl holds the guards' refusals, asks
// and notes over a project folder and a branch holding t317H to t317Clean.
func TestT317TheHooksWordsHoldNoRawControl(t *testing.T) {
	t.Parallel()
	root, _ := t317Repo(t)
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
		{"secrets-guard read", "secrets-guard", nil, map[string]any{"file_path": filepath.Join(root, t317Creds)}, "Read"},
		{"pre-tool secrets-guard", "pre-tool", []string{"--agent", "worker", "secrets-guard"}, map[string]any{"file_path": filepath.Join(root, "a", t317Creds)}, "Read"},
		{"scope-guard write", "scope-guard", nil, map[string]any{"file_path": filepath.Join(root, "x"+t317H, "y.go"), "content": "x"}, "Write"},
		{"framework-guard write", "framework-guard", []string{filepath.Join(root, "fw")}, map[string]any{"file_path": filepath.Join(root, "fw", "x"+t317H), "content": "x"}, "Write"},
	} {
		payload := map[string]any{"tool_name": c.tool, "cwd": root, "permission_mode": "default", "tool_input": c.input}
		t317Clean(t, c.label, support.Hook(t, env, c.hook, payload, c.args...), true)
	}
}
