// T331 (S5, S11, L273 F7): the delivery note on a primary's PR for an
// ARCHIVED change names the change, never its archived folder
// (archive-<date>-<change>), reads the member's RED before GREEN the record
// holds, and never tells the agent to move an archive back.

package guards

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// archivedMemberWorkspace is a primary app whose change c, archived at
// openspec/changes/archive/2026-11-18-c/, delivers in member lib, which is
// on branch c with all of the change's code committed.
func archivedMemberWorkspace(t *testing.T) (w wsFixture, archived string) {
	t.Helper()
	w = newWorkspace(t, "openspec/config.yaml")
	support.Write(t, w.app, map[string]string{"openspec/config.yaml": "workspace:\n  lib: ../lib\n"})
	support.Git(t, w.app, "add", "-A")
	support.Git(t, w.app, "commit", "-q", "-m", "ldd")
	w.join(t, w.lib)
	support.Git(t, w.app, "checkout", "-q", "-b", "feat/c")
	archived = "openspec/changes/archive/2026-11-18-c/"
	support.Write(t, w.app, map[string]string{archived + "tasks.md": "## Slice 1: lib side\n\nRepo: lib\n\n- [x] lib task\n"})
	support.Git(t, w.app, "add", "-A")
	support.Git(t, w.app, "commit", "-q", "-m", "archive c")
	support.Git(t, w.lib, "checkout", "-q", "-b", "c")
	support.Write(t, w.lib, map[string]string{"src/a.py": "X = 2\n", "src/test_a.py": "from a import X\n"})
	support.Git(t, w.lib, "add", "-A")
	support.Git(t, w.lib, "commit", "-q", "-m", "fix")
	support.Git(t, w.lib, "remote", "add", "origin", "git@github.com:acme/lib.git")
	return w, archived
}

func TestArchivedChangesMemberRedBeforeGreenCountsOnThePrimarysPR(t *testing.T) {
	t.Parallel()
	w, archived := archivedMemberWorkspace(t)
	// The member's RED then GREEN, recorded on the primary's record while
	// the change was active, archived with it; the primary ran nothing.
	tree := strings.TrimSpace(support.Git(t, w.lib, "rev-parse", "HEAD^{tree}"))
	support.Write(t, w.app, map[string]string{archived + "execution-record.json": `{"repos":{"lib":{"timestamp":"2026-11-18T10:01:00.000Z","working_tree":"` + tree + `","after_working_tree":"` + tree +
		`","executions":[{"project":"src","command":"true","cwd":"src","exit_code":0,"status":"pass","duration_ms":1}],"passed":true,"complete":true,` +
		`"history":[{"timestamp":"2026-11-18T10:00:00.000Z","passed":false}]}}}` + "\n"})
	r := hook(t, w.env, "route-guard", nil, map[string]any{"tool_name": "Bash", "tool_input": cmd("gh pr create --title c --body 'see https://github.com/acme/lib/pull/7'"), "cwd": w.app, "permission_mode": "default"})
	code(t, r, 0, "the archived change's member is ready")
	for _, never := range []string{"archive-2026-11-18-c", "no RED before GREEN", "back to", "is not ready"} {
		if strings.Contains(r.Stdout+r.Stderr, never) {
			t.Errorf("the PR's note says %q: %s%s", never, r.Stdout, r.Stderr)
		}
	}
}

func TestArchivedChangesNotReadyMemberIsNamedWithNoWayBack(t *testing.T) {
	t.Parallel()
	w, archived := archivedMemberWorkspace(t)
	r := hook(t, w.env, "route-guard", nil, map[string]any{"tool_name": "Bash", "tool_input": cmd("gh pr create --title c --body 'see https://github.com/acme/lib/pull/7'"), "cwd": w.app, "permission_mode": "default"})
	r.Stderr = noted(t, r, "an archived change whose member never ran")
	matches(t, r.Stderr, "(?:^|; )delivery note \\(not a refusal; the call ran\\): the change c \\(archived, "+archived+"\\) delivers in members of the workspace too, one PR per repository, the primary's last: member lib is not ready \\(", "names the change and the member")
	matches(t, r.Stderr, "the primary's change c, which the member's branch names, has no RED before GREEN on record", "names the change by its name")
	for _, never := range []string{"archive-2026-11-18-c", "back to", "move "} {
		if strings.Contains(r.Stderr, never) {
			t.Errorf("the note says %q: %s", never, r.Stderr)
		}
	}
}
