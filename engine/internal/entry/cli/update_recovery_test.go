package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
)

func TestRollbackChecksDashboardCompatibility(t *testing.T) {
	const legacy = "cannot roll back to jhon 0.1.0: it does not recognize components.dashboard; the current installation was not changed"
	const unreadable = "cannot determine whether the settings file contains components.dashboard for jhon 0.1.0; the current installation was not changed"
	const unverified = "cannot verify that jhon 0.1.0 recognizes components.dashboard; the current installation was not changed"
	for _, tc := range []struct {
		name, extra, probe, refusal string
		interactive                 bool
	}{
		{"legacy true", "[components]\ndashboard = true\n", "legacy", legacy, false},
		{"legacy false", "\"components\".'dashboard' = false\n", "legacy", legacy, false},
		{"interactive legacy false", "[components]\ndashboard = false\n", "legacy", legacy, true},
		{"compatible false", "[components]\ndashboard = false\n", "modern", "", false},
		{"absent", "# components.dashboard = false\n", "", "", false},
		{"unrelated invalid value", "[components]\ndashboard = false\n[shell.appearance]\nascii = 'invalid'\n", "legacy", legacy, false},
		{"invalid dashboard value", "[components]\ndashboard = 'off'\n", "legacy", legacy, false},
		{"malformed TOML", "[components]\ndashboard = false\n[broken\n", "legacy", unreadable, false},
		{"malformed components table", "[[components]]\ndashboard = false\n", "legacy", unreadable, false},
		{"compatible malformed TOML", "[broken\n", "modern", "", false},
		{"inconclusive probe", "[components]\ndashboard = false\n", "broken", unverified, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const choices = "schema = 1\n[runtimes]\nclaude_code = true\npi = false\n[sandbox]\nmode = 'on'\n"
			text := choices + tc.extra
			if strings.HasPrefix(tc.extra, "\"components\"") {
				text = tc.extra + choices // a dotted key at the root of the document
			}
			home := toolHome(t, text, "0.2.0", "")
			fakeClaude(t)
			setDashboardTestEnv(t, home)
			t.Chdir(home)
			t.Setenv("JHON_SOURCE", "")
			t.Setenv("JHON_IN_SANDBOX", "")
			t.Setenv("NO_COLOR", "1")
			t.Setenv("FIXTURE_RENDERER", tc.probe)
			t.Setenv("FIXTURE_OWNER_SETTINGS", filepath.Join(home, "settings.toml"))
			legacyRecord := filepath.Join(home, session.LegacyInstallRecord)
			const record = `{"installed_at":"2026-09-25T01:19:40.000Z","commit":"old"}`
			must(t, os.MkdirAll(filepath.Dir(legacyRecord), 0o755))
			must(t, os.WriteFile(legacyRecord, []byte(record), 0o600))
			projection := filepath.Join(home, ".claude", "CLAUDE.md")
			must(t, os.MkdirAll(filepath.Dir(projection), 0o755))
			must(t, os.WriteFile(projection, []byte("prior\n"), 0o640))
			tool := update.Tool{Binary: "fixture"}
			place := seedTool(t, tool, home, "0.2.0", "0.1.0", "0.2.0")
			saved := updateToolList
			t.Cleanup(func() { updateToolList = saved })
			updateToolList = func() []update.Tool { return []update.Tool{tool} }

			share := filepath.Join(home, ".local/share/jhon")
			var target, active string
			for i, ver := range []string{"0.1.0", "0.2.0"} {
				id := strings.Repeat(string("ab"[i]), 40)
				dir := filepath.Join(share, "releases", id)
				binary := filepath.Join(dir, release.Binary)
				must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
				must(t, os.WriteFile(binary, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
settings:get)
    test "$3" = components.dashboard && test "$JHON_SETTINGS" = /dev/null || exit 9
    if [ -e "$XDG_STATE_HOME" ]; then echo migrated-before-probe >> "$HOME/calls"; fi
    echo probe >> "$HOME/calls"
    case "$FIXTURE_RENDERER" in
    modern) echo true;;
    legacy)
        echo 'jhon settings: components.dashboard: unknown key (jhon settings list shows every key)' >&2
        exit 2;;
    *) exit 7;;
    esac;;
render-engine:--preflight|render-engine:--install)
    echo "$2" >> "$HOME/calls"
    if [ "$FIXTURE_RENDERER" = legacy ] && grep -q 'dashboard.*=' "$JHON_SETTINGS"; then
        echo 'legacy renderer fell back to runtime detection'
        exit 0
    fi
    if [ "$FIXTURE_RENDERER" = legacy ] && [ "$JHON_SETTINGS" != "$FIXTURE_OWNER_SETTINGS" ]; then
        echo private-settings >> "$HOME/calls"
    else
        test "$JHON_SETTINGS" = "$FIXTURE_OWNER_SETTINGS" || exit 4
    fi
    grep -q 'pi[[:space:]]*=[[:space:]]*false' "$JHON_SETTINGS" || exit 5
    grep -q 'mode[[:space:]]*=' "$JHON_SETTINGS" || exit 6
    if [ "$2" = --preflight ]; then echo ready
    else echo 'skip: pi (runtimes.pi = false)'; echo projected > "$HOME/.claude/CLAUDE.md"; fi;;
dashboard:*) echo dashboard >> "$HOME/calls";;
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

			wantCurrent, wantProjection, wantTool := active, "prior\n", "0.2.0"
			wantCalls := ""
			if tc.probe != "" {
				wantCalls = "probe\n"
			}
			if tc.interactive {
				u := &tuiUpdater{r: release.Roots{Share: share}, locate: release.Locate}
				if err := u.Rollback("0.1.0"); err == nil || err.Error() != tc.refusal {
					t.Errorf("interactive rollback: %v, want %q", err, tc.refusal)
				}
				must(t, u.FinishUpdate(true))
			} else {
				code, stdout, stderr := captureAll(t, []string{"update", "--rollback"})
				wantCode, wantOut, wantErr := 1, "", "jhon: "+tc.refusal+"\n"
				if tc.refusal == "" {
					wantCode, wantErr = 0, ""
					wantOut = "rolling back jhon 0.2.0 -> 0.1.0\nrelease " + release.Tilde(target) +
						":\n  ready\n  ok    current -> " + release.Tilde(target) +
						"\nskip: pi (runtimes.pi = false)\n\nsessions:\n  installed old at 2026-09-25T01:19:40.000Z\n" +
						"  source: claude agents --json\n  no stale orchestrator session\n\n" +
						"activated jhon 0.1.0 from releases/aaaaaaa\nrolled back to jhon 0.1.0\n" +
						"rolled back fixture 0.2.0 -> 0.1.0\n"
					wantCurrent, wantProjection, wantTool = target, "projected\n", "0.1.0"
					wantCalls += "--preflight\n--install\n"
				}
				if code != wantCode || stdout != wantOut || stderr != wantErr {
					t.Errorf("rollback = (%d, %q, %q), want (%d, %q, %q)", code, stdout, stderr, wantCode, wantOut, wantErr)
				}
			}
			for path, want := range map[string]string{
				filepath.Join(share, "current"): wantCurrent,
				place.Link:                      filepath.Join(place.Dir, wantTool, "bin", tool.Binary),
			} {
				if got, err := os.Readlink(path); err != nil || got != want {
					t.Errorf("%s = %q (%v), want %q", path, got, err, want)
				}
			}
			for path, want := range map[string]string{
				legacyRecord:                         record,
				filepath.Join(home, "settings.toml"): text,
				projection:                           wantProjection,
				filepath.Join(home, "calls"):         wantCalls,
			} {
				if got, err := os.ReadFile(path); err != nil || string(got) != want {
					t.Errorf("%s = %q (%v), want %q", path, got, err, want)
				}
			}
			if _, err := os.Stat(filepath.Join(home, "state")); tc.refusal != "" && !os.IsNotExist(err) {
				t.Errorf("refused rollback touched the install state: %v", err)
			} else if tc.refusal == "" && err != nil {
				t.Errorf("ordinary rollback did not migrate install state: %v", err)
			}
		})
	}
}

