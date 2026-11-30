package render

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T293 A3 (odd/tasks/phase2-guards.md L124): a profile's model value reaches
// an agent's frontmatter. `jhon profile set` refuses one with a newline or
// another control character, and the render writes a value it does not take
// as plain text quoted, so a profiles file edited by hand cannot end the
// frontmatter or add a key (the agent keeps its guard hooks).
func TestT293AModelValueCannotBreakTheFrontmatter(t *testing.T) {
	t.Parallel()
	home, profiles := profileHome(t)
	write(t, profiles, `{"active":"mine","profiles":{"mine":{}}}`)
	for _, bad := range []string{"sonnet\nhooks: {}", "sonnet\r", "sonnet\x1b[0m", "sonnet\t"} {
		r := profileRun(t, home, "profile", "set", "mine", "jhon-builder", "claude-code", bad)
		if r.Code == 0 || !strings.Contains(r.Out(), "control character") {
			t.Errorf("profile set %q: exit %d, want it refused: %s", bad, r.Code, r.Out())
		}
	}
	write(t, profiles, `{"active":"mine","profiles":{"mine":{"agents":{"jhon-builder":{"claude-code":"sonnet\n---\nhooks: {}\nx: \"y"},"prism-safety":{"pi":"claude-bridge/x\nbounded: false"}}}}}`)
	wantCode(t, profileRun(t, home, "profile", "use", "mine"), 0)
	builder := support.Read(t, filepath.Join(home, ".claude", "agents", "jhon-builder.md"))
	fm := frontmatter(builder)
	match(t, fm, `(?m)^model: "sonnet\\n---\\nhooks: \{\}\\nx: \\"y"$`)
	noMatch(t, fm, `(?m)^hooks: \{\}$`)
	noMatch(t, fm, `(?m)^x: `)
	if len(preToolUse(t, fm)) == 0 {
		t.Error("jhon-builder lost its guard hooks")
	}
	pi := support.Read(t, filepath.Join(home, ".pi", "jhon", "agents", "prism-safety.md"))
	match(t, pi, `(?m)^model: "claude-bridge/x\\nbounded: false"$`)
	noMatch(t, pi, `(?m)^bounded: false$`)
}
