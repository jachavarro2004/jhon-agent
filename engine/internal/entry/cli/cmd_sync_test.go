package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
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

func TestSyncIgnoresInstallRecordWhenSourceIsExplicit(t *testing.T) {
	home := syncHome(t)
	t.Setenv("JHON_SOURCE", filepath.Join(home, "missing-source"))
	path := session.InstallPath(home)
	const target = "unrelated-target.json"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr, err := captureSync(t, func() (int, error) {
		return runSync([]string{"--no-guard-compare"})
	})
	want := "jhon: sync needs the Jhon source checkout, not found at ~/missing-source (run 'jhon sync' from your checkout once, or set JHON_SOURCE); to update an installed Jhon run 'jhon update'\n"
	if code != 1 || err != nil || stdout != "" || stderr != want {
		t.Errorf("exit %d (%v), stdout %q, stderr %q; want exit 1 and stderr %q", code, err, stdout, stderr, want)
	}
	if got, err := os.Readlink(path); err != nil || got != target {
		t.Errorf("install-record link = %q (%v), want %q", got, err, target)
	}
	syncAbsent(t, filepath.Join(filepath.Dir(path), target))
}

func TestSyncMigratesDanglingSettingsLink(t *testing.T) {
	for _, outcome := range []string{"success", "failure"} {
		t.Run(outcome, func(t *testing.T) {
			syncHome(t)
			const profile = `{"active":"fast"}`
			syncPut(t, profiles.Path(), profile)
			path := settings.Path()
			dir := filepath.Dir(path)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("relocated.toml", path); err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr, err := captureSync(t, func() (int, error) {
				return runSyncRelease([]string{"--no-guard-compare"}, func(_ release.Roots, o *release.Out) int {
					if got := settings.Str("pi.profile"); got != "fast" {
						t.Errorf("profile = %q, want fast", got)
					}
					if outcome == "failure" {
						return o.Die("synthetic release failure")
					}
					return 0
				})
			})
			if err != nil || stdout != "" {
				t.Fatalf("stdout %q, err %v", stdout, err)
			}
			syncAbsent(t, filepath.Join(dir, "relocated.toml"))
			syncContents(t, profiles.Path(), profile)
			backups, err := filepath.Glob(filepath.Join(dir, "settings-backup-*"))
			if err != nil {
				t.Fatal(err)
			}
			if outcome == "failure" {
				if code != 1 || stderr != "jhon: synthetic release failure\n" || len(backups) != 0 {
					t.Errorf("exit %d, stderr %q, backups %v", code, stderr, backups)
				}
				if got, err := os.Readlink(path); err != nil || got != "relocated.toml" {
					t.Errorf("link %q: %v", got, err)
				}
				return
			}
			if code != 0 || len(backups) != 1 {
				t.Fatalf("exit %d, stderr %q, backups %v", code, stderr, backups)
			}
			syncContents(t, filepath.Join(backups[0], "profiles.json"), profile)
			if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() || settings.Str("pi.profile") != "fast" {
				t.Errorf("settings: %v, %v", fi, err)
			}
			want := "jhon settings: migrated 1 value(s) from the old settings into " + release.Tilde(path) + " (backup: " + release.Tilde(backups[0]) + "); jhon settings migrate --json lists them\n"
			if stderr != want {
				t.Errorf("stderr %q, want %q", stderr, want)
			}
		})
	}
}

func TestSyncRestoresLegacyPreparation(t *testing.T) {
	t.Run("no source", func(t *testing.T) {
		testSyncRestoresLegacyPreparation(t, false, false)
	})
	t.Run("later failure", func(t *testing.T) {
		testSyncRestoresLegacyPreparation(t, true, false)
	})
	t.Run("later failure with an unrelated file", func(t *testing.T) {
		testSyncRestoresLegacyPreparation(t, true, true)
	})
}

