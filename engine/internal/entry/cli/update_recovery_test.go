package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
)

func TestInteractiveRollbackRecoversWhenToolRefuses(t *testing.T) {
	home := toolHome(t, "schema = 1\n\n[runtimes]\nclaude_code = true\npi = false\n", "0.2.0", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local/state"))
	share := filepath.Join(home, ".local/share/jhon")
	const before = "releases/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	current := filepath.Join(share, "current")
	md := filepath.Join(home, ".claude/CLAUDE.md")
	const text = "owner content\n<!-- jhon:start -->\nprior\n<!-- jhon:end -->\n"
	must(t, os.MkdirAll(filepath.Dir(md), 0o755))
	must(t, os.WriteFile(md, []byte(text), 0o640))
	for _, ver := range []string{"0.1.0", "0.2.0"} {
		commit := strings.Repeat(map[string]string{"0.1.0": "a", "0.2.0": "b"}[ver], 40)
		binary := filepath.Join(share, "releases", commit, release.Binary)
		must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
		must(t, os.WriteFile(binary, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
render-engine:--preflight) echo ready;;
render-engine:--install) echo incoming > "$HOME/.claude/CLAUDE.md";;
esac
`, ver, commit), 0o755))
	}
	must(t, os.Symlink(before, current))
	first, last := update.Tool{Binary: "first"}, update.Tool{Binary: "last"}
	const prior = "../share/first/0.2.0/bin/first"
	p := seedTool(t, first, home, prior, "0.1.0", "0.2.0")
	q := seedTool(t, last, home, "0.2.0", "0.1.0", "0.2.0")
	must(t, os.WriteFile(filepath.Join(q.Dir, "0.1.0", "extra"), []byte("unverified"), 0o644))
	saved := updateToolList
	t.Cleanup(func() { updateToolList = saved })
	updateToolList = func() []update.Tool { return []update.Tool{first, last} }
	u := &tuiUpdater{r: release.Roots{Share: share}}
	const want = "last: ~/.local/share/last/0.1.0 is not the last 0.1.0 jhon installed (its files differ, or jhon did not install it); nothing was changed"
	if err := u.Rollback("0.1.0"); err == nil || err.Error() != want {
		t.Errorf("rollback error = %v; want %s", err, want)
	}
	assertRestored := func(t *testing.T) {
		t.Helper()
		for path, want := range map[string]string{current: before, p.Link: prior, q.Link: filepath.Join(q.Dir, "0.2.0/bin/last")} {
			if got, err := os.Readlink(path); err != nil || got != want {
				t.Errorf("%s = %q (%v); want %s", path, got, err, want)
			}
		}
		if got, err := os.ReadFile(md); err != nil || string(got) != text {
			t.Errorf("generated projection = %q (%v); want %q", got, err, text)
		}
		if entries, err := os.ReadDir(filepath.Dir(p.Link)); err != nil || len(entries) != 2 {
			t.Errorf("tool receipt residue: %v (%v)", entries, err)
		}
	}
	assertRestored(t)
	must(t, os.Rename(filepath.Join(q.Dir, "0.1.0", "extra"), filepath.Join(home, "retained-extra")))
	must(t, u.Rollback("0.1.0"))
	if got, err := os.Readlink(p.Link); err != nil || got != filepath.Join(p.Dir, "0.1.0/bin/first") {
		t.Errorf("retry did not stage the requested rollback: %q (%v)", got, err)
	}
	must(t, u.FinishUpdate(false))
	assertRestored(t)
}
