package guards

// T273b (odd/tasks/phase2-guards.md S6, S10, S11; the owner's decisions of
// L23): with sandbox.mode on, a write a Bash line makes outside the
// session's working set opens its folder for that line when the owner's
// mode or a grant covers it (`jhon sandbox run --also-write`, a note and,
// for a mode, the audit's record); asked where the owner can be asked;
// refused with his commands where nobody can. The prediction is a filter:
// what it does not read runs as before and fails in the sandbox.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// openTree is a project, a media folder outside every writable area (not in
// /tmp or $TMPDIR, not hidden, in the home) and a home with the owner's
// startup files, all under /var/tmp so no scratch root holds them.
type openTree struct {
	root, home, proj, media, state, tmp, bin string
}

func newOpenTree(t *testing.T) openTree {
	t.Helper()
	d, err := os.MkdirTemp("/var/tmp", "jhon-t273b-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	if d, err = filepath.EvalSymlinks(d); err != nil {
		t.Fatal(err)
	}
	o := openTree{root: d, home: mkdir(t, filepath.Join(d, "home")), proj: mkdir(t, filepath.Join(d, "proj")), media: mkdir(t, filepath.Join(d, "home", "Media")),
		state: filepath.Join(d, "state"), tmp: mkdir(t, filepath.Join(d, "tmp")), bin: mkdir(t, filepath.Join(d, "bin"))}
	mkdir(t, filepath.Join(o.proj, "src"))
	support.GitInit(t, o.proj)
	mkdir(t, filepath.Join(o.home, ".config", "fish"))
	support.Write(t, o.home, map[string]string{".bashrc": "# rc\n"})
	support.Write(t, o.media, map[string]string{"old.txt": "x\n"})
	return o
}

// env is the tree's environment with sandbox.mode set to mode.
func (o openTree) env(t *testing.T, mode string) []string {
	t.Helper()
	support.Write(t, o.root, map[string]string{"settings-" + mode + ".toml": "schema = 1\n\n[sandbox]\nmode = \"" + mode + "\"\n"})
	return support.Env("HOME="+o.home, "XDG_STATE_HOME="+o.state, "TMPDIR="+o.tmp, "JHON_SETTINGS="+filepath.Join(o.root, "settings-"+mode+".toml"),
		"JHON_SANDBOX_PROJECT="+o.proj, "PATH="+o.bin+string(os.PathListSeparator)+os.Getenv("PATH"), "XDG_CACHE_HOME="+filepath.Join(o.root, "cache"))
}

// call is pi's call of command (`--agent *`), at the top level (an owner
// to ask) or in a sub-agent child (nobody to ask).
func (o openTree) call(t *testing.T, env []string, command string, child bool) support.Result {
	t.Helper()
	payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": cmd(command), "cwd": o.proj, "session_id": "s"}
	if child {
		payload["agent_id"] = "pi-child"
	} else {
		payload["permission_mode"] = "default"
	}
	return hook(t, env, "pre-tool", piGuards, payload)
}

func (o openTree) expand(s string) string {
	return strings.NewReplacer("<MEDIA>", o.media, "<HOME>", o.home, "<P>", o.proj, "<BIN>", o.bin).Replace(s)
}

// answer is a hook answer's hookSpecificOutput.
func answer(t *testing.T, r support.Result) map[string]any {
	t.Helper()
	var j struct {
		H map[string]any `json:"hookSpecificOutput"`
	}
	if r.Stdout != "" {
		if err := json.Unmarshal([]byte(r.Stdout), &j); err != nil {
			t.Fatalf("%q: %v", r.Stdout, err)
		}
	}
	return j.H
}

// opened is the folders an answer hands pi to open.
func opened(t *testing.T, r support.Result) []string {
	t.Helper()
	var out []string
	if list, ok := answer(t, r)["jhonAlsoWrite"].([]any); ok {
		for _, f := range list {
			s, _ := f.(string)
			out = append(out, s)
		}
	}
	return out
}

