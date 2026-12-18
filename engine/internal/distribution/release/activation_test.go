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

func TestActivationRecoversAfterRendererFailure(t *testing.T) {
	for _, tc := range []struct {
		name, preflight       string
		pi, first, incomplete bool
	}{
		{name: "preflight", preflight: "echo refused >&2; exit 1"},
		{name: "legacy with pi", pi: true},
		{name: "first install without pi", first: true},
		{name: "incomplete current recovery", incomplete: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			share := filepath.Join(home, ".local/share/jhon")
			next := filepath.Join(share, "releases/next")
			current := filepath.Join(share, "current")
			old := "releases/old"
			put := func(path, body string, mode os.FileMode) {
				t.Helper()
				must(t, os.MkdirAll(filepath.Dir(path), 0o755))
				must(t, os.WriteFile(path, []byte(body), mode))
			}
			settingsFile := filepath.Join(home, "settings.toml")
			put(settingsFile, fmt.Sprintf("[runtimes]\nclaude_code = true\npi = %t\n", tc.pi), 0o600)
			t.Setenv("JHON_SETTINGS", settingsFile)
			put(filepath.Join(next, "prose/agents.yaml"), "agents:\n  - name: new-agent\n", 0o644)
			skill := filepath.Join(home, ".agents/skills/legacy/SKILL.md")
			if tc.pi {
				put(filepath.Join(home, ".agents/skills/.jhon-owned"), "legacy\n", 0o600)
				put(skill, "old skill\n", 0o644)
			}
			md := filepath.Join(home, ".claude/CLAUDE.md")
			const prior = "owner text\n<!-- jhon:start -->\nlegacy\n<!-- jhon:end -->\n"
			put(md, prior, 0o640)
			link := filepath.Join(home, ".claude/commands/legacy.md")
			const oldLink = "../../.local/share/jhon/current/commands/legacy.md"
			must(t, os.MkdirAll(filepath.Dir(link), 0o755))
			must(t, os.Symlink(oldLink, link))
			legacy := filepath.Join(home, session.LegacyInstallRecord)
			put(legacy, "legacy install\n", 0o600)
			installRecord := session.InstallPath(home)
			piRoot := filepath.Join(home, ".pi/jhon")
			piSettings := filepath.Join(piRoot, "settings.json")
			piData := filepath.Join(piRoot, "sessions/keep")
			piInstall := ""
			if tc.pi {
				put(piSettings, "{\"theme\":\"personal\"}\n", 0o600)
				put(piData, "keep\n", 0o600)
				piInstall = `echo changed > "$HOME/.pi/jhon/settings.json"
unlink "$HOME/.agents/skills/legacy/SKILL.md"
rmdir "$HOME/.agents/skills/legacy"
unlink "$HOME/.agents/skills/.jhon-owned"`
			}
			preflight := tc.preflight
			if preflight == "" {
				preflight = "echo ready; exit 0"
			}
			block := ""
			if tc.incomplete {
				block = `unlink "$JHON_ROOT" && mkdir "$JHON_ROOT"`
			}
			script := fmt.Sprintf(`#!/bin/sh
if [ "$2" = --preflight ]; then %s; fi
echo changed > "$HOME/.claude/CLAUDE.md"
chmod 600 "$HOME/.claude/CLAUDE.md"
unlink "$HOME/.claude/commands/legacy.md"
mkdir -p "$HOME/.local/bin" "$XDG_STATE_HOME/jhon" "$HOME/.claude/agents"
echo new > "$HOME/.claude/agents/new-agent.md"
ln -s "$JHON_ROOT/build/jhon" "$HOME/.local/bin/jhon"
echo new > "$XDG_STATE_HOME/jhon/install.json"
%s
%s
echo original install failure >&2
exit 1
`, preflight, piInstall, block)
			put(filepath.Join(next, Binary), script, 0o755)
			if !tc.first {
				must(t, os.MkdirAll(filepath.Join(share, old), 0o755))
				must(t, os.Symlink(old, current))
			}
			var out, errOut bytes.Buffer
			o := &Out{W: &out, E: &errOut}
			code := Reactivate(Roots{Share: share, Source: home}, o, Kept{Dir: next, Commit: "next"})
			wantOut := "release " + Tilde(next) + ":\n"
			wantErr := "refused\njhon: release next failed the preflight; nothing was activated\n"
			if tc.preflight == "" {
				wantOut += "  ready\n  ok    current -> " + Tilde(next) + "\n"
				wantErr = "original install failure\njhon: install from the release failed\n"
				if tc.incomplete {
					wantErr += "jhon: activation recovery incomplete: cannot restore " + current
					if got, ok := strings.CutPrefix(errOut.String(), wantErr); !ok || got == "\n" {
						t.Errorf("stderr %q; want prefix %q followed by filesystem error", errOut.String(), wantErr)
					}
					wantErr = errOut.String()
				}
			}
			if code != 1 || out.String() != wantOut || errOut.String() != wantErr || o.Failed != 0 {
				t.Errorf("code %d, failures %d\nstdout %q; want %q\nstderr %q; want %q", code, o.Failed, out.String(), wantOut, errOut.String(), wantErr)
			}
			assertFile := func(path, want string, mode os.FileMode) {
				t.Helper()
				if body, err := os.ReadFile(path); err != nil || string(body) != want {
					t.Errorf("%s: got %q (%v), want %q", path, body, err, want)
				}
				if fi, err := os.Stat(path); err == nil && fi.Mode().Perm() != mode {
					t.Errorf("%s: mode %v, want %v", path, fi.Mode().Perm(), mode)
				}
			}
			assertFile(md, prior, 0o640)
			assertFile(legacy, "legacy install\n", 0o600)
			if tc.pi {
				assertFile(piSettings, "{\"theme\":\"personal\"}\n", 0o600)
				assertFile(piData, "keep\n", 0o600)
				assertFile(skill, "old skill\n", 0o644)
				assertFile(filepath.Join(home, ".agents/skills/.jhon-owned"), "legacy\n", 0o600)
			}
			if target, err := os.Readlink(link); err != nil || target != oldLink {
				t.Errorf("legacy command: %q (%v), want %q", target, err, oldLink)
			}
			if !tc.first && !tc.incomplete {
				if target, err := os.Readlink(current); err != nil || target != old {
					t.Errorf("current: %q (%v), want %q", target, err, old)
				}
			}
			absent := []string{filepath.Join(home, ".local/bin"), filepath.Dir(installRecord), filepath.Join(home, ".claude/agents")}
			if tc.first {
				absent = append(absent, current)
			}
			if !tc.pi {
				absent = append(absent, piRoot)
			}
			for _, p := range absent {
				if _, err := os.Lstat(p); !os.IsNotExist(err) {
					t.Errorf("%s: got %v, want absent", p, err)
				}
			}
		})
	}
}

