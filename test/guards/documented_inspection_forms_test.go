// T300 S11: the form the Prism prose tells a reviewer to type works when
// typed. prose/agents/templates/prism-role.md and prism-facet.md give a
// reviewer a block of read-only lines ("Read only the frozen tree"); every
// line of that block, typed as it is written with BASE and CANDIDATE in the
// environment, must pass inspect-guard in both runtimes a reviewer runs
// through (Claude Code's pre-tool render and pi's inspect tool). A refusal
// there is the defect T300 fixes, seen from the reviewer's side: the
// reviewer retries with another shape and the audit reads it as a
// refusal-bypass suspect.

package guards

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// proseReadLines are the bash lines of the "Read only the frozen tree"
// block of one Prism template, with the placeholders a reviewer fills in.
func proseReadLines(t *testing.T, name, commit string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(support.Root(), "prose", "agents", "templates", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	block := regexp.MustCompile("(?s)```bash\n(.*?)```").FindStringSubmatch(string(b))
	if block == nil {
		t.Fatalf("%s: no bash block", name)
	}
	var out []string
	for _, l := range strings.Split(block[1], "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		// The prose names the two hashes `jhon review freeze` printed as
		// <base> and <candidate> (adapted from the round's test, which
		// kept $BASE and $CANDIDATE as the prose wrote them then).
		l = strings.ReplaceAll(l, "<base>", commit)
		l = strings.ReplaceAll(l, "<candidate>", commit)
		l = strings.ReplaceAll(l, "<path>", "svc/orders/handlers.py")
		l = strings.ReplaceAll(l, "<symbol>", "handle")
		l = strings.ReplaceAll(l, "<from>", "100")
		l = strings.ReplaceAll(l, "<to>", "400")
		out = append(out, l)
	}
	return out
}

func TestThePrismProseLinesPassInspectGuard(t *testing.T) {
	t.Parallel()
	dir, commit := inspectionPagingRepo(t)
	for _, name := range []string{"prism-role.md", "prism-facet.md"} {
		for _, command := range proseReadLines(t, name, commit) {
			if strings.HasPrefix(command, "codegraph") || strings.HasPrefix(command, "jhon ") {
				continue // Jhon's own readers, given to the guard as forms.
			}
			t.Run(name+" "+strconv.Quote(command), func(t *testing.T) {
				t.Parallel()
				// Usable word for word: no shell variable, no placeholder left.
				if strings.ContainsAny(command, "$<>") {
					t.Errorf("a line of the prose's block keeps a variable or a placeholder the reviewer cannot type as is: %s", command)
				}
				env := support.Env("BASE="+commit, "CANDIDATE="+commit)
				// pi's inspect tool.
				if r := hook(t, env, "inspect-guard", readOnlyForms,
					map[string]any{"tool_name": "Bash", "cwd": dir, "tool_input": cmd(command)}); r.Code != 0 {
					t.Errorf("pi's inspect tool refuses a line the prose tells a reviewer to type:\n  %s\n  %s", command, strings.TrimSpace(r.Stderr))
				}
				// Claude Code's pre-tool render.
				scratch := realTemp(t)
				support.Write(t, scratch, map[string]string{"settings.toml": "schema = 1\n\n[sandbox]\nmode = \"off\"\n"})
				args := append(append([]string{"--agent", "prism-behavior", "inspect-guard"}, readOnlyForms...),
					"safety-guard", "framework-guard", filepath.Join(scratch, "fw"), "secrets-guard", "route-guard", "jhon-builder")
				if r := hook(t, support.Env("BASE="+commit, "CANDIDATE="+commit, "JHON_SETTINGS="+filepath.Join(scratch, "settings.toml")),
					"pre-tool", args, map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "cwd": dir, "tool_input": cmd(command),
						"agent_id": "a0123456789abcdef", "agent_type": "prism-behavior", "session_id": "s", "permission_mode": "bypassPermissions"}); r.Code != 0 {
					t.Errorf("Claude Code's pre-tool path refuses a line the prose tells a reviewer to type:\n  %s\n  %s", command, strings.TrimSpace(r.Stderr))
				}
			})
		}
	}
}
