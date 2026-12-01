package render

import (
	"regexp"
	"strings"
	"testing"
)

// T301, backported to 0.4.x (T305): every agent's guards entry
// (PreToolUse, the one `jhon hook pre-tool`) blocks its call when the hook fails or times out, with a
// timeout above the guards' own 9 s deadline and far below Claude Code's
// 600 s default; the hooks that gate nothing (PostToolUse's format-edit,
// Stop's context-notice) keep Claude Code's defaults.
func TestT301TheGuardsEntryBlocksOnFailure(t *testing.T) {
	t.Parallel()
	home := renderedHome(t)
	gate := regexp.MustCompile(`(?m)^  PreToolUse:\n    - matcher: ".+"\n      hooks:\n        - type: command\n          command: ".*'hook' 'pre-tool' .*"\n          timeout: 15\n          onFailure: "block"\n(  [A-Z]|$)`)
	agents := renderedAgents(t, home)
	if len(agents) == 0 {
		t.Fatal("no agent rendered")
	}
	for _, name := range agents {
		fm := frontmatter(claudeAgent(t, home, name))
		if !gate.MatchString(fm + "\n") {
			t.Errorf("%s: the PreToolUse entry lacks `timeout: 15` and `onFailure: \"block\"` after its command:\n%s", name, fm)
		}
		if n := strings.Count(fm, "onFailure:"); n != 1 {
			t.Errorf("%s: %d onFailure fields; want only the guards' entry's", name, n)
		}
		if n := strings.Count(fm, "timeout:"); n != 1 {
			t.Errorf("%s: %d timeout fields; want only the guards' entry's", name, n)
		}
	}
}
