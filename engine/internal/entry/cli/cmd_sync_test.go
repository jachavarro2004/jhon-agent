package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func syncHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("JHON_SETTINGS", filepath.Join(home, "config", "jhon", "settings.toml"))
	t.Setenv("JHON_PROFILES", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("JHON_ROOT", filepath.Join(home, "release"))
	t.Setenv("JHON_SOURCE", "")
	t.Setenv("JHON_IN_SANDBOX", "")
	t.Setenv("JHON_TELEMETRY", "off")
	t.Setenv("PATH", filepath.Join(home, "bin"))
	return home
}

func syncPut(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func syncAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s: want absent, got %v", path, err)
	}
}

func syncContents(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Errorf("%s: got %q (%v), want %q", path, got, err, want)
	}
}

func captureSync(t *testing.T, run func() (int, error)) (int, string, string, error) {
	t.Helper()
	var captured []*os.File
	for _, stream := range []**os.File{&os.Stdout, &os.Stderr} {
		f, err := os.CreateTemp(t.TempDir(), "output")
		if err != nil {
			t.Fatal(err)
		}
		old := *stream
		*stream = f
		t.Cleanup(func() { *stream = old; f.Close() })
		captured = append(captured, f)
	}
	code, err := run()
	contents := func(f *os.File) string {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	return code, contents(captured[0]), contents(captured[1]), err
}
