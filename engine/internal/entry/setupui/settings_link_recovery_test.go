package setupui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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
	want := "read " + s.SettingsPath + ": is a directory"
	if err := s.RunStep(Choices{ClaudeCode: true}, 0); !errors.Is(err, syscall.EISDIR) || err.Error() != want {
		t.Errorf("setup error = %v, want %q", err, want)
	}
	if got, err := os.Readlink(s.SettingsPath); err != nil || got != "." {
		t.Errorf("settings link = %q (%v)", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("unexpected settings directory entries: %v (%v)", entries, err)
	}
}

func TestSetupInvalidSettingsPath(t *testing.T) {
	for _, kind := range []string{"directory", "file with slash", "missing with slash"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := scratch(t)
			path := s.SettingsPath
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			want := &os.PathError{Op: "open", Path: path + "/", Err: syscall.ENOENT}
			switch kind {
			case "directory":
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				want = &os.PathError{Op: "read", Path: path, Err: syscall.EISDIR}
			case "file with slash":
				if err := os.WriteFile(path, []byte("# owner\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				want.Err = syscall.ENOTDIR
			}
			s.SettingsPath = want.Path
			s.Install = func(Choices) error { t.Fatal("installer called"); return nil }
			c := Choices{ClaudeCode: true}
			err := s.RunStep(c, 0)
			if err == nil {
				err = s.RunStep(c, 1)
			}
			if !errors.Is(err, want.Err) || err.Error() != want.Error() {
				t.Errorf("got %v, want %v", err, want)
			}
			switch kind {
			case "directory":
				if entries, err := os.ReadDir(path); err != nil || len(entries) != 0 {
					t.Errorf("directory changed: %v, %v", entries, err)
				}
			case "file with slash":
				if got, err := os.ReadFile(path); err != nil || string(got) != "# owner\n" {
					t.Errorf("file changed: %q, %v", got, err)
				}
			default:
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected settings entry: %v", err)
				}
			}
		})
	}
}

func TestSetupSettingsSymlinkBeforeDotDot(t *testing.T) {
	for _, outcome := range []string{"success", "failure"} {
		t.Run(outcome, func(t *testing.T) {
			s, _ := scratch(t)
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, "tree", "child"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("tree/child", filepath.Join(home, "alias")); err != nil {
				t.Fatal(err)
			}
			s.SettingsPath = home + "/alias/../settings.toml"
			other := filepath.Join(home, "settings.toml")
			target := filepath.Join(home, "tree", "settings.toml")
			// Win32 resolves .. before traversing the directory symlink.
			if runtime.GOOS == "windows" {
				target, other = other, target
			}
			const prior = "# selected\nschema = 1\n"
			if err := os.WriteFile(other, []byte("# unrelated\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(prior), 0o640); err != nil {
				t.Fatal(err)
			}
			var failure error
			if outcome == "failure" {
				failure = errors.New("runtime failed")
			}
			var seen string
			s.Install = func(Choices) error {
				raw, err := os.ReadFile(s.SettingsPath)
				if err != nil {
					t.Fatal(err)
				}
				seen = string(raw)
				return failure
			}
			c := Choices{ClaudeCode: true, Telemetry: true}
			if err := s.RunStep(c, 0); err != nil {
				t.Fatal(err)
			}
			if err := s.RunStep(c, 1); err != failure {
				t.Errorf("got %v, want %v", err, failure)
			}
			if !strings.HasPrefix(seen, "# selected") || !strings.Contains(seen, "telemetry = true") {
				t.Errorf("installer saw %q", seen)
			}
			want := seen
			if failure != nil {
				want = prior
			}
			for path, expected := range map[string]string{target: want, other: "# unrelated\n"} {
				if got, err := os.ReadFile(path); err != nil || string(got) != expected {
					t.Errorf("%s: %q, %v", path, got, err)
				}
			}
		})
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
			literal := filepath.FromSlash(".././owner.toml")
			owner := filepath.Join(dir, literal)
			mode := writableSettingsMode(0o600)
			if tc.live {
				mode = writableSettingsMode(0o640)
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
