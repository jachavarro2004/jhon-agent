//go:build !windows

package cli

// T308 verifier probe: `jhon executions forget <project>`, which the
// executions notes tell the owner to run (mostlyFailedNote, unheldWhy),
// names a project folder the repository chooses; typed in fish, bash, zsh
// or sh, it must run jhon on exactly that folder and nothing else.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/execution"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

func TestT308vExecutionsForgetLineIsLiteralInEveryShell(t *testing.T) {
	t.Setenv("JHON_ROOT", repoRoot(t))
	for _, n := range []string{"semi;touch MARK4", "a&&touch MARK5", "$HOME$(touch MARK1)", "sp ace"} {
		root := t308Root(t)
		dir := filepath.Join(root, n)
		if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte("[project]\nname = \"x\"\n\n[tool.pytest.ini_options]\ntestpaths = [\"tests\"]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tests", "test_x.py"), []byte("def test_x():\n    assert True\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		resolved, err := discover.ProjectsFor(root)
		if err != nil {
			t.Fatal(err)
		}
		p := ""
		for _, rp := range resolved.Projects {
			if rp.Path == n || filepath.Base(rp.Path) == n {
				p = rp.Path
			}
		}
		if p == "" {
			t.Fatalf("discovery did not find the project in %q: %+v", n, resolved.Projects)
		}
		for name, msg := range map[string]string{
			"mostlyFailedNote": mostlyFailedNote(p, execution.Reach{}),
			"unheldWhy":        unheldWhy(p, execution.Unheld{}),
		} {
			line := shells.Cut(t, msg, "jhon executions forget ", "`")
			t.Logf("%s prints %q", name, line)
			shells.Literal(t, line, [][]string{{"jhon", "executions", "forget", p}}, shells.Options{Stubs: []string{"jhon"}, Dir: root})
		}
	}
}
