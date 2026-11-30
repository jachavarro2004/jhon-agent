package render

import (
	"strings"
	"testing"
)

// T293 U8 (odd/tasks/t293-design.md Class 5): Claude Code's Monitor runs a
// shell command as Bash does, and the hooks judge it as a Bash line (T292):
// every guard that judges Bash takes Monitor in guard.Matchers too, so the
// rendered PreToolUse matcher of every agent that holds Bash names Monitor,
// right after Bash, and `jhon hook pre-tool --matchers` says so.
func TestT293MonitorIsInEveryBashAgentsMatcher(t *testing.T) {
	t.Parallel()
	home := renderedHome(t)
	seen := 0
	for _, name := range renderedAgents(t, home) {
		fm := frontmatter(claudeAgent(t, home, name))
		if !contains(claudeTools(fm), "Bash") {
			continue
		}
		for _, h := range hookSection(t, fm, "PreToolUse") {
			if guardName(h.command) != "pre-tool" {
				continue
			}
			seen++
			if !strings.Contains("|"+h.matcher+"|", "|Bash|Monitor|") {
				t.Errorf("%s: the PreToolUse matcher %q does not name Monitor after Bash", name, h.matcher)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no agent with Bash has a pre-tool entry")
	}
	for guard, tools := range preToolMatchers(t) {
		if strings.Contains("|"+tools+"|", "|Bash|") && !strings.Contains("|"+tools+"|", "|Bash|Monitor|") {
			t.Errorf("%s takes Bash but not Monitor: %s", guard, tools)
		}
	}
}