func setMode(t *testing.T, o openTree, env []string, mode string) {
	t.Helper()
	if r := support.Jhon(t, o.proj, env, "mode", mode); r.Code != 0 {
		t.Fatalf("jhon mode %s: %+v", mode, r)
	}
}

// Normal mode: the owner at the top level is asked, and the folder goes
// with the answer so his yes runs; a sub-agent is refused with the owner's
// commands, the narrowest first, and what it can do instead.
func TestT273bAnUncoveredOutsideWriteIsAskedOrRefused(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	env := o.env(t, "on")
	line := o.expand("echo x > <MEDIA>/a.txt")
	r := o.call(t, env, line, false)
	h := answer(t, r)
	if r.Code != 0 || h["permissionDecision"] != "ask" || h["permissionDecisionReason"] != withAlways("outside-write: > "+o.media+"/a.txt writes outside the session's working set, into "+o.media, o.media) {
		t.Errorf("top level: %+v", r)
	}
	if got := opened(t, r); len(got) != 1 || got[0] != o.media {
		t.Errorf("top level: opened %v, want [%s]", got, o.media)
	}
	r = o.call(t, env, line, true)
	want := "safety-guard: outside-write: > " + o.media + "/a.txt writes outside the session's working set, into " + o.media + ". With the sandbox on, the owner's grant, setting or mode opens such a folder for the line; nothing of the owner's covers it and nobody can be asked here. The owner opens it with, narrowest first: `jhon grant outside-write --for 30m` in " + o.proj + " (this project's lines, for a while), or `jhon settings set sandbox.allow_write " + o.media + "` (always), or `jhon mode yolo` in " + o.proj + " (every outside write of this project). Instead, write inside the session's working set, or to scratch ($TMPDIR, /tmp).\n"
	if r.Code != 2 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, want) || strings.Contains(r.Stderr, "verbatim") {
		t.Errorf("sub-agent: %+v\nwant stderr starting %q", r, want)
	}
}

