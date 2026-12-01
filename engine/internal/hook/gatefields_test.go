package hook

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// T301, backported to 0.4.x (T305): the guards' entry of a rendered agent
// carries `timeout` and `onFailure` after its command (render: gateFields);
// agent-hooks reads the same hooks from it as from one without them.
func TestAgentHooksReadsAGuardsEntryThatBlocksOnFailure(t *testing.T) {
	const command = `"'/x/jhon' 'hook' 'pre-tool' '--agent' 'jhon-orchestrator' 'safety-guard'"`
	plain := "---\nname: jhon-orchestrator\nhooks:\n  PreToolUse:\n    - matcher: \"Bash|Read\"\n      hooks:\n        - type: command\n          command: " + command + "\n" +
		"  PostToolUse:\n    - matcher: \"Edit|Write\"\n      hooks:\n        - type: command\n          command: \"'/x/jhon' 'hook' 'format-edit'\"\n" +
		"  Stop:\n    - hooks:\n        - type: command\n          command: \"'/x/jhon' 'hook' 'context-notice'\"\n---\nbody\n"
	gated := "---\nname: jhon-orchestrator\nhooks:\n  PreToolUse:\n    - matcher: \"Bash|Read\"\n      hooks:\n        - type: command\n          command: " + command + "\n          timeout: 15\n          onFailure: \"block\"\n" +
		"  PostToolUse:\n    - matcher: \"Edit|Write\"\n      hooks:\n        - type: command\n          command: \"'/x/jhon' 'hook' 'format-edit'\"\n" +
		"  Stop:\n    - hooks:\n        - type: command\n          command: \"'/x/jhon' 'hook' 'context-notice'\"\n---\nbody\n"
	read := func(text string) []agentHook {
		p := filepath.Join(t.TempDir(), "a.md")
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		hooks, err := readAgentHooks(p)
		if err != nil {
			t.Fatal(err)
		}
		return hooks
	}
	want, got := read(plain), read(gated)
	if len(want) != 3 || !reflect.DeepEqual(got, want) {
		t.Errorf("with the fields: %+v; without: %+v", got, want)
	}
}
