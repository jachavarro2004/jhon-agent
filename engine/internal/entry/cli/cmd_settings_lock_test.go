package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
)

func TestSettingsWriterCannotReplaceProvisionalSyncMigration(t *testing.T) {
	home := syncHome(t)
	const oldProfile = `{"active":"fast"}`
	syncPut(t, profiles.Path(), oldProfile)
	path := settings.Path()
	alias := filepath.Join(home, "same-settings.toml")
	must(t, os.Symlink(path, alias))
	code, stdout, stderr, err := captureSync(t, func() (int, error) {
		return runSyncRelease([]string{"--no-guard-compare"}, func(_ release.Roots, o *release.Out) int {
			if got := settings.Str("pi.profile"); got != "fast" {
				t.Errorf("provisional migration = %q, want fast", got)
			}
			if _, err := settings.Set(alias, settings.Dashboard, "false"); err == nil || err.Error() != "settings are busy with another change or rollback; retry" {
				t.Errorf("concurrent settings writer = %v", err)
			}
			return o.Die("synthetic release failure")
		})
	})
	if err != nil || code != 1 || stdout != "" || stderr != "jhon: synthetic release failure\n" {
		t.Errorf("sync = (%d, %q, %q, %v)", code, stdout, stderr, err)
	}
	syncAbsent(t, path)
	syncContents(t, profiles.Path(), oldProfile)
	if target, err := os.Readlink(alias); err != nil || target != path {
		t.Errorf("settings alias was not preserved: %q (%v)", target, err)
	}
	if _, err := settings.Set(path, settings.Dashboard, "false"); err != nil {
		t.Errorf("settings write after failed sync: %v", err)
	}
}

func TestSettingsMigrationReportsDirectoryAlias(t *testing.T) {
	for _, name := range []string{"migrate JSON", "retired cleanup"} {
		t.Run(name, func(t *testing.T) {
			home := syncHome(t)
			t.Setenv("NO_COLOR", "1")
			t.Chdir(home)
			real, alias := filepath.Join(home, "real"), filepath.Join(home, "alias")
			must(t, os.Mkdir(real, 0o700))
			must(t, os.Symlink("real", alias))
			path := filepath.Join(alias, "settings.toml")
			t.Setenv("JHON_SETTINGS", path)
			const old = "schema = 1\n[integrations]\ndashboard = false\n"
			const profile = `{"active":"legacy"}`
			args := []string{"settings", "migrate"}
			if name == "migrate JSON" {
				syncPut(t, profiles.Path(), profile)
				args = append(args, "--json")
			} else {
				syncPut(t, path, old)
			}
			code, stdout, stderr := captureAll(t, args)
			if code != 0 || stderr != "" {
				t.Fatalf("migrate = (%d, %q, %q)", code, stdout, stderr)
			}
			backups, err := filepath.Glob(filepath.Join(real, "settings-backup-*"))
			if err != nil || len(backups) != 1 {
				t.Fatalf("backups = %v (%v), want one", backups, err)
			}
			want := filepath.Join(alias, filepath.Base(backups[0]))
			if name == "migrate JSON" {
				var rep settings.Report
				must(t, json.Unmarshal([]byte(stdout), &rep))
				if !rep.Done || rep.Path != path || rep.Backup != want {
					t.Errorf("migrate report paths = %q; want settings %q and backup %q", stdout, path, want)
				}
				syncContents(t, filepath.Join(backups[0], "profiles.json"), profile)
				if got := settings.Str("pi.profile"); got != "legacy" {
					t.Errorf("migrated profile = %q, want legacy", got)
				}
			} else {
				wantOut := "dropped 1 retired setting(s) from ~/alias/settings.toml\nbackup: " + release.Tilde(filepath.Join(want, "settings.toml")) + "\n  integrations.dashboard = false is no longer read: /jhon:dashboard opens the dashboard at this session whenever you ask; nothing else read the switch\n"
				if stdout != wantOut {
					t.Errorf("cleanup stdout = %q; want %q", stdout, wantOut)
				}
				syncContents(t, filepath.Join(backups[0], "settings.toml"), old)
				syncContents(t, filepath.Join(real, "settings.toml"), "schema = 1\n")
			}
			if target, err := os.Readlink(alias); err != nil || target != "real" {
				t.Errorf("directory alias changed: %q (%v)", target, err)
			}
		})
	}
}

func TestSettingsResourcePermissions(t *testing.T) {
	for _, name := range []string{"read-only file in writable directory", "null settings alias", "writable settings with read-only installation"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			setDashboardTestEnv(t, home)
			t.Setenv("NO_COLOR", "1")
			t.Chdir(home)
			path := filepath.Join(home, "settings.toml")
			const original = "schema = 1\n# keep me\n"
			mode := os.FileMode(0o600)
			if name == "read-only file in writable directory" {
				mode = 0o400
			}
			if name == "null settings alias" {
				must(t, os.Symlink(os.DevNull, path))
			} else {
				must(t, os.WriteFile(path, []byte(original), mode))
			}
			share := filepath.Join(home, ".local/share/jhon")
			must(t, os.MkdirAll(share, 0o700))
			must(t, os.Chmod(share, 0o500))
			t.Cleanup(func() { _ = os.Chmod(share, 0o700) })
			code, stdout, stderr := captureAll(t, []string{"settings", "set", "components.dashboard", "false"})
			if name != "null settings alias" {
				want := "components.dashboard = false in ~/settings.toml\n"
				if code != 0 || stdout != want || stderr != "" {
					t.Errorf("set = (%d, %q, %q), want (0, %q, empty stderr)", code, stdout, stderr, want)
				}
			} else {
				want := "jhon settings: write settings " + path + ": permission denied\n"
				if code != 1 || stdout != "" || stderr != want {
					t.Errorf("set = (%d, %q, %q), want (1, empty stdout, %q)", code, stdout, stderr, want)
				}
			}
			if name == "null settings alias" {
				if target, err := os.Readlink(path); err != nil || target != os.DevNull {
					t.Errorf("settings alias changed: %q (%v)", target, err)
				}
			} else {
				want := original + "\n[components]\ndashboard = false\n"
				if data, err := os.ReadFile(path); err != nil || string(data) != want {
					t.Errorf("settings = %q (%v), want %q", data, err, want)
				}
				if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
					t.Errorf("settings mode changed: %v (%v)", info, err)
				}
			}
			if files, err := os.ReadDir(share); err != nil || len(files) != 0 {
				t.Errorf("settings write touched the install: %v (%v)", files, err)
			}
		})
	}
}

// A sync with nothing to migrate only reads settings. A settings directory
// that cannot host a lock file must not stop it, as before settings were
// coordinated, and sync must not leave coordination files there.
func TestSyncWithNothingToMigrateToleratesReadOnlySettingsDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	syncHome(t)
	path := settings.Path()
	syncPut(t, path, "schema = 1\n")
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	released := false
	code, stdout, stderr, err := captureSync(t, func() (int, error) {
		return runSyncRelease([]string{"--no-guard-compare"}, func(release.Roots, *release.Out) int {
			released = true
			return 0
		})
	})
	if code != 0 || err != nil || stdout != "" || stderr != "" || !released {
		t.Errorf("sync = (%d, %q, %q, %v), released %v; want a silent success that reaches the release", code, stdout, stderr, err, released)
	}
	if locks, err := filepath.Glob(filepath.Join(dir, ".jhon-settings-*")); err != nil || len(locks) != 0 {
		t.Errorf("coordination files in a read-only settings directory: %v (%v)", locks, err)
	}
	syncContents(t, path, "schema = 1\n")
}
