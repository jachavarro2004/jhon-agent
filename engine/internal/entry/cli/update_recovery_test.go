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

func TestRollbackPreservesSettingsForLegacyRenderer(t *testing.T) {
	for _, tc := range []struct {
		name, value, probe string
		settingsChanged    bool
	}{
		{"legacy true", "true", "legacy", false},
		{"legacy false", "false", "legacy", false},
		{"current false", "false", "modern", false},
		{"changed during legacy preflight", "false", "legacy", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const choices = "schema = 1\n[runtimes]\nclaude_code = true\npi = false\n[sandbox]\nmode = 'on'\n"
			home := toolHome(t, choices, "0.2.0", "")
			fakeClaude(t)
			setDashboardTestEnv(t, home)
			t.Chdir(home)
			t.Setenv("NO_COLOR", "1")
			path := filepath.Join(home, "settings.toml")
			t.Setenv("FIXTURE_OWNER_SETTINGS", path)
			t.Setenv("FIXTURE_RENDERER", tc.probe)
			t.Setenv("FIXTURE_CHANGE_SETTINGS", fmt.Sprint(tc.settingsChanged))
			code, stdout, stderr := captureAll(t, []string{"settings", "set", "components.dashboard", tc.value})
			if code != 0 || stdout != "components.dashboard = "+tc.value+" in ~/settings.toml\n" || stderr != "" {
				t.Fatalf("settings set = (%d, %q, %q)", code, stdout, stderr)
			}
			before, err := os.ReadFile(path)
			must(t, err)

			share := filepath.Join(home, ".local/share/jhon")
			var target, active string
			for i, ver := range []string{"0.1.0", "0.2.0"} {
				id := strings.Repeat(string("ab"[i]), 40)
				dir := filepath.Join(share, "releases", id)
				binary := filepath.Join(dir, release.Binary)
				must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
				must(t, os.WriteFile(binary, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json)
    test "$JHON_SETTINGS" = "$FIXTURE_OWNER_SETTINGS" || exit 8
    echo '{"version":%q,"commit":%q}';;
settings:get)
    test "$JHON_SETTINGS" = /dev/null || exit 9
    if [ "$FIXTURE_RENDERER" = modern ]; then echo true; exit 0; fi
    echo 'jhon settings: components.dashboard: unknown key (jhon settings list shows every key)' >&2
    exit 2;;
render-engine:--preflight|render-engine:--install)
    if [ "$FIXTURE_RENDERER" = legacy ]; then
        if grep -q 'dashboard[[:space:]]*=' "$JHON_SETTINGS"; then
            echo 'legacy renderer rejected the settings; fell back to detected runtimes'
            exit 0
        fi
        test "$JHON_SETTINGS" != "$FIXTURE_OWNER_SETTINGS" || exit 3
    else
        test "$JHON_SETTINGS" = "$FIXTURE_OWNER_SETTINGS" || exit 4
    fi
    grep -q 'pi[[:space:]]*=[[:space:]]*false' "$JHON_SETTINGS" || exit 5
    grep -q 'mode[[:space:]]*=' "$JHON_SETTINGS" || exit 6
    if [ "$2" = --preflight ]; then
        if [ "$FIXTURE_CHANGE_SETTINGS" = true ]; then
            sed 's/^pi = false$/pi = true/' "$FIXTURE_OWNER_SETTINGS" > "$HOME/new-settings"
            mv "$HOME/new-settings" "$FIXTURE_OWNER_SETTINGS"
        fi
        echo ready
    else echo 'skip: pi (runtimes.pi = false)'; fi;;
*) exit 7;;
esac
`, ver, id), 0o755))
				if i == 0 {
					target = dir
				} else {
					active = dir
					must(t, os.Symlink(dir, filepath.Join(share, "current")))
				}
			}
			code, stdout, stderr = captureAll(t, []string{"update", "--rollback"})
			want := "rolling back jhon 0.2.0 -> 0.1.0\nrelease " + release.Tilde(target) +
				":\n  ready\n  ok    current -> " + release.Tilde(target) +
				"\nskip: pi (runtimes.pi = false)\n\nsessions:\n  installed: unknown\n" +
				"  source: claude agents --json\n  note: no install record (~/state/jhon/install.json): " +
				"no runtime is installed yet; run `jhon setup` to choose one\n  no stale orchestrator session\n\n" +
				"activated jhon 0.1.0 from releases/aaaaaaa\nrolled back to jhon 0.1.0\n"
			wantCode, wantErr, wantCurrent, wantSettings := 0, "", target, string(before)
			if tc.settingsChanged {
				wantCode, wantCurrent = 1, active
				want = "rolling back jhon 0.2.0 -> 0.1.0\nrelease " + release.Tilde(target) + ":\n  ready\n"
				wantErr = "owner settings changed during rollback; retry with the new settings\n" +
					"jhon: release " + strings.Repeat("a", 40) + " cannot reuse the rollback renderer settings; nothing was activated\n"
				wantSettings = strings.ReplaceAll(wantSettings, "pi = false", "pi = true")
			}
			if code != wantCode || stdout != want || stderr != wantErr {
				t.Errorf("rollback = (%d, %q, %q), want (%d, %q, %q)", code, stdout, stderr, wantCode, want, wantErr)
			}
			if got, err := os.Readlink(filepath.Join(share, "current")); err != nil || got != wantCurrent {
				t.Errorf("current = %q (%v), want %q", got, err, wantCurrent)
			}
			if after, err := os.ReadFile(path); err != nil || string(after) != wantSettings {
				t.Errorf("rollback did not preserve owner settings (%v)", err)
			}
		})
	}
}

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
