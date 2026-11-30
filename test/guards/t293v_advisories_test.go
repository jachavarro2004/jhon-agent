// T293's advisories after the adversarial round (odd/tasks/phase2-guards.md
// L124): A4, the paths JHON_PROFILES and JHON_GO_CACHE name are the writes
// they are (U7's rule); A5, a removal of a runtime's projection is refused
// naming the projection.

package guards

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestT293VTheProfilesAndGoCachePathsAreWrites(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for _, line := range []string{
		"JHON_PROFILES=<H>/.claude/agents/p.json jhon profile new fast",
		"JHON_PROFILES=<H>/.local/state/jhon/grants/x.json jhon profile set fast model sonnet",
		"JHON_GO_CACHE=<H>/.local/share/jhon jhon sync",
		"env JHON_GO_CACHE=<H>/.config/jhon jhon release pack",
	} {
		for who, o := range ownCallers {
			if r := s.bash(t, x(line), o); r.Code != 2 {
				t.Errorf("%s, %s: exit %d, want it refused as a write into Jhon's folders: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	for _, line := range []string{"JHON_PROFILES=<TMP>/p.json jhon profile new fast", "JHON_GO_CACHE=<TMP>/go jhon release pack", "jhon profile use fast"} {
		if r := s.bash(t, x(line), top()); r.Code != 0 || strings.Contains(r.Stdout, `"ask"`) {
			t.Errorf("%s: exit %d, want it allowed: %s%s", line, r.Code, r.Stdout, r.Stderr)
		}
	}
}

// The hook's home is the owner's (sgHome, outside every scratch root, as the
// package's other removal tests of protected home paths have it): a removal
// of its runtime's projection is refused naming the projection. A home that
// lies inside a scratch root ($TMPDIR, /tmp) is a scratch home: there the
// deletion rule's scratch roots come first, for a projection as for
// ~/.config/jhon (main's reading, T128f), so the removal passes, while a
// write into it stays refused. Both homes are placed here, never left to
// where the test's own TMPDIR puts the scratch.
func TestT293VARemovalOfAProjectionNamesIt(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, line := range []string{"rm " + sgHome + "/.claude/agents/jhon-builder.md", "rm -r " + sgHome + "/.pi/agent/settings.json"} {
		for who, o := range ownCallers {
			if r := s.bash(t, line, o); r.Code != 2 || !strings.Contains(r.Stderr, "a runtime's projection of Jhon") {
				t.Errorf("%s, %s: exit %d, want the refusal naming the projection: %s", who, line, r.Code, r.Stderr)
			}
		}
	}
	// A scratch home inside the hook's own TMPDIR.
	scratch := s
	home := filepath.Join(s.tmp, "home")
	support.Write(t, home, map[string]string{".claude/agents/jhon-builder.md": "x\n"})
	scratch.env = append(append([]string{}, s.env...), "HOME="+home)
	if r := scratch.bash(t, "rm "+home+"/.claude/agents/jhon-builder.md", top()); r.Code != 0 || strings.Contains(r.Stdout, `"ask"`) {
		t.Errorf("a removal in a scratch home's projection: exit %d, want it passed as scratch: %s%s", r.Code, r.Stdout, r.Stderr)
	}
	if r := scratch.bash(t, "echo x > "+home+"/.claude/agents/jhon-builder.md", top()); r.Code != 2 || !strings.Contains(r.Stderr, "a runtime's projection of Jhon") {
		t.Errorf("a write into a scratch home's projection: exit %d, want it refused: %s", r.Code, r.Stderr)
	}
}
