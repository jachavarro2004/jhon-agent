package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	_ "unsafe"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
)

// Use the release tests' prune seam so a real Sync cannot sweep shared Go work.
//
//go:linkname syncRecoveryPrune github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release.syncPruneWork
var syncRecoveryPrune func()

func TestSyncRecoversInstallRecordMigratedDuringLocate(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepare  bool
		replaced bool
	}{
		{name: "ordinary locate"},
		{name: "sync preparation", prepare: true},
		{name: "sync preparation with a replacement", prepare: true, replaced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := syncHome(t)
			source := filepath.Join(home, "source")
			// The recorded directory exists, so Locate selects it. It has no
			// source marker, so real Sync fails after migration without pruning
			// shared Go work folders or starting git, a build, or an installer.
			if err := os.Mkdir(source, 0o700); err != nil {
				t.Fatal(err)
			}
			legacy := filepath.Join(home, session.LegacyInstallRecord)
			old := `{"installed_at":"2026-09-26T01:19:40.000Z","commit":"previous","source":` + strconv.Quote(source) + `}`
			syncPut(t, legacy, old)
			path := session.InstallPath(home)
			const replacement = "unrelated replacement\n"
			run := func(r release.Roots, o *release.Out) int {
				if r.Source != source {
					t.Errorf("located source = %q, want %q", r.Source, source)
				}
				if migrated, err := os.Lstat(path); err != nil || !migrated.Mode().IsRegular() {
					t.Errorf("migration did not create a regular record: %v (%v)", migrated, err)
				}
				if tc.replaced {
					syncPut(t, path+".new", replacement)
					if err := os.Rename(path+".new", path); err != nil {
						t.Fatal(err)
					}
				}
				return release.Sync(r, o)
			}
			code, stdout, stderr, err := captureSync(t, func() (int, error) {
				if tc.prepare {
					return runSyncRelease([]string{"--no-guard-compare"}, run)
				}
				return run(release.Locate(), out()), nil
			})
			want := "jhon: sync needs the Jhon source checkout, not found at ~/source (run 'jhon sync' from your checkout once, or set JHON_SOURCE); to update an installed Jhon run 'jhon update'\n"
			if tc.replaced {
				want += "jhon: sync could not restore ~/state/jhon/install.json: changed during sync; left in place\n"
				for _, dir := range []string{filepath.Dir(path), filepath.Join(home, "state")} {
					want += "jhon: sync could not restore " + release.Tilde(dir) + ": " + (&os.PathError{Op: "remove", Path: dir, Err: syscall.ENOTEMPTY}).Error() + "\n"
				}
			}
			if code != 1 || err != nil || stdout != "" || stderr != want {
				t.Errorf("exit %d (%v), stdout %q, stderr %q; want exit 1, no stdout, stderr %q", code, err, stdout, stderr, want)
			}
			syncContents(t, legacy, old)
			if tc.replaced {
				syncContents(t, path, replacement)
			} else {
				syncAbsent(t, filepath.Join(home, "state"))
			}
			syncAbsent(t, filepath.Join(home, ".local", "share", "jhon", "current"))
		})
	}
}

