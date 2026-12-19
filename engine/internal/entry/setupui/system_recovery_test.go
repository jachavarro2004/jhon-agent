package setupui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	manifests "github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
)

// Windows exposes the read-only attribute rather than Unix permission bits.
func writableSettingsMode(unix os.FileMode) os.FileMode {
	if runtime.GOOS == "windows" {
		return 0o666
	}
	return unix
}

func TestSetupRestoresSettingsOnReportedFailure(t *testing.T) {
	const before = "# owner comment\r\nschema = 1\r\n\r\n[runtimes]\r\npi = false\r\n\r\n[pi]\r\nprofile = 'work'\r\n"
	mode := writableSettingsMode(0o640)
	for _, tc := range []struct {
		name      string
		pi        bool
		existing  bool
		failureAt int
	}{
		{"partial settings on first setup", false, false, 0},
		{"partial settings of an older install", true, true, 0},
		{"runtime failure with pi", true, true, 1},
		{"runtime failure without pi on first setup", false, false, 1},
		{"tool failure after runtimes", false, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := scratch(t)
			if tc.existing {
				if err := os.MkdirAll(filepath.Dir(s.SettingsPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(s.SettingsPath, []byte(before), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(s.SettingsPath, mode); err != nil {
					t.Fatal(err)
				}
			}
			choices := Choices{ClaudeCode: !tc.pi, Pi: tc.pi, Telemetry: true}
			want := errors.New("synthetic install failure")
			if tc.failureAt == 0 {
				choices.Palette = "invalid-palette"
			}
			if tc.failureAt == 1 {
				s.Install = func(Choices) error {
					if got := values(t, s.SettingsPath)["runtimes.pi"]; got != tc.pi {
						t.Errorf("installer saw pi = %v, want %v", got, tc.pi)
					}
					return want
				}
			}
			if tc.failureAt == 2 {
				choices.set("integrations.studio", true)
				s.InstallTool = func(manifests.Manifest) error { return want }
			}
			for i := 0; i <= tc.failureAt; i++ {
				err := s.RunStep(choices, i)
				if i != tc.failureAt && err != nil {
					t.Fatalf("step %d: %v", i, err)
				}
				if i == tc.failureAt {
					if i == 0 {
						if err == nil || err.Error() != `integrations.theme.palette: "invalid-palette" is not accepted (accepted: rose-ink, desktop (ryoku, its older name))` {
							t.Errorf("settings step error = %v", err)
						}
					} else if err != want {
						t.Errorf("step %d error = %v, want %v", i, err, want)
					}
				}
			}
			got, err := os.ReadFile(s.SettingsPath)
			if !tc.existing {
				if !errors.Is(err, os.ErrNotExist) {
					t.Errorf("settings should be absent after failure: %q (%v)", got, err)
				}
				return
			}
			fi, statErr := os.Stat(s.SettingsPath)
			if err != nil || string(got) != before || statErr != nil || fi.Mode().Perm() != mode {
				t.Errorf("settings not restored: %q (%v), stat %v (%v)", got, err, fi, statErr)
			}
		})
	}
}

func TestSetupCanRetryAfterCancellingBetweenSteps(t *testing.T) {
	s, installed := scratch(t)
	choices := Choices{ClaudeCode: true}
	if err := s.RunStep(choices, 0); err != nil {
		t.Fatal(err)
	}
	cancelled := errors.New("setup cancelled")
	if err := s.AbortInstall(cancelled); err != cancelled {
		t.Fatalf("cancel error = %v", err)
	}
	if _, err := os.Lstat(s.SettingsPath); !errors.Is(err, os.ErrNotExist) || len(*installed) != 0 {
		t.Fatalf("cancel left settings (%v) or started runtimes (%v)", err, *installed)
	}
	for i := range s.Steps(choices) {
		if err := s.RunStep(choices, i); err != nil {
			t.Fatalf("retry step %d: %v", i, err)
		}
	}
	if got := values(t, s.SettingsPath)["runtimes.claude_code"]; got != true || len(*installed) != 1 {
		t.Errorf("retry left claude = %v and installs %v", got, *installed)
	}
}

func TestSetupDoesNotOverwriteReplacementSettingsOnFailure(t *testing.T) {
	for _, name := range []string{"different file", "edited in place", "different mode", "replacement symlink"} {
		t.Run(name, func(t *testing.T) {
			s, _ := scratch(t)
			choices := Choices{ClaudeCode: true}
			failure := errors.New("synthetic runtime failure")
			var replacement []byte
			var linkTarget string
			wantMode := writableSettingsMode(0o600)
			s.Install = func(Choices) error {
				var err error
				replacement, err = os.ReadFile(s.SettingsPath)
				if err != nil {
					t.Fatal(err)
				}
				switch name {
				case "different file":
					path := filepath.Join(s.Home, "replacement")
					if err := os.WriteFile(path, replacement, wantMode); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(path, s.SettingsPath); err != nil {
						t.Fatal(err)
					}
				case "edited in place":
					replacement = append(replacement, []byte("# owner edit\n")...)
					if err := os.WriteFile(s.SettingsPath, replacement, wantMode); err != nil {
						t.Fatal(err)
					}
				case "different mode":
					wantMode = 0o640
					if runtime.GOOS == "windows" {
						wantMode = 0o444
						t.Cleanup(func() {
							if err := os.Chmod(s.SettingsPath, 0o666); err != nil {
								t.Error(err)
							}
						})
					}
					if err := os.Chmod(s.SettingsPath, wantMode); err != nil {
						t.Fatal(err)
					}
				case "replacement symlink":
					linkTarget = filepath.Join(s.Home, "external-settings")
					if err := os.Rename(s.SettingsPath, linkTarget); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(linkTarget, s.SettingsPath); err != nil {
						t.Fatal(err)
					}
				}
				return failure
			}
			if err := s.RunStep(choices, 0); err != nil {
				t.Fatal(err)
			}
			want := failure.Error() + "\ncannot restore settings " + s.SettingsPath + ": file changed; it was left as it is"
			if err := s.RunStep(choices, 1); !errors.Is(err, failure) || err.Error() != want {
				t.Errorf("runtime error = %v, want %q", err, want)
			}
			got, err := os.ReadFile(s.SettingsPath)
			fi, statErr := os.Stat(s.SettingsPath)
			if err != nil || string(got) != string(replacement) || statErr != nil || fi.Mode().Perm() != wantMode {
				t.Errorf("replacement settings changed: %q (%v), stat %v (%v)", got, err, fi, statErr)
			}
			if linkTarget != "" {
				if got, err := os.Readlink(s.SettingsPath); err != nil || got != linkTarget {
					t.Errorf("replacement symlink = %q (%v), want %q", got, err, linkTarget)
				}
			}
		})
	}
}
