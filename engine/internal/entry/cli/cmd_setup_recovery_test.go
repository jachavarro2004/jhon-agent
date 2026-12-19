package cli

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/setupui"
)

func TestUpdateChangeSetupSettlesSelectedToolsOnlyOnce(t *testing.T) {
	for _, chosen := range []bool{true, false} {
		name := "keep Studio"
		if !chosen {
			name = "turn off Studio"
		}
		t.Run(name, func(t *testing.T) {
			home := toolHome(t, studioOn, "0.5.0", "")
			t.Setenv("JHON_SOURCE", "")
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			share := filepath.Join(home, ".local/share/jhon")
			activeTarget := filepath.Join("releases", "active")
			binary := filepath.Join(share, activeTarget, release.Binary)
			syncPut(t, binary, `#!/bin/sh
if [ "$1 $2" = 'version --json' ]; then
    printf '{"version":"0.4.0","commit":"older"}\n'
    exit 0
fi
[ "$1 $2 $3" = 'render-engine --install --source' ] || exit 90
printf x >> "$HOME/installs"
`)
			must(t, os.Chmod(binary, 0o700))
			must(t, os.Symlink(activeTarget, filepath.Join(share, "current")))
			m, _ := integrations.Get("studio")
			tool, _ := update.ToolOf(m)
			place := tool.PlaceIn(home)
			must(t, os.MkdirAll(filepath.Join(place.Dir, ".git"), 0o755))
			oldClient := toolClient
			t.Cleanup(func() { toolClient = oldClient })
			calls := 0
			toolClient = func() *update.Client {
				calls++
				return &update.Client{URL: "unsupported://setup.test", HTTP: &http.Client{}}
			}
			u := &tuiUpdater{then: "update", running: "0.5.0"}
			s := newTUISystem(u)
			choices := setupui.Choices{ClaudeCode: true}
			wantCalls := 0
			if chosen {
				choices.Optional = s.Saved().Optional
				wantCalls = 1
			}
			if steps := s.Steps(choices); len(steps) != 2+wantCalls {
				t.Errorf("Change setup steps = %+v", steps)
			}
			for i := range s.Steps(choices) {
				must(t, s.RunStep(choices, i))
			}
			if calls != wantCalls || u.then != "" {
				t.Errorf("tool attempts = %d and post-wizard action = %q, want %d and no queued action", calls, u.then, wantCalls)
			}
			must(t, u.FinishUpdate(true))
			if calls != wantCalls {
				t.Errorf("update settlement added tool attempts: got %d total, want %d", calls, wantCalls)
			}
			syncContents(t, filepath.Join(home, "installs"), "x")
			if on := s.Saved().Optional.On("integrations.studio"); on != chosen {
				t.Errorf("saved Studio setting = %v, want %v", on, chosen)
			}
			if _, err := os.Stat(filepath.Join(place.Dir, ".git")); err != nil {
				t.Errorf("setup touched the development clone: %v", err)
			}
		})
	}
}

func TestSetupLeavesUnmanagedStudioAlone(t *testing.T) {
	for _, clone := range []bool{false, true} {
		name := "foreign program"
		if clone {
			name = "development clone"
		}
		t.Run(name, func(t *testing.T) {
			home := toolHome(t, studioOn, "0.5.0", "")
			m, _ := integrations.Get("studio")
			tool, _ := update.ToolOf(m)
			place := tool.PlaceIn(home)
			must(t, os.MkdirAll(filepath.Dir(place.Link), 0o755))
			must(t, os.WriteFile(place.Link, []byte(name), 0o755))
			if clone {
				must(t, os.MkdirAll(filepath.Join(place.Dir, ".git"), 0o755))
			}
			oldClient := toolClient
			t.Cleanup(func() { toolClient = oldClient })
			toolClient = func() *update.Client {
				return &update.Client{URL: "unsupported://setup.test", HTTP: &http.Client{}}
			}
			path := settings.Path()
			s := setupui.NewSystem(path, "", setupPins(), func(setupui.Choices) error { return nil })
			var batch toolRecoveryBatch
			batch.bindSetup(s)
			choices := setupui.Choices{ClaudeCode: true, Optional: s.Saved().Optional}
			want := "~/.local/bin/jhon-studio is a file, not jhon's link to a jhon-studio release; move it away for jhon to install jhon-studio there; nothing was changed"
			for i := range s.Steps(choices) {
				err := s.RunStep(choices, i)
				if i == 2 && !clone {
					if err == nil || err.Error() != want {
						t.Errorf("foreign tool error = %v, want %q", err, want)
					}
				} else {
					must(t, err)
				}
			}
			got, err := os.ReadFile(place.Link)
			must(t, err)
			if string(got) != name || len(batch) != 0 {
				t.Errorf("tool changed to %q or receipts left open (%d)", got, len(batch))
			}
			got, err = os.ReadFile(path)
			must(t, err)
			if !clone && string(got) != studioOn || clone && !strings.Contains(string(got), "claude_code = true") {
				t.Errorf("settings after setup: %q", got)
			}
		})
	}
}

