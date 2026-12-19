package release

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
)

const txPriorMarkdown = "owner text\n<!-- jhon:start -->\nold\n<!-- jhon:end -->\n"
const txPriorRecord = `{"installed_at":"2026-08-01T00:00:00Z","commit":"prior"}` + "\n"
const txNewRecord = `{"installed_at":"2026-09-01T00:00:00Z","commit":"incoming"}` + "\n"

func txPut(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(body), mode))
}

func txFile(t *testing.T, path, want string, mode os.FileMode) {
	t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != want {
		t.Errorf("%s: got %q (%v), want %q", path, b, err, want)
	}
	if fi, err := os.Stat(path); err == nil && fi.Mode().Perm() != mode {
		t.Errorf("%s: mode %v; want %v", path, fi.Mode().Perm(), mode)
	}
}

func txAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s: got %v; want absent", path, err)
	}
}

func TestActivationTransactionLateFailure(t *testing.T) {
	for _, tc := range []struct {
		name                                                                      string
		artifact, same, pi, migrated, commit, failInstall, blockCurrent, ordinary bool
		first, replaceCurrent                                                     bool
		linkedRelease, realReplacement                                            bool
		foreignPath                                                               string
	}{
		{name: "reactivate legacy with pi", pi: true, migrated: true},
		{name: "artifact new release", artifact: true},
		{name: "release replaced by directory", artifact: true, foreignPath: ".", realReplacement: true},
		{name: "release replaced by link", artifact: true, first: true, foreignPath: "."},
		{name: "owner file added to new release", artifact: true, first: true, foreignPath: "owner"},
		{name: "published shell replaced", artifact: true, same: true, foreignPath: "shell"},
		{name: "retained backup replaced", artifact: true, same: true, commit: true, foreignPath: fmt.Sprintf("shell.%d.old", os.Getpid())},
		{name: "artifact first release", artifact: true, first: true},
		{name: "artifact first release after Locate migration", artifact: true, first: true, migrated: true},
		{name: "artifact same commit", artifact: true, same: true},
		{name: "linked release abort", artifact: true, same: true, linkedRelease: true},
		{name: "linked release commit", artifact: true, same: true, linkedRelease: true, commit: true},
		{name: "artifact commit cleans backups", artifact: true, same: true, commit: true},
		{name: "artifact untracked", artifact: true, same: true, ordinary: true},
		{name: "reactivate untracked", ordinary: true},
		{name: "renderer failure recovered immediately", artifact: true, same: true, migrated: true, failInstall: true},
		{name: "incomplete recovery retains new release", artifact: true, blockCurrent: true},
		{name: "first artifact same target replacement", artifact: true, first: true, replaceCurrent: true},
		{name: "same commit artifact same target replacement", artifact: true, same: true, replaceCurrent: true},
		{name: "reactivate same target replacement", replaceCurrent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			share := filepath.Join(home, ".local/share/jhon")
			const old, id = "releases/prior", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			current, dir := filepath.Join(share, "current"), filepath.Join(share, "releases", id)
			modern, legacy := session.InstallPath(home), filepath.Join(home, session.LegacyInstallRecord)
			md, pi := filepath.Join(home, ".claude/CLAUDE.md"), filepath.Join(home, ".pi/jhon/settings.json")
			settings := filepath.Join(home, "settings.toml")
			t.Setenv("JHON_SETTINGS", settings)
			txPut(t, settings, fmt.Sprintf("[runtimes]\nclaude_code = true\npi = %t\n", tc.pi), 0o600)
			txPut(t, md, txPriorMarkdown, 0o640)
			txPut(t, legacy, txPriorRecord, 0o640)
			if !tc.migrated {
				txPut(t, modern, txPriorRecord, 0o640)
			}
			piInstall := ""
			if tc.pi {
				txPut(t, pi, "prior settings\n", 0o600)
				piInstall = `echo incoming > "$HOME/.pi/jhon/settings.json"`
			}
			bin := t.TempDir()
			txPut(t, filepath.Join(bin, "claude"), "#!/bin/sh\necho '[]'\n", 0o755)
			t.Setenv("PATH", bin+":/usr/bin:/bin")
			previous := old
			if !tc.first {
				must(t, os.MkdirAll(filepath.Join(share, old), 0o755))
			}
			if tc.first {
				previous = ""
			}
			if tc.same {
				previous = "releases/" + id
				stampedRelease(t, dir, "0.0.0-dev+aaaaaaa", strings.ReplaceAll(devPkg, "abc", "aaaaaaa"))
				if tc.linkedRelease {
					must(t, os.Rename(dir, dir+".real"))
					must(t, os.Symlink(id+".real", dir))
				}
			}
			if previous != "" {
				must(t, os.Symlink(previous, current))
			}
			t.Setenv("JHON_ROOT", current)
			t.Setenv("JHON_SOURCE", "")
			r := Locate()
			if tc.migrated && !Exists(modern) {
				t.Fatal("Locate did not migrate the synthetic record")
			}
			stage := dir
			if tc.artifact {
				stage = t.TempDir()
			}
			installStatus := "exit 0"
			if tc.failInstall {
				installStatus = "echo 'original renderer failure' >&2; exit 1"
			}
			txPut(t, filepath.Join(stage, Binary), fmt.Sprintf(`#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":"0.3.0","commit":"%s"}';;
render-engine:--preflight) echo ready;;
render-engine:--install)
  echo incoming > "$HOME/.claude/CLAUDE.md"
  printf '%%s' '%s' > "$HOME/.cache/jhon/install.json"
  printf '%%s' '%s' > "$HOME/.local/state/jhon/install.json"
  %s
  %s;;
esac
`, id, txNewRecord, txNewRecord, piInstall, installStatus), 0o755)
			var tx *ActivationTransaction
			if !tc.ordinary {
				r, tx = r.BeginActivation()
			}
			var out, errOut bytes.Buffer
			o := &Out{W: &out, E: &errOut}
			code, from := 0, "releases/aaaaaaa"
			if tc.artifact {
				artifact := filepath.Join(t.TempDir(), "core.tar.gz")
				pack := func(stage, artifact string) {
					must(t, tarball(stage, artifact, time.Unix(0, 0)))
					sum, err := sha256File(artifact)
					must(t, err)
					txPut(t, artifact+".sha256", sum+"\n", 0o644)
				}
				pack(stage, artifact)
				if tc.same && !tc.ordinary && !tc.failInstall {
					shell := t.TempDir()
					txPut(t, filepath.Join(shell, ShellPackage), strings.ReplaceAll(devPkg, "0.0.0-dev+abc", "0.3.0"), 0o644)
					txPut(t, filepath.Join(shell, "shell/marker"), "artifact shell\n", 0o644)
					pack(shell, filepath.Join(filepath.Dir(artifact), ShellArtifactName("0.3.0")))
				}
				code, from = InstallArtifact(r, o, artifact), "core.tar.gz"
			} else {
				code = Reactivate(r, o, Kept{Dir: dir, Commit: id, Version: "0.3.0"})
			}
			wantCode, wantErr := 0, ""
			wantOut := "release " + Tilde(dir) + ":\n  ready\n  ok    current -> " + Tilde(dir) + "\n"
			if tc.failInstall {
				wantCode, wantErr = 1, "original renderer failure\njhon: install from the release failed\n"
				txFile(t, md, txPriorMarkdown, 0o640)
				txAbsent(t, modern)
			} else {
				wantOut += "\nsessions:\n  installed incoming at 2026-09-01T00:00:00Z\n  source: claude agents --json\n  no stale orchestrator session\n\nactivated jhon 0.3.0 from " + from + "\n"
				txFile(t, md, "incoming\n", 0o640)
				if link, err := os.Readlink(current); err != nil || link != dir {
					t.Fatalf("after activation: current %q (%v); want %q", link, err, dir)
				}
			}
			if code != wantCode || out.String() != wantOut || errOut.String() != wantErr || o.Failed != 0 {
				t.Fatalf("code %d, failures %d\nstdout %q; want %q\nstderr %q; want %q", code, o.Failed, out.String(), wantOut, errOut.String(), wantErr)
			}
			if tc.foreignPath != "" {
				path := filepath.Join(dir, tc.foreignPath)
				moved := filepath.Join(home, "owner-copy")
				if tc.foreignPath != "owner" {
					must(t, os.Rename(path, moved))
					if tc.first {
						must(t, os.Symlink(moved, path))
					}
				}
				notes := filepath.Join(path, "notes.txt")
				txPut(t, notes, "owner data\n", 0o640)
				before, err := os.Lstat(path)
				must(t, err)
				err = tx.Finish(tc.commit)
				if err == nil || !strings.Contains(err.Error(), "activation recovery incomplete: cannot restore "+path) {
					t.Errorf("expected recovery diagnostic for %s, got %v", path, err)
				}
				if tc.realReplacement {
					want := "activation recovery incomplete: cannot restore " + path + ": release directory changed after placement"
					if err == nil || err.Error() != want {
						t.Errorf("got %v, want %q", err, want)
					}
				}
				if after, err := os.Lstat(path); err != nil || !os.SameFile(before, after) {
					t.Errorf("replacement at %s changed: %v", path, err)
				}
				txFile(t, notes, "owner data\n", 0o640)
				if tc.first {
					txAbsent(t, current)
				}
				return
			}
			var foreign os.FileInfo
			if tc.blockCurrent || tc.replaceCurrent {
				must(t, os.Rename(current, current+".moved"))
				if tc.replaceCurrent {
					must(t, os.Symlink(dir, current))
					var err error
					foreign, err = os.Lstat(current)
					must(t, err)
				} else {
					must(t, os.Mkdir(current, 0o755))
				}
			}
			if tx != nil {
				// The caller's later step failed unless it explicitly commits.
				err := tx.Finish(tc.commit)
				if tc.replaceCurrent {
					want := "activation recovery incomplete: cannot restore " + current + ": current changed after activation"
					if err == nil || err.Error() != want {
						t.Errorf("incomplete recovery: %v; want %q", err, want)
					}
					now, statErr := os.Lstat(current)
					if statErr != nil || !os.SameFile(foreign, now) {
						t.Errorf("replacement current removed or changed: %v", statErr)
					}
				} else if tc.blockCurrent {
					if err == nil || !strings.Contains(err.Error(), "activation recovery incomplete: cannot restore "+current) {
						t.Errorf("incomplete recovery: %v", err)
					}
				} else {
					must(t, err)
				}
			}
			if tc.linkedRelease {
				if got, err := os.Readlink(dir); err != nil || got != id+".real" {
					t.Errorf("original release link = %q (%v)", got, err)
				}
			}
			if tc.ordinary || tc.commit {
				txFile(t, legacy, txNewRecord, 0o640)
				txFile(t, modern, txNewRecord, 0o640)
				txFile(t, md, "incoming\n", 0o640)
			} else {
				txFile(t, md, txPriorMarkdown, 0o640)
				txFile(t, legacy, txPriorRecord, 0o640)
				if tc.migrated {
					txAbsent(t, filepath.Dir(modern))
				} else {
					txFile(t, modern, txPriorRecord, 0o640)
				}
				if tc.pi {
					txFile(t, pi, "prior settings\n", 0o600)
				}
				if tc.first && !tc.replaceCurrent {
					txAbsent(t, share)
					if tc.migrated {
						txAbsent(t, filepath.Join(home, ".local"))
					}
				} else if !tc.blockCurrent && !tc.replaceCurrent {
					if link, err := os.Readlink(current); err != nil || link != previous {
						t.Errorf("restored current %q (%v); want %q", link, err, previous)
					}
				}
			}
			if tc.same || !tc.artifact || tc.blockCurrent || tc.replaceCurrent {
				want := "0.3.0"
				if tc.same && !tc.commit && !tc.ordinary && !tc.replaceCurrent {
					want = "0.0.0-dev+aaaaaaa"
				}
				if _, ver := stamp(dir); ver != want {
					t.Errorf("binary version %q; want %q", ver, want)
				}
				if tc.same {
					pkg, err := os.ReadFile(filepath.Join(dir, ShellPackage))
					if err != nil || !strings.Contains(string(pkg), `"version": "`+want+`"`) {
						t.Errorf("shell pair %q (%v); want %q", pkg, err, want)
					}
				}
				if tc.commit || tc.same && tc.replaceCurrent {
					txFile(t, filepath.Join(dir, "shell/marker"), "artifact shell\n", 0o644)
				} else {
					txAbsent(t, filepath.Join(dir, "shell/marker"))
				}
				for _, entry := range []string{Binary, "shell", ShellPackage, shellLock} {
					matches, err := filepath.Glob(filepath.Join(dir, entry) + ".*.old")
					must(t, err)
					want := 0
					if tc.same && tc.replaceCurrent && (entry == Binary || entry == "shell") {
						want = 1
					}
					if len(matches) != want {
						t.Errorf("retained backups for %s: %v; want %d", entry, matches, want)
					}
				}
			} else {
				txAbsent(t, dir)
			}
		})
	}
}