func TestSyncRecoversWhenTheFinalSourceCheckFails(t *testing.T) {
	// Sync normally prunes stale Go work folders shared by the user. This
	// fixture has a prebuilt release and no Go work folders of its own.
	oldPrune := syncPruneWork
	syncPruneWork = func() {}
	t.Cleanup(func() { syncPruneWork = oldPrune })
	home, source := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("JHON_SYNC_GO_TEST", "0")
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	must(t, os.WriteFile(filepath.Join(bin, "git"), []byte(`#!/bin/sh
case " $* " in
*' rev-parse '*) echo next;;
*' status '*) if [ -e "$HOME/after-install" ]; then echo ' M tracked'; fi;;
esac
`), 0o755))
	marker := filepath.Join(source, SourceMarker)
	must(t, os.MkdirAll(filepath.Dir(marker), 0o755))
	must(t, os.WriteFile(marker, nil, 0o644))
	share := filepath.Join(home, ".local/share/jhon")
	next, current := filepath.Join(share, "releases/next"), filepath.Join(share, "current")
	must(t, os.MkdirAll(filepath.Join(next, "build"), 0o755))
	must(t, os.WriteFile(filepath.Join(next, Binary), []byte(`#!/bin/sh
case "$2" in
--validate) exit 0;;
--preflight) echo ready;;
--install) mkdir -p "$HOME/.local/bin"
           ln -s "$JHON_ROOT/build/jhon" "$HOME/.local/bin/jhon"
           touch "$HOME/after-install";;
esac
`), 0o755))
	must(t, os.Symlink("releases/old", current))
	var out, errOut bytes.Buffer
	code := Sync(Roots{Share: share, Source: source}, &Out{W: &out, E: &errOut})
	if code != 1 || out.String() != "release "+Tilde(next)+":\n  ready\n  ok    current -> "+Tilde(next)+"\n" || errOut.String() != "jhon: the install changed tracked files in the source; review them\n" {
		t.Errorf("sync: code %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	if link, err := os.Readlink(current); err != nil || link != "releases/old" {
		t.Errorf("current: %q (%v), want releases/old", link, err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".local/bin")); !os.IsNotExist(err) {
		t.Errorf("first CLI projection: %v, want absent", err)
	}
}

func TestActivationRestoresSameCommitArtifactOnFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	share := filepath.Join(home, ".local/share/jhon")
	commit := strings.Repeat("a", 40)
	dir := filepath.Join(share, "releases", commit)
	stampedRelease(t, dir, "0.0.0-dev+aaaaaaa", strings.ReplaceAll(devPkg, "abc", "aaaaaaa"))
	current := filepath.Join(share, "current")
	must(t, os.Symlink(dir, current))
	before, err := os.ReadFile(filepath.Join(dir, ShellPackage))
	must(t, err)
	unpacked := t.TempDir()
	stampedRelease(t, unpacked, "0.3.0", "")
	must(t, os.RemoveAll(filepath.Join(unpacked, "shell")))
	must(t, os.WriteFile(filepath.Join(unpacked, Binary), []byte(fmt.Sprintf(`#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":"0.3.0","commit":"%s"}';;
render-engine:--preflight) echo ready;;
*) echo 'artifact refused install' >&2; exit 1;;
esac
`, commit)), 0o755))
	artifact := filepath.Join(t.TempDir(), "core.tar.gz")
	must(t, tarball(unpacked, artifact, time.Unix(0, 0)))
	sum, err := sha256File(artifact)
	must(t, err)
	must(t, os.WriteFile(artifact+".sha256", []byte(sum+"\n"), 0o644))
	var out, errOut bytes.Buffer
	if code := InstallArtifact(Roots{Share: share, Source: home}, &Out{W: &out, E: &errOut}, artifact); code != 1 || out.String() != "release "+Tilde(dir)+":\n  ready\n  ok    current -> "+Tilde(dir)+"\n" || errOut.String() != "artifact refused install\njhon: install from the release failed\n" {
		t.Errorf("install: code %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	if got, ver := stamp(current); got != commit || ver != "0.0.0-dev+aaaaaaa" {
		t.Errorf("active stamp: %s %s", got, ver)
	}
	if after, err := os.ReadFile(filepath.Join(dir, ShellPackage)); err != nil || !bytes.Equal(after, before) {
		t.Errorf("active shell: %q (%v), want %q", after, err, before)
	}
}
