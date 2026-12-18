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
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// The standalone release install shares activation: an ordinary unmarked
// file must not change its diagnostics or error recovery.
func TestReleaseInstallPreservesUnmarkedClaudeMarkdown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("PATH", "/usr/bin:/bin")
	settings := filepath.Join(home, "settings.toml")
	t.Setenv("JHON_SETTINGS", settings)
	must(t, os.WriteFile(settings, []byte("[runtimes]\nclaude_code = true\npi = false\n"), 0o600))
	md := filepath.Join(home, ".claude", "CLAUDE.md")
	const content = "ordinary instructions\n"
	must(t, os.MkdirAll(filepath.Dir(md), 0o755))
	must(t, os.WriteFile(md, []byte(content), 0o640))
	before, err := os.Lstat(md)
	must(t, err)
	share := filepath.Join(home, "share")
	current := filepath.Join(share, "current")
	must(t, os.Mkdir(share, 0o755))
	must(t, os.Symlink("releases/previous", current))
	unpacked := t.TempDir()
	commit := strings.Repeat("a", 40)
	stampedRelease(t, unpacked, "0.3.0", "")
	must(t, os.WriteFile(filepath.Join(unpacked, Binary), []byte(fmt.Sprintf(`#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":"0.3.0","commit":"%s"}';;
render-engine:--preflight) echo ready;;
*) echo 'fixture refused install' >&2; exit 1;;
esac
`, commit)), 0o755))
	artifact := filepath.Join(t.TempDir(), "core.tar.gz")
	must(t, tarball(unpacked, artifact, time.Unix(0, 0)))
	sum, err := sha256File(artifact)
	must(t, err)
	must(t, os.WriteFile(artifact+".sha256", []byte(sum+"\n"), 0o644))
	var stdout, stderr bytes.Buffer
	o := &Out{W: &stdout, E: &stderr}
	code := InstallArtifact(Roots{Share: share}, o, artifact)
	t.Logf("install: exit %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	next := filepath.Join(share, "releases", commit)
	wantOut := "release " + Tilde(next) + ":\n  ready\n  ok    current -> " + Tilde(next) + "\n"
	wantErr := "fixture refused install\njhon: install from the release failed\n"
	if code != 1 || stdout.String() != wantOut || stderr.String() != wantErr || o.Failed != 0 {
		t.Errorf("want exit 1, stdout %q, stderr %q, counter 0; got counter %d", wantOut, wantErr, o.Failed)
	}
	if got, err := os.Readlink(current); err != nil || got != "releases/previous" {
		t.Errorf("current: %q (%v), want releases/previous", got, err)
	}
	if _, err := os.Lstat(next); !os.IsNotExist(err) {
		t.Errorf("refused artifact release should be absent: %v", err)
	}
	if after, err := os.Lstat(md); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
		t.Errorf("CLAUDE.md was replaced or changed mode: %v (%v)", after, err)
	}
	if got, err := os.ReadFile(md); err != nil || string(got) != content {
		t.Errorf("CLAUDE.md contents: %q (%v), want %q", got, err, content)
	}
}

func TestActivationCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, preflight, install string
		linked, success, pi      bool
		noLegacyLookup, noLegacy bool
		guard, login, wantLogin  string
		layout                   string
		modernWithLegacyLink     bool
		writesThroughLegacyLink  bool
	}{
		{name: "legacy installer overwrites record", install: `printf changed > "$HOME/.cache/jhon/install.json"`},
		{name: "failed preflight leaves no migrated record", preflight: `echo refused >&2; exit 1`},
		{name: "preflight migration is recovered", noLegacyLookup: true, preflight: `mkdir -p "$XDG_STATE_HOME/jhon"; printf migrated > "$XDG_STATE_HOME/jhon/install.json"; echo refused >&2; exit 1`},
		{name: "legacy installer creates record", noLegacyLookup: true, noLegacy: true, install: `mkdir -p "$HOME/.cache/jhon"; printf created > "$HOME/.cache/jhon/install.json"`},
		{name: "shell and partial projections", install: `mkdir -p "$JHON_ROOT/shell" "$HOME/.local/bin"; printf installed > "$JHON_ROOT/shell/package.json"; ln -s "$JHON_ROOT/build/jhon" "$HOME/.local/bin/jhon"`},
		{name: "linked Claude projection installs", linked: true, success: true, install: `printf cleaned > "$HOME/.claude/CLAUDE.md"; exit 0`},
		{name: "linked Claude target is restored", linked: true, install: `printf cleaned > "$HOME/.claude/CLAUDE.md"; chmod 600 "$HOME/.claude/CLAUDE.md"`},
		{name: "linked Claude refuses a hardlinked target", linked: true, guard: "hardlink"},
		{name: "linked Claude refuses an out-of-home target", linked: true, guard: "outside"},
		{name: "linked Claude directory without a block", linked: true, layout: "dir-noop", success: true, install: "exit 0"},
		{name: "linked Claude directory write is recovered", linked: true, layout: "dir", install: `printf 'before\n' > "$HOME/.claude/CLAUDE.md"`},
		{name: "external Markdown without a block", linked: true, layout: "external-noop", success: true, install: "exit 0"},
		{name: "extensionless no-op", linked: true, layout: "extensionless", success: true, install: "exit 0"},
		{name: "extensionless managed write refused", linked: true, layout: "extensionless", guard: "target"},
		{name: "foreign owner no-op", linked: true, layout: "foreign", success: true, install: "exit 0"},
		{name: "foreign owner managed write refused", linked: true, layout: "foreign", guard: "target"},
		{name: "oversized no-op", linked: true, layout: "large", success: true, install: "exit 0"},
		{name: "oversized managed write refused", linked: true, layout: "large", guard: "size"},
		{name: "oversized malformed block not selected for write", linked: true, layout: "large-malformed", success: true, install: "exit 0"},
		{name: "modern writer leaves legacy symlink alone", modernWithLegacyLink: true, success: true, install: "exit 0"},
		{name: "modern writer failure keeps legacy symlink", modernWithLegacyLink: true, install: `printf changed > "$XDG_STATE_HOME/jhon/install.json"`},
		{name: "old writer replaces legacy symlink", modernWithLegacyLink: true, install: `unlink "$HOME/.cache/jhon/install.json"; printf changed > "$HOME/.cache/jhon/install.json"`},
		{name: "old writer changes uncopied legacy target", modernWithLegacyLink: true, writesThroughLegacyLink: true, install: `printf changed > "$HOME/.cache/jhon/install.json"`},
		{name: "existing pi credential is untouched", pi: true, login: "existing", wantLogin: "existing"},
		{name: "new regular credential is untouched", pi: true, install: `printf unrelated > "$HOME/.pi/jhon/auth.json"`, wantLogin: "unrelated"},
		{name: "new foreign credential link is untouched", pi: true, install: `ln -s foreign "$HOME/.pi/jhon/auth.json"`, wantLogin: "->foreign"},
		{name: "new managed credential link is removed", pi: true, install: `ln -s "$HOME/.pi/agent/auth.json" "$HOME/.pi/jhon/auth.json"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			t.Setenv("JHON_SOURCE", "")
			put := func(path, body string, mode os.FileMode) string {
				t.Helper()
				path = filepath.Join(home, path)
				must(t, os.MkdirAll(filepath.Dir(path), 0o755))
				must(t, os.WriteFile(path, []byte(body), mode))
				return path
			}
			check := func(path, want string) {
				t.Helper()
				if b, err := os.ReadFile(path); err != nil || string(b) != want {
					t.Errorf("%s: %q (%v), want %q", path, b, err, want)
				}
			}
			const base = ".local/share/jhon"
			claude := put("bin/claude", "#!/bin/sh\nprintf '[]\\n'\n", 0o700)
			t.Setenv("PATH", filepath.Dir(claude)+":/usr/bin:/bin")
			settings := put("settings.toml", fmt.Sprintf("[runtimes]\nclaude_code = true\npi = %t\n", tc.pi), 0o600)
			t.Setenv("JHON_SETTINGS", settings)
			var mdLink, target, link string
			large := tc.layout == "large" || tc.layout == "large-malformed"
			const tailOffset = int64(boundedfile.FileLimit) + 4095
			const block = "before\n<!-- jhon:start -->\nmanaged\n<!-- jhon:end -->\n"
			before := block
			if tc.linked {
				mdLink = filepath.Join(home, ".claude/CLAUDE.md")
				if tc.success && tc.layout != "" {
					before = "personal instructions; no Jhon block\n"
				}
				if tc.layout == "large-malformed" {
					before = block + block
				}
				switch {
				case tc.guard == "outside" || tc.layout == "external-noop":
					target = filepath.Join(t.TempDir(), "CLAUDE.md")
					must(t, os.WriteFile(target, []byte(before), 0o640))
					link = target
				case tc.layout == "dir" || tc.layout == "dir-noop":
					target = put("dotfiles/claude/CLAUDE.md", before, 0o640)
					mdLink, link = filepath.Join(home, ".claude"), "dotfiles/claude"
				case tc.layout == "extensionless":
					target = put("dotfiles/instructions", before, 0o640)
					link = "../dotfiles/instructions"
				default:
					target = put("dotfiles/CLAUDE.md", before, 0o640)
					link = "../dotfiles/CLAUDE.md"
				}
				if tc.layout == "foreign" {
					if os.Geteuid() != 0 {
						t.Skip("changing ownership of a synthetic fixture requires root")
					}
					must(t, os.Chown(target, 65534, -1))
				}
				if large {
					f, err := os.OpenFile(target, os.O_WRONLY|os.O_TRUNC, 0)
					must(t, err)
					_, err = f.WriteAt([]byte(before), tailOffset)
					must(t, err)
					must(t, f.Close())
				}
				if tc.guard == "hardlink" {
					must(t, os.Link(target, filepath.Join(home, "another-name.md")))
				}
				must(t, os.MkdirAll(filepath.Dir(mdLink), 0o755))
				must(t, os.Symlink(link, mdLink))
			}
			var owner, login string
			if tc.pi {
				owner = put(".pi/agent/auth.json", "fixture owner entry", 0o600)
				login = filepath.Join(home, ".pi/jhon/auth.json")
				must(t, os.MkdirAll(filepath.Dir(login), 0o755))
				if tc.login != "" {
					put(".pi/jhon/auth.json", tc.login, 0o600)
				}
			}
			preflight := tc.preflight
			if preflight == "" {
				preflight = "echo ready; exit 0"
			}
			next := filepath.Join(home, base, "releases/next")
			put(filepath.Join(base, "releases/next", Binary), "#!/bin/sh\nif [ \"$2\" = --preflight ]; then "+preflight+"; fi\n"+tc.install+"\necho fixture-failed >&2\nexit 1\n", 0o755)
			current := filepath.Join(home, base, "current")
			must(t, os.Symlink("releases/previous", current))
			t.Setenv("JHON_ROOT", next)
			source := filepath.Join(home, "checkout")
			must(t, os.Mkdir(source, 0o755))
			legacy := fmt.Sprintf(`{"installed_at":"2026-12-15T00:00:00Z","commit":"previous","source":%q}`+"\n", source)
			legacyPath := filepath.Join(home, session.LegacyInstallRecord)
			var legacyLink string
			if tc.modernWithLegacyLink {
				legacyLink = put("archive/install.json", legacy, 0o600)
				must(t, os.MkdirAll(filepath.Dir(legacyPath), 0o755))
				must(t, os.Symlink(legacyLink, legacyPath))
				put("state/jhon/install.json", legacy, 0o600)
			} else if !tc.noLegacy {
				put(session.LegacyInstallRecord, legacy, 0o600)
			}
			if tc.noLegacyLookup {
				t.Setenv("JHON_SOURCE", source)
			}
			r := Locate()
			if r.Source != source {
				t.Fatalf("located %q, want %q", r.Source, source)
			}
			var out, errOut bytes.Buffer
			code := Reactivate(r, &Out{W: &out, E: &errOut}, Kept{Dir: next, Commit: "next", Version: "fixture"})
			wantOut := "release " + Tilde(next) + ":\n"
			if tc.preflight == "" {
				wantOut += "  ready\n"
				if tc.guard == "" {
					wantOut += "  ok    current -> " + Tilde(next) + "\n"
				}
			}
			wantCode, wantErr, wantCurrent := 1, "fixture-failed\njhon: install from the release failed\n", "releases/previous"
			if tc.preflight != "" {
				wantErr = "refused\njhon: release next failed the preflight; nothing was activated\n"
			}
			if tc.guard != "" {
				reason := "linked CLAUDE.md must point to a Markdown file within HOME"
				switch tc.guard {
				case "hardlink":
					reason = "cannot back up a projection that writes through a hard link"
				case "target":
					reason = "CLAUDE.md must resolve to a regular Markdown file owned by this user"
				case "size":
					reason = "linked CLAUDE.md exceeds the recovery size limit"
				}
				wantErr = mdLink + ": " + reason + "\njhon: release next cannot save the runtime projections; nothing was activated\n"
			}
			if tc.writesThroughLegacyLink {
				wantErr += "jhon: activation recovery incomplete: cannot restore " + legacyLink + ": legacy install record link target changed or could not be checked; its contents were not copied\n"
			}
			if tc.success {
				wantCode, wantErr, wantCurrent = 0, "", next
				wantOut += "\nsessions:\n  installed previous at 2026-12-15T00:00:00Z\n  source: claude agents --json\n  no stale orchestrator session\n\nactivated jhon fixture from releases/next\n"
			}
			if code != wantCode || errOut.String() != wantErr || out.String() != wantOut {
				t.Errorf("code %d, stdout %q, stderr %q; want %d, %q, %q", code, out.String(), errOut.String(), wantCode, wantOut, wantErr)
			}
			if got, err := os.Readlink(current); err != nil || got != wantCurrent {
				t.Errorf("current: %q (%v), want %q", got, err, wantCurrent)
			}
			if tc.modernWithLegacyLink {
				want := legacy
				if tc.writesThroughLegacyLink {
					want = "changed"
				}
				check(legacyLink, want)
				check(session.InstallPath(home), legacy)
				if got, err := os.Readlink(legacyPath); got != legacyLink || err != nil {
					t.Errorf("legacy record link: %q (%v), want %q", got, err, legacyLink)
				}
			} else if !tc.noLegacy {
				check(legacyPath, legacy)
			}
			if !tc.success {
				absent := []string{filepath.Join(next, "shell"), filepath.Join(home, ".local/bin")}
				if !tc.modernWithLegacyLink {
					absent = append(absent, filepath.Dir(session.InstallPath(home)))
				}
				if tc.noLegacy {
					absent = append(absent, filepath.Dir(legacyPath))
				}
				for _, path := range absent {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Errorf("%s should be absent: %v", path, err)
					}
				}
			}
			if tc.linked {
				want := before
				if tc.success && tc.layout == "" {
					want = "cleaned"
				}
				if large {
					f, err := os.Open(target)
					must(t, err)
					tail := make([]byte, len(want)+1)
					n, err := f.ReadAt(tail, tailOffset)
					if n != len(want) || string(tail[:n]) != want {
						t.Errorf("oversized target tail: %q (%v), want %q", tail[:n], err, want)
					}
					must(t, f.Close())
				} else {
					check(target, want)
				}
				if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o640 {
					t.Errorf("linked target mode: %v (%v)", fi, err)
				}
				if got, err := os.Readlink(mdLink); got != link || err != nil {
					t.Errorf("CLAUDE.md link: %q (%v)", got, err)
				}
			}
			if tc.pi {
				check(owner, "fixture owner entry")
				switch tc.wantLogin {
				case "":
					if _, err := os.Lstat(login); !os.IsNotExist(err) {
						t.Errorf("credential link should be absent: %v", err)
					}
				case "->foreign":
					if got, err := os.Readlink(login); got != "foreign" || err != nil {
						t.Errorf("foreign link: %q (%v)", got, err)
					}
				default:
					check(login, tc.wantLogin)
				}
			}
		})
	}
}
