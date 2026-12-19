package setupui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupSettingsLinkToDirectoryIsNotPublished(t *testing.T) {
	s, _ := scratch(t)
	dir := filepath.Dir(s.SettingsPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", s.SettingsPath); err != nil {
		t.Fatal(err)
	}
	want := "cannot read settings " + s.SettingsPath + ": settings path is not a regular file"
	if err := s.RunStep(Choices{ClaudeCode: true}, 0); err == nil || err.Error() != want {
		t.Errorf("setup error = %v, want %q", err, want)
	}
	if got, err := os.Readlink(s.SettingsPath); err != nil || got != "." {
		t.Errorf("settings link = %q (%v)", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("unexpected settings directory entries: %v (%v)", entries, err)
	}
}

func TestSetupSettingsLinkPublicationAndRecovery(t *testing.T) {
	const prior = "# owner\nschema = 1\n\n[runtimes]\npi = true\n"
	for _, tc := range []struct {
		name string
		live bool
		fail bool
	}{{"valid success", true, false}, {"valid failure", true, true}, {"dangling success", false, false}, {"dangling failure", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := scratch(t)
			dir := filepath.Dir(s.SettingsPath)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			literal := ".././owner.toml"
			owner := filepath.Join(dir, literal)
			mode := os.FileMode(0o600)
			if tc.live {
				mode = 0o640
				if err := os.WriteFile(owner, []byte(prior), mode); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(literal, s.SettingsPath); err != nil {
				t.Fatal(err)
			}
			failure := errors.New("synthetic runtime failure")
			calls := 0
			s.Install = func(Choices) error {
				calls++
				fi, err := os.Lstat(s.SettingsPath)
				if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != mode {
					t.Errorf("published settings mode: %v (%v)", fi, err)
				}
				raw, err := os.ReadFile(s.SettingsPath)
				if err != nil || !strings.Contains(string(raw), "telemetry = true") || tc.live && !strings.HasPrefix(string(raw), "# owner\n") {
					t.Errorf("published settings: %q (%v)", raw, err)
				}
				if tc.fail {
					return failure
				}
				return nil
			}
			c := Choices{ClaudeCode: true, Telemetry: true}
			if err := s.RunStep(c, 0); err != nil {
				t.Fatal(err)
			}
			err := s.RunStep(c, 1)
			if calls != 1 || tc.fail && err != failure || !tc.fail && err != nil {
				t.Errorf("runtime calls = %d, error = %v", calls, err)
			}
			if link, err := os.Readlink(s.SettingsPath); tc.fail && (err != nil || link != literal) || !tc.fail && err == nil {
				t.Errorf("settings link = %q (%v)", link, err)
			}
			raw, err := os.ReadFile(owner)
			if tc.live {
				fi, statErr := os.Stat(owner)
				if err != nil || string(raw) != prior || statErr != nil || fi.Mode().Perm() != mode {
					t.Errorf("target changed: %q (%v), mode %v (%v)", raw, err, fi, statErr)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Errorf("dangling target was created: %q (%v)", raw, err)
			}
		})
	}
}