func TestSyncRecoversPreparedInstallRecordAfterActivationFailure(t *testing.T) {
	prune := syncRecoveryPrune
	syncRecoveryPrune = func() {}
	t.Cleanup(func() { syncRecoveryPrune = prune })
	for _, tc := range []struct {
		name, write                           string
		pi, installFails, prior, captureFails bool
	}{
		{name: "unchanged migration"},
		{name: "installer overwrites migration", write: "overwrite"},
		{name: "installer overwrites migration with pi", write: "overwrite", pi: true},
		{name: "installer reports failure after overwrite", write: "overwrite", installFails: true},
		{name: "replacement with different bytes", write: "replace-new"},
		{name: "replacement with identical bytes", write: "replace"},
		{name: "restore prior modern record", write: "overwrite", prior: true},
		{name: "legacy capture fails", captureFails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := syncHome(t)
			t.Setenv("JHON_SYNC_GO_TEST", "0")
			source := filepath.Join(home, "source")
			syncPut(t, filepath.Join(source, release.SourceMarker), "package main\n")
			legacy, modern := filepath.Join(home, session.LegacyInstallRecord), session.InstallPath(home)
			old := `{"installed_at":"2026-09-26T01:19:40.000Z","commit":"previous","source":` + strconv.Quote(source) + `}`
			syncPut(t, legacy, old)
			if tc.prior {
				syncPut(t, modern, old)
			}
			if tc.captureFails {
				if err := os.Link(legacy, legacy+".keep"); err != nil {
					t.Fatal(err)
				}
			}
			config := "schema = 1\n[runtimes]\nclaude_code = false\npi = " + strconv.FormatBool(tc.pi) + "\n"
			configPath := os.Getenv("JHON_SETTINGS")
			syncPut(t, configPath, config)
			piSession := filepath.Join(home, ".pi", "jhon", "sessions", "keep")
			if tc.pi {
				syncPut(t, piSession, "synthetic session\n")
			}
			// The real Sync reads from a fake git executable and a prebuilt
			// release. No Git metadata, build, or host install is needed.
			git := filepath.Join(home, "bin", "git")
			syncPut(t, git, `#!/bin/sh
case " $* " in
*' rev-parse '*) printf 'next\n';;
*' status '*) if [ -e "$HOME/installed" ]; then printf ' M tracked\n'; fi;;
*) exit 1;;
esac
`)
			share := filepath.Join(home, ".local", "share", "jhon")
			next := filepath.Join(share, "releases", "next")
			binary := filepath.Join(next, release.Binary)
			script := `#!/bin/sh
set -eu
case "$2" in
--validate) exit 0;;
--preflight) printf 'ready\n';;
--install)
    record="$XDG_STATE_HOME/jhon/install.json"
    /usr/bin/grep -q previous "$record"
`
			switch tc.write {
			case "overwrite":
				script += "    printf 'installer changed the record\\n' > \"$record\"\n"
			case "replace", "replace-new":
				script += `    /bin/cp "$record" "$HOME/original-bytes"
    /bin/cp "$record" "$HOME/replacement"
`
				if tc.write == "replace-new" {
					script += "    printf 'unrelated replacement\\n' > \"$HOME/replacement\"\n"
				}
				script += `    /bin/ln "$HOME/replacement" "$HOME/replacement-identity"
    /bin/mv "$HOME/replacement" "$record"
`
			}
			if tc.installFails {
				script += "    printf 'installer refused after writing\\n' >&2; exit 1\n"
			}
			syncPut(t, binary, script+"    : > \"$HOME/installed\";;\nesac\n")
			for _, path := range []string{git, binary} {
				if err := os.Chmod(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			current := filepath.Join(share, "current")
			if err := os.Symlink("releases/old", current); err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr, err := captureSync(t, func() (int, error) {
				return Run([]string{"sync", "--no-guard-compare"})
			})
			wantOut := "release " + release.Tilde(next) + ":\n"
			wantErr := "jhon: the install changed tracked files in the source; review them\n"
			if tc.captureFails {
				wantErr = legacy + ": cannot back up a projection that writes through a hard link\njhon: release next cannot save the install records; nothing was activated\n"
				syncAbsent(t, filepath.Join(home, "installed"))
			} else {
				wantOut += "  ready\n  ok    current -> " + release.Tilde(next) + "\n"
			}
			if tc.installFails {
				wantErr = "installer refused after writing\njhon: install from the release failed\n"
			}
			switch {
			case tc.write == "replace" || tc.write == "replace-new":
				wantErr += "jhon: sync could not restore ~/state/jhon/install.json: changed during sync; left in place\n"
				for _, dir := range []string{filepath.Dir(modern), filepath.Join(home, "state")} {
					wantErr += "jhon: sync could not restore " + release.Tilde(dir) + ": " + (&os.PathError{Op: "remove", Path: dir, Err: syscall.ENOTEMPTY}).Error() + "\n"
				}
				identity, e := os.Stat(filepath.Join(home, "replacement-identity"))
				if got, err := os.Lstat(modern); e != nil || err != nil || !os.SameFile(identity, got) {
					t.Errorf("replacement inode not preserved: %v (%v, %v)", got, err, e)
				}
				if tc.write == "replace-new" {
					syncContents(t, modern, "unrelated replacement\n")
				} else if before, err := os.ReadFile(filepath.Join(home, "original-bytes")); err != nil {
					t.Error(err)
				} else {
					syncContents(t, modern, string(before))
				}
			case tc.prior:
				syncContents(t, modern, old)
			default:
				syncAbsent(t, filepath.Join(home, "state"))
			}
			if code != 1 || err != nil || stdout != wantOut || stderr != wantErr {
				t.Errorf("exit %d (%v), stdout %q, stderr %q; want exit 1, stdout %q, stderr %q", code, err, stdout, stderr, wantOut, wantErr)
			}
			if got, err := os.Readlink(current); err != nil || got != "releases/old" {
				t.Errorf("current = %q (%v), want releases/old", got, err)
			}
			syncContents(t, legacy, old)
			if tc.captureFails {
				syncContents(t, legacy+".keep", old)
			}
			syncContents(t, configPath, config)
			if tc.pi {
				syncContents(t, piSession, "synthetic session\n")
			}
		})
	}
}
