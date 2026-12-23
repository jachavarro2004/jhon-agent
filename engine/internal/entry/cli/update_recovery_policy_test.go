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

func TestRetainedRollbackProtectsDisabledRuntimes(t *testing.T) {
	const changed = "the settings file changed while preparing rollback; retry"
	for _, tc := range []struct {
		name, key, path, capability, phase string
	}{
		{"legacy Pi", "pi", ".pi/jhon/settings.json", "legacy", "refuse"},
		{"inconclusive Claude", "claude_code", ".claude/CLAUDE.md", "unknown", "refuse TUI"},
		{"compatible Pi", "pi", ".pi/jhon/settings.json", "modern", "accept"},
		{"undetected Pi", "pi", "", "unknown", "accept"},
		{"detected Pi without projections", "pi", "", "unknown", "detected"},
		{"late edit before switch", "pi", ".pi/jhon/settings.json", "legacy", "before switch"},
		{"late runtime footprint before switch", "pi", ".pi/jhon/settings.json", "legacy", "new footprint"},
		{"late edit inside installer", "pi", ".pi/jhon/settings.json", "modern", "install edit"},
		{"late edit during CLI settlement", "pi", ".pi/jhon/settings.json", "modern", "settle CLI"},
		{"tool refusal after activation", "pi", ".pi/jhon/settings.json", "modern", "tool refuse"},
		{"tool refusal with a late edit", "pi", ".pi/jhon/settings.json", "modern", "tool refuse edited"},
		{"late edit before TUI acceptance", "claude_code", ".claude/CLAUDE.md", "modern", "settle"},
		{"failed preflight has no progress notice", "pi", "", "unknown", "preflight fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disabled := "schema = 1\n[runtimes]\nclaude_code = true\npi = false\n"
			if tc.key == "claude_code" {
				disabled = "schema = 1\n[runtimes]\nclaude_code = false\npi = true\n"
			}
			original := disabled
			if tc.phase == "before switch" {
				original = strings.ReplaceAll(disabled, "false", "true")
			}
			edited := disabled
			if tc.phase != "before switch" {
				edited += "# owner edit\n"
			}
			home := toolHome(t, original, "0.2.0", "")
			setDashboardTestEnv(t, home)
			t.Chdir(home)
			t.Setenv("PATH", filepath.Join(home, "bin"))
			t.Setenv("NO_COLOR", "1")
			t.Setenv("FIXTURE_CAPABILITY", tc.capability)
			t.Setenv("FIXTURE_PHASE", tc.phase)
			t.Setenv("FIXTURE_HOME", home)
			t.Setenv("JHON_SOURCE", "")
			legacy := filepath.Join(home, session.LegacyInstallRecord)
			modern := session.InstallPath(home)
			syncPut(t, filepath.Join(home, release.SourceMarker), "fixture\n")
			record := fmt.Sprintf(`{"installed_at":"2026-09-25T01:19:40.000Z","commit":"old","source":%q}`, home)
			syncPut(t, legacy, record)
			var queued, queuedRecord string
			if tc.phase == "refuse" || tc.phase == "settle CLI" {
				repo := filepath.Join(home, "repo")
				git := filepath.Join(repo, ".git")
				syncPut(t, filepath.Join(git, "HEAD"), "ref: refs/heads/main\n")
				for _, dir := range []string{"objects", "refs"} {
					must(t, os.Mkdir(filepath.Join(git, dir), 0o700))
				}
				queued = filepath.Join(git, "jhon", "engram-queue", "20261123T120000.000000000Z-c1.json")
				queuedRecord = fmt.Sprintf(`{"title":"ldd state: c1","topic":"ldd-state/c1","content":"**What**: synthetic rollback queue record","project":%q}`, repo)
				syncPut(t, queued, queuedRecord)
				engram := filepath.Join(home, "engram")
				syncPut(t, engram, "#!/bin/sh\necho saved >> \"$HOME/engram.calls\"\n")
				must(t, os.Chmod(engram, 0o700))
				t.Setenv("JHON_ENGRAM", engram)
				t.Chdir(repo)
			}
			if tc.phase == "detected" {
				pi := filepath.Join(home, "bin", "pi")
				syncPut(t, pi, "#!/bin/sh\nexit 0\n")
				must(t, os.Chmod(pi, 0o700))
				must(t, os.MkdirAll(filepath.Join(home, ".pi/jhon"), 0o700))
			}
			owner := filepath.Join(home, "settings.toml")
			syncPut(t, filepath.Join(home, "edited"), edited)
			payload := filepath.Join(home, "owner-file")
			var projection string
			var projectionInfo os.FileInfo
			if tc.path != "" {
				projection = filepath.Join(home, tc.path)
				syncPut(t, payload, "owner\n")
				must(t, os.MkdirAll(filepath.Dir(projection), 0o700))
				if tc.phase == "before switch" {
					// An enabled runtime's write-through target must be recoverable
					// before the hook changes its runtime setting.
					syncPut(t, projection, "owner\n")
				} else if tc.phase != "new footprint" {
					must(t, os.Symlink(payload, projection))
				}
				if tc.phase != "new footprint" {
					var err error
					projectionInfo, err = os.Lstat(projection)
					must(t, err)
				}
			}
			t.Setenv("FIXTURE_PROJECTION", projection)
			tool := update.Tool{Binary: "fixture"}
			place := seedTool(t, tool, home, "0.2.0", "0.1.0", "0.2.0")
			if strings.HasPrefix(tc.phase, "tool refuse") {
				syncPut(t, filepath.Join(place.Dir, "0.1.0", "extra"), "unverified")
			}
			saved := updateToolList
			t.Cleanup(func() { updateToolList = saved })
			updateToolList = func() []update.Tool {
				if tc.phase == "settle CLI" || tc.phase == "tool refuse edited" {
					syncPut(t, owner, edited)
				}
				return []update.Tool{tool}
			}
			share := filepath.Join(home, ".local/share/jhon")
			kept := filepath.Join(share, "releases", strings.Repeat("a", 40))
			active := filepath.Join(share, "releases", strings.Repeat("b", 40))
			current := filepath.Join(share, "current")
			for dir, version := range map[string]string{kept: "0.1.0", active: "0.2.0"} {
				bin := filepath.Join(dir, release.Binary)
				syncPut(t, bin, fmt.Sprintf(`#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}';;
settings:get)
    [ "$JHON_SETTINGS" = /dev/null ] && [ "$JHON_ENGRAM" = /dev/null/engram ] &&
    [ "$HOME" != "$FIXTURE_HOME" ] && [ "$JHON_ROOT" = "$HOME" ] &&
    [ "$XDG_STATE_HOME" = "$HOME" ] && [ "$PWD" = "$HOME" ] || exit 41
    echo probe >> "$FIXTURE_HOME/calls"
    case "$FIXTURE_CAPABILITY" in
    modern) echo true;;
    legacy) echo 'jhon settings: components.dashboard: unknown key (jhon settings list shows every key)' >&2; exit 2;;
    *) echo 'unknown command ran installer' > "$HOME/owner-file"; exit 7;;
    esac;;
render-engine:--preflight)
    echo preflight >> "$HOME/calls"
    [ "$FIXTURE_PHASE" != 'preflight fail' ] || { echo 'synthetic refusal' >&2; exit 31; }
    echo ready;;
render-engine:--install)
    echo install >> "$HOME/calls"
    [ "$JHON_SETTINGS" = "$HOME/settings.toml" ] && [ "$JHON_ENGRAM" = /dev/null/engram ] || exit 43
    if [ "$FIXTURE_PHASE" = 'install edit' ]; then /bin/cat "$HOME/edited" > "$JHON_SETTINGS"; fi
    if [ "$FIXTURE_CAPABILITY" != modern ] && [ -n "$FIXTURE_PROJECTION" ]; then
        echo overwritten > "$FIXTURE_PROJECTION"
    fi;;
*) exit 42;;
esac
`, version, filepath.Base(dir)))
				must(t, os.Chmod(bin, 0o700))
			}
			must(t, os.Symlink(active, current))
			wantCurrent, wantVersion, wantSettings := active, "0.2.0", original
			wantCalls := "probe\n"
			refusal := "cannot roll back to jhon 0.1.0: cannot verify that it respects runtimes." + tc.key + " = false; the current installation was not changed"
			if tc.phase == "before switch" || tc.phase == "new footprint" {
				saved := release.BeforeSwitch
				t.Cleanup(func() { release.BeforeSwitch = saved })
				release.BeforeSwitch = func(_, _ string, _ *release.Out) {
					syncAbsent(t, modern)
					if tc.phase == "before switch" {
						syncPut(t, owner, edited)
					} else {
						must(t, os.Symlink(payload, projection))
						var err error
						projectionInfo, err = os.Lstat(projection)
						must(t, err)
					}
				}
			}
			switch tc.phase {
			case "refuse TUI", "settle", "install edit":
				flushes := 0
				u := &tuiUpdater{r: release.Roots{Share: share}, locate: release.Locate, flush: func() { flushes++ }}
				t.Cleanup(func() { _ = u.FinishUpdate(false) })
				_, stdout, stderr, err := captureSync(t, func() (int, error) {
					err := u.Rollback("0.1.0")
					if tc.phase == "settle" && err == nil {
						syncContents(t, owner, original)
						syncPut(t, owner, edited)
						return 0, u.FinishUpdate(true)
					}
					return 0, err
				})
				wantErr := refusal
				if tc.phase != "refuse TUI" {
					wantErr, wantSettings = changed, edited
					wantCalls += "preflight\ninstall\n"
				}
				if err == nil || err.Error() != wantErr || stdout != "" || stderr != "" || flushes != 0 {
					t.Errorf("TUI result = (%v, %q, %q, %d flushes), want (%q, empty, empty, 0)", err, stdout, stderr, flushes, wantErr)
				}
			default:
				code, stdout, stderr := captureAll(t, []string{"update", "--rollback"})
				wantCode, wantOut, wantErr := 1, "", "jhon: "+refusal+"\n"
				switch tc.phase {
				case "before switch":
					wantErr, wantSettings, wantCalls = "jhon: "+changed+"\n", edited, "preflight\n"
				case "new footprint":
					wantCalls = "preflight\nprobe\n"
				case "settle CLI":
					wantErr, wantSettings, wantCalls = "jhon: "+changed+"\n", edited, "probe\npreflight\ninstall\n"
				case "tool refuse", "tool refuse edited":
					// The activation is confirmed unless the settings changed too.
					wantOut = "rolling back jhon 0.2.0 -> 0.1.0\n"
					if tc.phase == "tool refuse edited" {
						wantOut, wantSettings = "", edited
					}
					wantErr = "jhon: fixture: ~/.local/share/fixture/0.1.0 is not the fixture 0.1.0 jhon installed (its files differ, or jhon did not install it); nothing was changed\n"
					wantCalls = "probe\npreflight\ninstall\n"
				case "preflight fail":
					wantOut, wantErr, wantCalls = "release "+release.Tilde(kept)+":\n", "synthetic refusal\njhon: release "+filepath.Base(kept)+" failed the preflight; nothing was activated\n", "preflight\n"
				case "accept", "detected":
					wantCode, wantErr, wantCurrent, wantVersion = 0, "", kept, "0.1.0"
					if tc.path == "" {
						wantCalls = ""
					}
					wantCalls += "preflight\ninstall\n"
					wantOut = "rolling back jhon 0.2.0 -> 0.1.0\nrelease " + release.Tilde(kept) + ":\n  ready\n  ok    current -> " + release.Tilde(kept) +
						"\nskip: pi (runtimes.pi = false); ~/.pi/jhon is left as is\n" + // this installer reports nothing itself
						"this older release did not refresh the shared installation (the jhon command link, commands and skills); run 'jhon setup' to refresh it\n" +
						"\nsessions:\n  installed old at 2026-09-25T01:19:40.000Z\n  source: transcripts\n" +
						"  note: `claude agents --json` is unavailable (claude: command not found); reading transcripts only: a session counts as active when its transcript recorded activity within the last 12h\n" +
						"  no stale orchestrator session\n\nactivated jhon 0.1.0 from releases/aaaaaaa\nrolled back to jhon 0.1.0\nrolled back fixture 0.2.0 -> 0.1.0\n"
				}
				if code != wantCode || stdout != wantOut || stderr != wantErr {
					t.Errorf("CLI result = (%d, %q, %q), want (%d, %q, %q)", code, stdout, stderr, wantCode, wantOut, wantErr)
				}
			}
			for path, want := range map[string]string{current: wantCurrent, place.Link: filepath.Join(place.Dir, wantVersion, "bin", tool.Binary)} {
				if got, err := os.Readlink(path); err != nil || got != want {
					t.Errorf("%s: got %q (%v), want %q", path, got, err, want)
				}
			}
			if tc.phase == "refuse" || tc.phase == "refuse TUI" || tc.phase == "preflight fail" {
				syncAbsent(t, filepath.Join(share, ".jhon-rollback.lock"))
			}
			if wantCurrent == active {
				syncAbsent(t, modern)
			} else if _, err := os.Stat(modern); err != nil {
				t.Errorf("accepted rollback did not migrate the install record: %v", err)
			}
			if queued != "" {
				syncContents(t, queued, queuedRecord)
				syncAbsent(t, filepath.Join(home, "engram.calls"))
			}
			syncContents(t, legacy, record)
			syncContents(t, owner, wantSettings)
			syncContents(t, filepath.Join(home, "calls"), wantCalls)
			if projection != "" {
				syncContents(t, payload, "owner\n")
				if now, err := os.Lstat(projection); err != nil || !os.SameFile(projectionInfo, now) {
					t.Errorf("runtime projection entry was changed: %v", err)
				}
				syncContents(t, projection, "owner\n")
			}
		})
	}
}