func testSyncRestoresLegacyPreparation(t *testing.T, late, keepUnrelated bool) {
	t.Helper()
	home := syncHome(t)
	oldProfile, oldRecord := profiles.Path(), filepath.Join(home, session.LegacyInstallRecord)
	const profile = `{"active":"fast"}`
	const record = `{"installed_at":"2026-09-26T01:19:40.000Z","commit":"previous"}`
	syncPut(t, oldProfile, profile)
	syncPut(t, oldRecord, record)
	want := "jhon: sync needs the Jhon source checkout, not found at ~/dev/jhon (run 'jhon sync' from your checkout once, or set JHON_SOURCE); to update an installed Jhon run 'jhon update'\n"
	if late {
		want = "jhon: synthetic release failure\n"
		if err := os.Mkdir(filepath.Join(home, ".pi"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(home, "config")
	unrelated := filepath.Join(config, "unrelated")
	if keepUnrelated {
		want += "jhon: sync could not restore ~/config: " + (&os.PathError{Op: "remove", Path: config, Err: syscall.ENOTEMPTY}).Error() + "\n"
	}
	code, stdout, stderr, err := captureSync(t, func() (int, error) {
		args := []string{"--no-guard-compare"}
		if !late {
			return runSync(args)
		}
		return runSyncRelease(args, func(_ release.Roots, o *release.Out) int {
			if got := settings.Str("pi.profile"); got != "fast" {
				t.Errorf("renderer would see pi.profile = %q, want fast", got)
			}
			if keepUnrelated {
				syncPut(t, unrelated, "leave me in place\n")
			}
			return o.Die("synthetic release failure")
		})
	})
	if code != 1 || err != nil || stdout != "" || stderr != want {
		t.Errorf("exit %d (%v), stdout %q, stderr %q; want exit 1 and stderr %q", code, err, stdout, stderr, want)
	}
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(settings.Path()), "settings-backup-*"))
	if err != nil || len(backups) != 0 {
		t.Errorf("settings backups: %v (%v); want none", backups, err)
	}
	if keepUnrelated {
		syncAbsent(t, filepath.Dir(settings.Path()))
		syncContents(t, unrelated, "leave me in place\n")
	} else {
		syncAbsent(t, config)
	}
	syncAbsent(t, filepath.Join(home, "state"))
	syncContents(t, oldProfile, profile)
	syncContents(t, oldRecord, record)
}

func TestSyncKeepsTheSettingsItsRendererReadsOnSuccess(t *testing.T) {
	home := syncHome(t)
	if err := os.Mkdir(filepath.Join(home, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	const profile = `{"active":"fast"}`
	syncPut(t, profiles.Path(), profile)
	t.Setenv("JHON_TELEMETRY", "on")
	syncPut(t, filepath.Join(home, ".cache", "ryoku", "colors.json"), "{}\n")
	syncPut(t, filepath.Join(home, ".local", "share", "jhon", "herdr.json"), "{}\n")
	syncPut(t, filepath.Join(home, ".local", "bin", "herdr-jhon"), "#!/bin/sh\n")
	code, stdout, stderr, err := captureSync(t, func() (int, error) {
		return runSyncRelease([]string{"--no-guard-compare"}, func(_ release.Roots, _ *release.Out) int {
			if got := settings.Str("pi.profile"); got != "fast" {
				t.Errorf("renderer would see pi.profile = %q, want fast", got)
			}
			text, err := os.ReadFile(settings.Path())
			if err != nil || !strings.Contains(string(text), "telemetry = true") || strings.Contains(string(text), "palette") || strings.Contains(string(text), "herdr") {
				t.Errorf("renderer settings: %q (%v), want migrated telemetry and no retired palette or herdr keys", text, err)
			}
			return 0
		})
	})
	backups, globErr := filepath.Glob(filepath.Join(filepath.Dir(settings.Path()), "settings-backup-*"))
	if globErr != nil || len(backups) != 1 {
		t.Fatalf("settings backups: %v (%v), want one", backups, globErr)
	}
	want := "jhon settings: migrated 2 value(s) from the old settings into ~/config/jhon/settings.toml (backup: " + release.Tilde(backups[0]) + "); jhon settings migrate --json lists them\n"
	if code != 0 || err != nil || stdout != "" || stderr != want {
		t.Errorf("exit %d (%v), stdout %q, stderr %q; want exit 0 and stderr %q", code, err, stdout, stderr, want)
	}
	if got := settings.Str("pi.profile"); got != "fast" {
		t.Errorf("pi.profile after success = %q, want fast", got)
	}
	syncContents(t, filepath.Join(backups[0], "profiles.json"), profile)
	syncContents(t, profiles.Path(), profile)
}

func TestSyncPreparationFollowsReleaseResult(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
	}{
		{"later failure", 1},
		{"record replaced during failure", 1},
		{"success", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := syncHome(t)
			root, existing := filepath.Join(home, "new"), filepath.Join(home, "existing")
			for _, dir := range []string{root, existing} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			const config = "schema = 1\n[sandbox]\nallow_write = [\"~/new\", \"~/existing\"]\n"
			syncPut(t, settings.Path(), config)
			syncPut(t, hookRecordPath(existing), "previous approval\n")
			old := `{"installed_at":"2026-09-26T01:19:40.000Z","commit":"previous","source":` + strconv.Quote(filepath.Join(home, "source")) + `}`
			legacy := filepath.Join(home, session.LegacyInstallRecord)
			syncPut(t, legacy, old)
			if err := os.Mkdir(filepath.Join(home, "source"), 0o700); err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr, err := captureSync(t, func() (int, error) {
				return runSyncRelease([]string{"--no-guard-compare"}, func(r release.Roots, o *release.Out) int {
					if r.Source != filepath.Join(home, "source") {
						t.Errorf("source = %q", r.Source)
					}
					if tc.name == "record replaced during failure" {
						path := session.InstallPath(home)
						syncPut(t, path+".new", "new state\n")
						if err := os.Rename(path+".new", path); err != nil {
							t.Fatal(err)
						}
					}
					if tc.code != 0 {
						return o.Die("synthetic release failure")
					}
					return 0
				})
			})
			wantErr := ""
			if tc.code != 0 {
				wantErr = "jhon: synthetic release failure\n"
				if tc.name == "record replaced during failure" {
					wantErr += "jhon: sync could not restore ~/state/jhon/install.json: changed during sync; left in place\n"
				}
			}
			if code != tc.code || err != nil || stdout != "" || stderr != wantErr {
				t.Errorf("exit %d (%v), stdout %q, stderr %q; want %d and %q", code, err, stdout, stderr, tc.code, wantErr)
			}
			syncContents(t, settings.Path(), config)
			syncContents(t, legacy, old)
			syncContents(t, hookRecordPath(existing), "previous approval\n")
			if tc.code != 0 {
				syncAbsent(t, hookRecordPath(root))
				if tc.name == "record replaced during failure" {
					syncContents(t, session.InstallPath(home), "new state\n")
				} else {
					syncAbsent(t, session.InstallPath(home))
				}
			} else {
				if rec, err := readHookRecord(root); err != nil || len(rec.Files) != 0 {
					t.Errorf("new hook approval: %v (%v)", rec, err)
				}
				if _, err := os.Stat(session.InstallPath(home)); err != nil {
					t.Error(err)
				}
			}
		})
	}
}
