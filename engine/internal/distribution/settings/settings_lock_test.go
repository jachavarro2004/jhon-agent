//go:build unix

package settings

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestSettingsWriterRefusesSymlinkedLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.toml")
	if _, err := Set(path, Dashboard, "false"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	locks, err := filepath.Glob(filepath.Join(dir, "*.lock"))
	if err != nil || len(locks) != 1 {
		t.Fatalf("persistent lock: %v (%v)", locks, err)
	}
	lock := locks[0]
	if err := os.Rename(lock, lock+".fixture"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, lock); err != nil {
		t.Fatal(err)
	}
	if _, err := Set(path, Dashboard, "true"); err == nil || err.Error() != "cannot lock settings "+path+": unsafe settings lock file" {
		t.Errorf("set with a symlinked lock: %v", err)
	}
	if value, err := os.ReadFile(path); err != nil || string(value) != string(before) {
		t.Errorf("rejected write changed settings: %q (%v)", value, err)
	}
	if target, err := os.Readlink(lock); err != nil || target != path {
		t.Errorf("rejected write changed the symlink: %q (%v)", target, err)
	}
}

func TestSetupSettingsWritersStayExcludedUntilRestore(t *testing.T) {
	for _, name := range []string{"existing settings", "missing settings and parent"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, "config")
			path := filepath.Join(dir, "settings.toml")
			const before = "schema = 1\n[components]\ndashboard = true\n"
			if name == "existing settings" {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			alias := filepath.Join(home, "alias.toml")
			if err := os.Symlink(path, alias); err != nil {
				t.Fatal(err)
			}
			edit := func(p string) error {
				_, err := Set(p, Dashboard, "false")
				return err
			}
			r, err := EditForSetup(path, edit)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if r != nil {
					r.Close()
				}
			})
			const busy = "settings are busy with another change or rollback; retry"
			for _, writer := range []struct {
				name string
				run  func() error
			}{
				{"set", func() error { _, err := Set(alias, "runtimes.pi", "true"); return err }},
				{"unset", func() error { _, err := Unset(alias, Dashboard); return err }},
				{"cleanup", func() error { _, err := Cleanup(alias, time.Now()); return err }},
				{"migration", func() error { _, err := Migrate(alias, Sources{}, Evidence{}, time.Now()); return err }},
				{"setup", func() error {
					next, err := EditForSetup(alias, edit)
					if next != nil {
						next.Close()
						t.Error("contending setup published settings")
					}
					return err
				}},
			} {
				if err := writer.run(); err == nil || err.Error() != busy {
					t.Errorf("%s while setup is pending: %v; want %s", writer.name, err, busy)
				}
			}
			if target, err := os.Readlink(alias); err != nil || target != path {
				t.Errorf("contending writer touched the alias: %q (%v)", target, err)
			}
			values, err := Load(path, func(string) (string, bool) { return "", false })
			if v, _ := Find(values, Dashboard); err != nil || v.Value != false || v.Source != SourceFile {
				t.Errorf("pending settings: %#v (%v)", v, err)
			}
			if err := r.Restore(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if name == "existing settings" {
				if err != nil || string(got) != before {
					t.Errorf("restored settings = %q (%v)", got, err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Errorf("setup left settings behind: %q (%v)", got, err)
			}
			r.Close()
			r = nil
			if err := edit(path); err != nil {
				t.Errorf("ordinary write after restoration: %v", err)
			}
		})
	}
}
