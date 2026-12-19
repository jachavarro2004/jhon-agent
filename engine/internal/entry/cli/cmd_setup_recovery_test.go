package cli

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/setupui"
)

func TestUpdateChangeSetupSettlesSelectedToolsOnlyOnce(t *testing.T) {
	for _, chosen := range []bool{true, false} {
		name, prior := "selected tool", studioOn
		if !chosen {
			name, prior = "no selected tool", "schema = 1\n"
		}
		t.Run(name, func(t *testing.T) {
			home := toolHome(t, prior, "0.5.0", "")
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
			s.Install = func(setupui.Choices) error { return nil }
			choices := setupui.Choices{ClaudeCode: true, Optional: s.Saved().Optional}
			wantCalls, wantThen := 0, "update"
			if chosen {
				wantCalls, wantThen = 1, ""
			}
			if steps := s.Steps(choices); len(steps) != 2+wantCalls {
				t.Errorf("Change setup steps = %+v", steps)
			}
			for i := range s.Steps(choices) {
				must(t, s.RunStep(choices, i))
			}
			if calls != wantCalls || u.then != wantThen {
				t.Errorf("tool attempts = %d and post-wizard action = %q, want %d and %q", calls, u.then, wantCalls, wantThen)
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

func TestSetupAttemptsUseActiveReleaseAndSettleToolLinks(t *testing.T) {
	for _, failure := range []string{"none", "runtime", "tool", "cleanup", "unverified prior"} {
		t.Run(failure, func(t *testing.T) {
			prior := "# local preferences\nschema = 1\n\n[runtimes]\npi = false\n\n[integrations]\nstudio = true\n"
			if failure == "none" {
				prior = strings.Replace(prior, "pi = false", "pi = true", 1)
			}
			home := toolHome(t, prior, "0.5.0", "")
			path := settings.Path()
			must(t, os.Chmod(path, 0o640))
			marker := filepath.Join(home, "active-runtime-called")
			share := release.Locate().Share
			const activeTarget = "releases/older-release"
			binary := filepath.Join(share, activeTarget, release.Binary)
			must(t, os.MkdirAll(filepath.Dir(binary), 0o755))
			status := "0"
			if failure == "runtime" {
				status = "1"
			}
			must(t, os.WriteFile(binary, []byte("#!/bin/sh\n[ \"$1 $2 $3\" = 'render-engine --install --source' ] || exit 90\nprintf '%s\\n' \"$JHON_ROOT\" > \"$HOME/active-runtime-called\"\nprintf 'synthetic renderer\\n'\nexit "+status+"\n"), 0o755))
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

			s := setupui.NewSystem(path, "", setupPins(), reinstall)
			var batch toolRecoveryBatch
			batch.bindSetup(s)
			wantErr := ""
			s.InstallTool = func(integrations.Manifest) error {
				if failure == "runtime" || failure == "none" {
					t.Fatal("setup should not have run the tool step")
				}
				r, err := batch.capture(first, firstPlace)
				must(t, err)
				_, _, err = r.RollbackTool()
				must(t, err)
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
			case "cleanup", "unverified prior":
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
			if fi.Mode().Perm() != 0o640 || failure != "none" && string(settingsBytes) != prior {
				t.Errorf("settings = %q, mode %v", settingsBytes, fi.Mode().Perm())
			}
			if failure == "none" && (strings.Contains(string(settingsBytes), "studio") || !strings.Contains(string(settingsBytes), "pi = false") || !strings.Contains(string(settingsBytes), "telemetry = true")) {
				t.Errorf("setup did not commit removal and new settings: %s", settingsBytes)
			}
			for p, want := range map[string]string{current: activeTarget, firstPlace.Link: firstWant} {
				link, err := os.Readlink(p)
				must(t, err)
				if link != want {
					t.Errorf("%s -> %q, want %q", p, link, want)
				}
			}
			for p, want := range map[string]string{data: "keep me", foreign.Link: "external program", marker: current + "\n"} {
				got, err := os.ReadFile(p)
				must(t, err)
				if string(got) != want {
					t.Errorf("%s = %q, want %q", p, got, want)
				}
			}
			entries, err := os.ReadDir(filepath.Dir(firstPlace.Link))
			must(t, err)
			if len(entries) != 2 {
				t.Errorf("unexpected command directory entries: %v", entries)
			}
		})
	}
}