func TestRollbackNonRegularSettingsSource(t *testing.T) {
	const refusal = "cannot read the settings file for rollback to jhon 0.1.0; the current installation was not changed"
	for _, tc := range []struct {
		name, source, refusal string
		interactive           bool
	}{
		{"null device", os.DevNull, "", false},
		{"interactive null device", os.DevNull, "", true},
		{"directory", t.TempDir(), refusal, false},
		{"interactive directory", t.TempDir(), refusal, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := toolHome(t, "", "0.2.0", "")
			setDashboardTestEnv(t, home)
			t.Chdir(home)
			t.Setenv("JHON_SOURCE", "")
			t.Setenv("JHON_IN_SANDBOX", "")
			t.Setenv("JHON_SETTINGS", tc.source)
			saved := updateToolList
			t.Cleanup(func() { updateToolList = saved })
			updateToolList = func() []update.Tool { return nil }
			share := filepath.Join(home, ".local/share/jhon")
			dirs := map[string]string{}
			for ver, c := range map[string]string{"0.1.0": "a", "0.2.0": "b"} {
				id := strings.Repeat(c, 40)
				dirs[ver] = filepath.Join(share, "releases", id)
				binary := filepath.Join(dirs[ver], release.Binary)
				must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
				must(t, os.WriteFile(binary, fmt.Appendf(nil, `#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
settings:get) echo true;;
render-engine:*) test "$JHON_SETTINGS" = /dev/null || exit 4; echo ready;;
esac
`, ver, id), 0o755))
			}
			current := filepath.Join(share, "current")
			must(t, os.Symlink(dirs["0.2.0"], current))

			if tc.interactive {
				u := &tuiUpdater{r: release.Roots{Share: share}, locate: release.Locate}
				got := ""
				if err := u.Rollback("0.1.0"); err != nil {
					got = err.Error()
				}
				if got != tc.refusal {
					t.Errorf("interactive rollback = %q, want %q", got, tc.refusal)
				}
				must(t, u.FinishUpdate(true))
			} else {
				code, stdout, stderr := captureAll(t, []string{"update", "--rollback"})
				if tc.refusal != "" {
					if code != 1 || stdout != "" || stderr != "jhon: "+tc.refusal+"\n" {
						t.Errorf("rollback = (%d, %q, %q), want refusal %q", code, stdout, stderr, tc.refusal)
					}
				} else if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "\nrolled back to jhon 0.1.0\n") {
					t.Errorf("rollback = (%d, %q, %q), want success", code, stdout, stderr)
				}
			}
			want := dirs["0.1.0"]
			if tc.refusal != "" {
				want = dirs["0.2.0"]
			}
			if got, err := os.Readlink(current); err != nil || got != want {
				t.Errorf("current = %q (%v), want %q", got, err, want)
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