func TestSetupRefreshesActiveVersionOnEveryInstall(t *testing.T) {
	const prior = "schema = 1\n[runtimes]\nclaude_code = true\npi = false\n[integrations]\nstudio = true\n"
	home := toolHome(t, prior, "0.5.0", "")
	t.Setenv("JHON_SOURCE", "")
	share := filepath.Join(home, ".local/share/jhon")
	current := filepath.Join(share, "current")
	selectRelease := func(v string) {
		binary := filepath.Join(share, "releases", v, release.Binary)
		syncPut(t, binary, `#!/bin/sh
if [ "$1 $2" = 'version --json' ]; then
    echo '{"version":"`+v+`","commit":"revision"}'
    exit 0
fi
echo `+v+` > "$HOME/renderer"
`)
		must(t, os.Chmod(binary, 0o755))
		must(t, os.Symlink("releases/"+v, current+".next"))
		must(t, os.Rename(current+".next", current))
	}
	selectRelease("0.4.0")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("[]"))
	}))
	defer server.Close()
	oldClient := toolClient
	defer func() { toolClient = oldClient }()
	toolClient = func() *update.Client { return &update.Client{URL: server.URL, HTTP: server.Client()} }
	s := newTUISystem(&tuiUpdater{})
	picks := setupui.Choices{ClaudeCode: true, Telemetry: true, Optional: s.Saved().Optional}
	for _, v := range []string{"0.6.0", "0.7.0"} {
		must(t, s.RunStep(picks, 0))
		selectRelease(v)
		must(t, s.RunStep(picks, 1))
		syncContents(t, filepath.Join(home, "renderer"), v+"\n")
		err := s.RunStep(picks, 2)
		want := "github.com/jachavarro2004/jhon-studio publishes no jhon-studio release jhon " + v + " can install; nothing was changed"
		if err == nil || err.Error() != want {
			t.Errorf("setup error = %v, want %q", err, want)
		}
		syncContents(t, settings.Path(), prior)
		link, err := os.Readlink(current)
		must(t, err)
		if link != "releases/"+v {
			t.Errorf("current = %q, want releases/%s", link, v)
		}
	}
}

