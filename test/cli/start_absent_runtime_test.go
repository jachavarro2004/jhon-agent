// T234 S5 (prose/contracts/components.md, R4): `jhon start` and `jhon start
// pi` with their runtime's program not on PATH say what is missing and how
// to get it, never only "exec: <program>: not found"; the exit code stays
// 127, a shell's for a program not found.
package cli

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestStartNamesTheFixWhenItsRuntimeIsNotInstalled(t *testing.T) {
	t.Parallel()
	pin := regexp.MustCompile(`ClaudeCodeVersion\s*=\s*"([^"]+)"`).FindStringSubmatch(support.Read(t, support.Path("engine", "internal", "distribution", "render", "versions.go")))
	if pin == nil {
		t.Fatal("no ClaudeCodeVersion in render/versions.go")
	}
	// newMachine's home holds ~/.pi/jhon/settings.json, as a pi render leaves it.
	m := newMachine(t)
	const missing = "jhon-t234-not-installed"
	for _, c := range []struct {
		args []string
		env  string
		want string
	}{
		{[]string{"start", "--approve-hooks"}, "JHON_CLAUDE=" + missing,
			"jhon: " + missing + " is not on PATH: install Claude Code (npm install -g @anthropic-ai/claude-code@" + pin[1] + ", the command jhon setup names), or name its program with JHON_CLAUDE\n"},
		{[]string{"start", "pi", "--approve-hooks"}, "JHON_PI=" + missing,
			"jhon: " + missing + " is not on PATH: install pi, or name its program with JHON_PI\n"},
	} {
		r := support.Jhon(t, m.plain, append(append([]string{}, m.env...), c.env), c.args...)
		if r.Code != 127 || !strings.HasSuffix(r.Stderr, c.want) || strings.Contains(r.Stderr, "exec: ") || r.Stdout != "" {
			t.Errorf("jhon %s with %s: exit %d, stdout %q, stderr %q; want exit 127 and stderr ending %q", strings.Join(c.args, " "), c.env, r.Code, r.Stdout, r.Stderr, c.want)
		}
	}
}
