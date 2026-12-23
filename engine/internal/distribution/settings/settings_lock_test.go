//go:build unix

package settings

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCompatibleReadHonorsExistingSettingsLock(t *testing.T) {
	for _, constraint := range []string{"read-only parent", "hard-linked settings"} {
		t.Run(constraint, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.toml")
			const original = "schema = 1\n"
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			writer, err := Lock(path)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			if constraint == "read-only parent" {
				if os.Geteuid() == 0 {
					t.Skip("requires an unprivileged user")
				}
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			} else if err := os.Link(path, filepath.Join(dir, "linked.toml")); err != nil {
				t.Fatal(err)
			}
			compatible := func() bool { return true }
			reader, err := LockForRead(path, compatible)
			if reader != nil {
				reader.Close()
			}
			if !errors.Is(err, ErrBusy) {
				t.Errorf("compatible read while writer holds lock: %v; want busy", err)
			}
			writer.Close()
			reader, err = LockForRead(path, compatible)
			if err != nil {
				t.Fatalf("compatible read after writer closes: %v", err)
			}
			defer reader.Close()
			if data, err := os.ReadFile(path); err != nil || string(data) != original {
				t.Errorf("read coordination changed settings: %q (%v)", data, err)
			}
		})
	}
}