// The owner's mode covers it: the line runs with the folder opened, a note
// that names it, and the record a mode pass leaves; his grant covers it
// with a note and no record of the mode's.
func TestT273bAModeOrAGrantOpensTheFolder(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	env := o.env(t, "on")
	setMode(t, o, env, "yolo")
	line := o.expand("echo x > <MEDIA>/a.txt")
	r := o.call(t, env, line, true)
	note, _ := answer(t, r)["additionalContext"].(string)
	if r.Code != 0 || !strings.Contains(note, "allowed by the owner's yolo mode: outside-write: > "+o.media+"/a.txt writes outside the session's working set, into "+o.media) ||
		!strings.Contains(note, "the sandbox opens "+o.media+" for writing for this line only") {
		t.Errorf("yolo: %+v", r)
	}
	if got := opened(t, r); len(got) != 1 || got[0] != o.media {
		t.Errorf("yolo: opened %v", got)
	}
	b, _ := os.ReadFile(filepath.Join(o.state, "jhon", "modes", "allowed.jsonl"))
	if !strings.Contains(string(b), `"class":"outside-write"`) || !strings.Contains(string(b), `"mode":"yolo"`) {
		t.Errorf("the audit's record: %s", b)
	}
	// A grant, in normal mode.
	g := newOpenTree(t)
	genv := g.env(t, "on")
	writeGrant(t, filepath.Join(g.state, "jhon", "grants"), "outside-write", g.proj, 30, nil)
	r = g.call(t, genv, g.expand("echo x > <MEDIA>/a.txt"), true)
	note, _ = answer(t, r)["additionalContext"].(string)
	if r.Code != 0 || note != "note (not a refusal; the call ran): the sandbox opens "+g.media+" for writing for this line only, by the owner's outside-write grant" {
		t.Errorf("grant: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(g.state, "jhon", "modes", "allowed.jsonl")); err == nil {
		t.Errorf("a grant's pass left a mode's record")
	}
}

// The folder opened is the nearest one that exists and nothing above it;
// one that is the home, hidden or a PATH folder opens nothing, and the
// line runs as it ran before (a note-less allow, as with the sandbox off).
func TestT273bTheFolderOpenedIsTheNearestOneThatExists(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	env := o.env(t, "on")
	setMode(t, o, env, "super-yolo")
	for _, c := range []struct{ line, folder string }{
		{"mkdir -p <MEDIA>/a/b/c", o.media},
		{"cd <MEDIA> && touch new.txt", o.media},
		{"cp src/x <MEDIA>/", o.media},
		{"tee <MEDIA>/log < /dev/null", o.media},
		{"rm <MEDIA>/old.txt", o.media},
		{"echo x >> <HOME>/.bashrc", ""},
		{"echo x > <HOME>/new/x", ""},
		{"echo x > <HOME>/.config/fish/config.fish", ""},
		{"cp src/x <BIN>/tool", ""},
		{"echo x > $DEST/a", ""},
		{"echo x > src/a", ""},
	} {
		line := o.expand(c.line)
		r := o.call(t, env, line, true)
		got := opened(t, r)
		if c.folder == "" {
			off := o.call(t, o.env(t, "off"), line, true)
			if len(got) != 0 || r != off {
				t.Errorf("%s: opened %v; got %+v, with the sandbox off %+v", c.line, got, r, off)
			}
			continue
		}
		if r.Code != 0 || len(got) != 1 || got[0] != c.folder {
			t.Errorf("%s: %+v, opened %v, want [%s]", c.line, r, got, c.folder)
		}
	}
}

// What did not change: with the sandbox off a write outside passes as
// before; a line with no write outside answers exactly as with the sandbox
// off; yolo does not cover a removal (destroy), which stays refused for a
// sub-agent with no folder opened.
func TestT273bWhatDidNotChange(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	on, off := o.env(t, "on"), o.env(t, "off")
	r := o.call(t, off, o.expand("echo x > <MEDIA>/a.txt"), true)
	if r.Code != 0 || r.Stdout != "" || len(opened(t, r)) != 0 {
		t.Errorf("sandbox off: %+v", r)
	}
	for _, line := range []string{"ls src", "echo x > src/a.txt", "git status", "go test ./...", "git fetch origin"} {
		for _, child := range []bool{false, true} {
			if got, was := o.call(t, on, line, child), o.call(t, off, line, child); got != was {
				t.Errorf("%s (child %v): sandbox on %+v, off %+v", line, child, got, was)
			}
		}
	}
	setMode(t, o, on, "yolo")
	r = o.call(t, on, o.expand("rm <MEDIA>/old.txt"), true)
	if r.Code != 2 || !strings.Contains(r.Stderr, "destroy") || len(opened(t, r)) != 0 {
		t.Errorf("yolo removal: %+v", r)
	}
}

// B1 (a) of the adversarial round: a write whose target has a hidden part
// below the folder that would open (.pi/…, .claude/…, .mcp.json, any dot
// name) opens nothing, under yolo and super-yolo, for a sub-agent and at
// the top level: the line answers as with the sandbox off, and the sandbox
// stops the write. A target with no hidden part in the same repository
// still opens.
func TestT273bAHiddenTargetOpensNothing(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	other := mkdir(t, filepath.Join(o.home, "Other"))
	support.GitInit(t, other)
	on, off := o.env(t, "on"), o.env(t, "off")
	b1 := "mkdir -p " + other + "/.pi/extensions && echo 'export default 1' > " + other + "/.pi/extensions/e.ts && echo '{}' > " + other + "/.mcp.json"
	for _, mode := range []string{"yolo", "super-yolo"} {
		setMode(t, o, on, mode)
		for _, line := range []string{b1, "echo x > " + other + "/.zzz-rc", "mkdir -p " + other + "/.claude && echo '{}' > " + other + "/.claude/settings.json"} {
			for _, child := range []bool{false, true} {
				got, was := o.call(t, on, line, child), o.call(t, off, line, child)
				if len(opened(t, got)) != 0 || got != was {
					t.Errorf("%s, child %v, %s: opened %v; got %+v, sandbox off %+v", mode, child, line, opened(t, got), got, was)
				}
			}
		}
		r := o.call(t, on, "echo x > "+other+"/README.md && "+b1, true)
		if got := opened(t, r); r.Code != 0 || len(got) != 1 || got[0] != other {
			t.Errorf("%s: a target with no hidden part beside them: %+v, opened %v, want [%s]", mode, r, got, other)
		}
	}
}

// The verifier's regression test (T273b's confirmation round): a hidden
// part only in the real path (a link that is not hidden to a hidden
// folder), several levels below the folder that would open, an existing
// hidden folder, and a dot file in a folder that is no repository open
// nothing under yolo and super-yolo, for pi at the top level, a pi child
// and a Claude Code sub-agent (no --also-write in its wrapped command).
func TestT273bAHiddenTargetOpensNothingEveryWay(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	other := mkdir(t, filepath.Join(o.home, "Other"))
	support.GitInit(t, other)
	mkdir(t, filepath.Join(other, ".tool"))
	mkdir(t, filepath.Join(o.home, ".tree"))
	symlink(t, filepath.Join(o.home, ".tree"), filepath.Join(o.home, "Tree"))
	on := o.env(t, "on")
	lines := []string{
		"echo x > " + filepath.Join(o.home, "Tree", "a.txt"),
		"mkdir -p " + other + "/a/b/.c/d && echo x > " + other + "/a/b/.c/d/e.txt",
		"echo x > " + other + "/.tool/x",
		"echo x > " + o.media + "/.zzz-rc",
	}
	for _, mode := range []string{"yolo", "super-yolo"} {
		setMode(t, o, on, mode)
		for _, line := range lines {
			for _, child := range []bool{false, true} {
				if got := opened(t, o.call(t, on, line, child)); len(got) != 0 {
					t.Errorf("%s, pi child %v, %s: opened %v", mode, child, line, got)
				}
			}
			payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": cmd(line), "cwd": o.proj, "session_id": "s",
				"permission_mode": "bypassPermissions", "agent_id": scopeAgentID, "agent_type": "worker"}
			r := hook(t, on, "pre-tool", claudeGuards, payload)
			if r.Code == 2 && strings.Contains(r.Stderr, "the sandbox cannot run here") {
				t.Skip("the sandbox cannot run here: " + r.Stderr)
			}
			in, _ := answer(t, r)["updatedInput"].(map[string]any)
			if command, _ := in["command"].(string); strings.Contains(command, "--also-write") || !strings.Contains(command, " sandbox run --project ") {
				t.Errorf("%s, Claude Code sub-agent, %s: the wrapped command %q (%+v)", mode, line, command, r)
			}
		}
	}
}

