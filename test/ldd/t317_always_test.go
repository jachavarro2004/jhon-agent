//go:build !windows

package ldd

// T317 over T274a (odd/tasks/phase2-guards.md): what T274a added prints a
// folder or a command word the owner or the agent chose: `jhon grant
// --always --folder`'s lines and refusals, `--list`'s always lines, the
// ask's always line (a line the owner types: T308's rule, a typable folder
// quoted literally, an untypable one named in words, never on a line), and
// the owner-act refusal naming the program word it read.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// t317Asked is the reason of the ask r's stdout holds; the test fails on
// none.
func t317Asked(t *testing.T, label string, r support.Result) string {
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

func TestT317TheAlwaysLinesAndTheOwnerActsHoldNoRawControl(t *testing.T) {
	t.Parallel()
	root, _ := t317Repo(t)
	// Outside the scratch roots (/tmp, $TMPDIR), where a write is asked.
	out, err := os.MkdirTemp("/var/tmp", "jhon-t317-")
	if err != nil {
		t.Skipf("no folder outside the scratch roots: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(out) })
	if out, err = filepath.EvalSymlinks(out); err != nil {
		t.Fatal(err)
	}
	odd, bad := filepath.Join(out, "o d'ñ"), filepath.Join(out, "b"+t317H)
	askOdd, askBad := filepath.Join(out, "q d'ñ"), filepath.Join(out, "a"+t317H)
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
	t317Clean(t, "grant --always --folder (odd)", r, false)
	// A folder holding controls: granted or refused, in words.
	t317Clean(t, "grant --always --folder (controls)", run("grant", "outside-write", "--always", "--folder", bad), false)
	list := run("grant", "--list")
	t317Clean(t, "grant --list (always)", list, false)
	if !strings.Contains(list.Stdout, "always, writes in "+odd+" (until revoked)") {
		t.Errorf("grant --list does not name %q as it is: %q", odd, list.Stdout)
	}
	t317Clean(t, "grant --revoke --always --folder (controls)", run("grant", "--revoke", "outside-write", "--always", "--folder", bad), false)
	t317Clean(t, "grant --always --folder (not a folder)", run("grant", "outside-write", "--always", "--folder", filepath.Join(out, "n"+t317H)), false)

	// The ask of a write outside the project ends with the always line.
	ask := func(label, dir string) string {
		payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Write", "session_id": "s", "cwd": root,
			"permission_mode": "default", "tool_input": map[string]any{"file_path": filepath.Join(dir, "x.txt"), "content": "x"}}
		r := support.Hook(t, env, "pre-tool", payload, "--agent", "*", "safety-guard", "vcs-guard", ".git", "secrets-guard")
		why := t317Asked(t, label, r)
		for _, l := range t317Bad(why, false) {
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
	t317Clean(t, "owner act by a program word holding controls", refused, true)
}