func TestSetupAttemptsUseActiveReleaseAndSettleToolLinks(t *testing.T) {
	for _, failure := range []string{"none", "enable pi and keep Studio", "runtime", "tool", "cleanup", "unverified prior", "tool version", "capture refused"} {
		t.Run(failure, func(t *testing.T) {
			added := failure == "enable pi and keep Studio"
			success := failure == "none" || added
			prior := "# local preferences\nschema = 1\n\n[runtimes]\npi = false\n\n[integrations]\nstudio = true\n"
			if failure == "none" {
				prior = strings.Replace(prior, "pi = false", "pi = true", 1)
			}
			home := toolHome(t, prior, "0.5.0", "")
			path := settings.Path()
			must(t, os.Chmod(path, 0o640))
			marker := filepath.Join(home, "active-runtime-called")
			share := filepath.Join(home, ".local/share/jhon")
			t.Setenv("JHON_SOURCE", "")
			const activeTarget = "releases/older-release"
			binary := filepath.Join(share, activeTarget, release.Binary)
			must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
			status := "0"
			if failure == "runtime" {
				status = "1"
			}
			legacy := filepath.Join(home, session.LegacyInstallRecord)
			legacyText := `{"installed_at":"2026-01-02T00:00:00Z","commit":"legacy"}` + "\n"
			syncPut(t, legacy, legacyText)
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local/state"))
			t.Setenv("JHON_IN_SANDBOX", "")
			modern := session.InstallPath(home)
			modernBefore := ""
			if failure == "runtime" {
				modernBefore = legacyText
				syncPut(t, modern, modernBefore)
			}
			claude := filepath.Join(home, ".claude/settings.json")
			syncPut(t, claude, "{}\n")
			must(t, os.Chmod(claude, 0o640))
			must(t, os.WriteFile(binary, []byte(`#!/bin/sh
if [ "$1 $2" = 'version --json' ]; then
    printf '{"version":"0.4.0","commit":"legacy"}\n'
    exit 0
fi
[ "$1 $2 $3" = 'render-engine --install --source' ] || exit 90
printf '%s\n' "$JHON_ROOT" > "$HOME/active-runtime-called"
printf '{"synthetic":true}\n' > "$HOME/.claude/settings.json"
printf 'changed\n' > "$HOME/.cache/jhon/install.json"
mkdir -p "$XDG_STATE_HOME/jhon"
printf 'modern\n' > "$XDG_STATE_HOME/jhon/install.json"
if [ "$SETUP_TEST_PI" = 1 ]; then
    mkdir -p "$HOME/.pi/jhon" "$JHON_ROOT/shell"
    printf 'new pi projection\n' > "$HOME/.pi/jhon/jhon.json"
    printf '{}\n' > "$JHON_ROOT/shell/package.json"
fi
printf 'synthetic renderer\n'
exit `+status+"\n"), 0o755))
			t.Setenv("SETUP_TEST_PI", "1")
			if failure == "none" {
				t.Setenv("SETUP_TEST_PI", "0")
			}
			pi := filepath.Join(home, ".pi/jhon/jhon.json")
			if failure == "none" {
				syncPut(t, pi, "disabled pi remains\n")
			}
			current := filepath.Join(share, "current")
			must(t, os.Symlink(activeTarget, current))
			data := filepath.Join(home, "owner-data")
			must(t, os.WriteFile(data, []byte("keep me"), 0o600))

			// A synthetic publication via the same receipt API, with no
			// signature fetch. The previous literal link is deliberately relative.
			first := update.Tool{Binary: "managed"}
			firstTarget := "../share/managed/0.2.0/bin/managed"
			firstPlace := seedTool(t, first, home, firstTarget, "0.1.0", "0.2.0")
			if failure == "unverified prior" {
				must(t, os.Remove(update.VerifiedRecord(firstPlace, "0.2.0")))
			}
			foreign := update.Tool{Binary: "foreign"}.PlaceIn(home)
			must(t, os.WriteFile(foreign.Link, []byte("external program"), 0o755))

			guide := filepath.Join(home, ".claude", "CLAUDE.md")
			outside := filepath.Join(t.TempDir(), "owner.md")
			guideBefore := "# Owner notes\n"
			if failure == "capture refused" {
				guideBefore += "<!-- jhon:start -->\nold\n<!-- jhon:end -->\n"
			}
			syncPut(t, outside, guideBefore)
			must(t, os.Symlink(outside, guide))
			s := newTUISystem(&tuiUpdater{})
			if s.Jhon != "0.4.0" {
				t.Errorf("tool compatibility version = %q, want the active 0.4.0", s.Jhon)
			}
			if modernBefore == "" {
				syncAbsent(t, modern) // Opening setup must not migrate the record.
			}
			var batch toolRecoveryBatch
			wantErr := ""
			if failure == "tool version" {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte("[]"))
				}))
				t.Cleanup(server.Close)
				oldClient := toolClient
				t.Cleanup(func() { toolClient = oldClient })
				toolClient = func() *update.Client {
					return &update.Client{URL: server.URL, HTTP: server.Client()}
				}
			} else {
				batch.bindSetup(s)
				s.InstallTool = func(integrations.Manifest) error {
					if failure == "runtime" || failure == "none" || failure == "capture refused" {
						t.Fatal("setup should not have run the tool step")
					}
					r, err := batch.capture(first, firstPlace)
					must(t, err)
					_, _, err = r.RollbackTool()
					must(t, err)
					if added {
						return nil
					}
					if failure != "cleanup" {
						wantErr = "synthetic tool failure after publication"
						return errors.New(wantErr)
					}
					// Leave the command link in place, but make its receipt
					// cleanup fail. The settings must still be rolled back.
					bin := filepath.Dir(firstPlace.Link)
					entries, err := os.ReadDir(bin)
					must(t, err)
					for _, entry := range entries {
						if strings.HasSuffix(entry.Name(), ".held") {
							receipt := filepath.Join(bin, entry.Name())
							must(t, os.Rename(receipt, filepath.Join(home, "displaced-receipt")))
							wantErr = "managed: cannot restore " + firstPlace.Link + ": link changed; it was left as it is\n" +
								"managed: cannot clean up tool recovery: tool recovery receipt changed: " + receipt
							return nil
						}
					}
					t.Fatal("no receipt published")
					return nil
				}
			}
			choices := setupui.Choices{ClaudeCode: true, Pi: failure != "none", Telemetry: true}
			if failure != "none" {
				choices.Optional = s.Saved().Optional
			}
			var result error
			for i := range s.Steps(choices) {
				if result = s.RunStep(choices, i); result != nil {
					break
				}
			}
			firstWant := firstTarget
			switch failure {
			case "runtime":
				wantErr = "the install of the runtimes failed\nsynthetic renderer"
			case "capture refused":
				wantErr = "cannot save runtime projections: " + guide + ": linked CLAUDE.md must point to a Markdown file within HOME"
			case "tool version":
				wantErr = "github.com/jachavarro2004/jhon-studio publishes no jhon-studio release jhon 0.4.0 can install; nothing was changed"
			case "enable pi and keep Studio", "cleanup", "unverified prior":
				firstWant = filepath.Join(firstPlace.Dir, "0.1.0", "bin", first.Binary)
				if failure == "unverified prior" {
					wantErr += "\nmanaged: cannot restore " + firstPlace.Link + ": prior release is not verified: 0.2.0"
				}
			}
			if wantErr == "" && result != nil || wantErr != "" && (result == nil || result.Error() != wantErr) {
				t.Errorf("setup error = %v, want %q", result, wantErr)
			}
			settingsBytes, err := os.ReadFile(path)
			must(t, err)
			fi, err := os.Stat(path)
			must(t, err)
			if fi.Mode().Perm() != 0o640 || !success && string(settingsBytes) != prior {
				t.Errorf("settings = %q, mode %v", settingsBytes, fi.Mode().Perm())
			}
			if success && (!strings.Contains(string(settingsBytes), "pi = "+strconv.FormatBool(added)) || strings.Contains(string(settingsBytes), "studio = true") != added || !strings.Contains(string(settingsBytes), "telemetry = true")) {
				t.Errorf("setup did not commit the chosen settings: %s", settingsBytes)
			}
			for p, want := range map[string]string{current: activeTarget, firstPlace.Link: firstWant, guide: outside} {
				link, err := os.Readlink(p)
				must(t, err)
				if link != want {
					t.Errorf("%s -> %q, want %q", p, link, want)
				}
			}
			if failure == "capture refused" {
				syncAbsent(t, marker)
			} else {
				syncContents(t, marker, current+"\n")
			}
			for p, want := range map[string]string{data: "keep me", foreign.Link: "external program", outside: guideBefore} {
				got, err := os.ReadFile(p)
				must(t, err)
				if string(got) != want {
					t.Errorf("%s = %q, want %q", p, got, want)
				}
			}
			if success {
				syncContents(t, claude, "{\"synthetic\":true}\n")
				syncContents(t, modern, "modern\n")
				syncContents(t, legacy, "changed\n")
				if added {
					syncContents(t, pi, "new pi projection\n")
					syncContents(t, filepath.Join(share, activeTarget, "shell/package.json"), "{}\n")
				} else {
					syncContents(t, pi, "disabled pi remains\n")
				}
			} else {
				syncContents(t, claude, "{}\n")
				fi, err := os.Stat(claude)
				must(t, err)
				if fi.Mode().Perm() != 0o640 {
					t.Errorf("Claude settings mode = %v", fi.Mode().Perm())
				}
				syncContents(t, legacy, legacyText)
				if modernBefore == "" {
					syncAbsent(t, modern)
				} else {
					syncContents(t, modern, modernBefore)
				}
				syncAbsent(t, filepath.Join(home, ".pi"))
				syncAbsent(t, filepath.Join(share, activeTarget, "shell"))
			}
			entries, err := os.ReadDir(filepath.Dir(firstPlace.Link))
			must(t, err)
			if len(entries) != 2 {
				t.Errorf("unexpected command directory entries: %v", entries)
			}
		})
	}
}