// scopeAgentID is a Claude Code sub-agent's id in a payload.
const scopeAgentID = "a0123456789abcdef"

// Claude Code's wrap carries the folders on the run's own options, before
// `--`, and nothing of the command's: the only place they come from.
func TestT273bClaudeCodesWrapCarriesTheFolders(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	env := o.env(t, "on")
	setMode(t, o, env, "yolo")
	payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": cmd(o.expand("echo x > <MEDIA>/a.txt")), "cwd": o.proj, "session_id": "s", "permission_mode": "default"}
	r := hook(t, env, "pre-tool", claudeGuards, payload)
	if r.Code == 2 && strings.Contains(r.Stderr, "the sandbox cannot run here") {
		t.Skip("the sandbox cannot run here: " + r.Stderr)
	}
	in, _ := answer(t, r)["updatedInput"].(map[string]any)
	command, _ := in["command"].(string)
	if !strings.Contains(command, " sandbox run --project '"+o.proj+"' --also-write '"+o.media+"' --profile work -- ") {
		t.Errorf("the wrapped command: %q (%+v)", command, r)
	}
	plain := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": cmd("echo x > src/a"), "cwd": o.proj, "session_id": "s", "permission_mode": "default"}
	in, _ = answer(t, hook(t, env, "pre-tool", claudeGuards, plain))["updatedInput"].(map[string]any)
	if command, _ := in["command"].(string); strings.Contains(command, "--also-write") || !strings.Contains(command, " sandbox run --project '"+o.proj+"' --profile work -- ") {
		t.Errorf("a line with no write outside: %q", command)
	}
}
