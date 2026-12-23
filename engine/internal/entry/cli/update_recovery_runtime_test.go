package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
)

func TestRetainedRendererLateRuntimeEnable(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a retained renderer subprocess")
	}
	source := repoRoot(t)
	exe, err := os.Executable()
	must(t, err)
	for _, tc := range []struct {
		name, homeDir, projection, payload string
		pi, link, dashboard, swap, only    bool
		empty, stable                      bool
	}{
		{"Pi regular file", ".pi", "jhon/settings.json", "{\"owner\":9}\n", false, false, false, false, true, false, false},
		{"Pi owner link with dashboard setting", ".pi", "jhon/settings.json", "{\"owner\":9}\n", false, true, true, false, false, false, false},
		{"Claude owner link", ".claude", "CLAUDE.md", "before\n<!-- jhon:start -->\nmanaged\n<!-- jhon:end -->\n", true, true, false, false, true, false, false},
		{"swap enabled runtime", ".pi", "jhon/settings.json", "{\"owner\":9}\n", false, true, false, true, false, false, false},
		{name: "empty Pi prior renderer", homeDir: ".pi", empty: true, only: true},
		{name: "empty Claude prior renderer", homeDir: ".claude", pi: true, empty: true, only: true},
		{name: "empty Pi current renderer", homeDir: ".pi", empty: true},
		{name: "empty Claude current renderer", homeDir: ".claude", pi: true, empty: true},
		{name: "empty Pi stable settings", homeDir: ".pi", empty: true, stable: true},
		{name: "empty Claude stable settings", homeDir: ".claude", pi: true, empty: true, stable: true},
		{name: "empty Pi stable prior renderer", homeDir: ".pi", empty: true, only: true, stable: true},
		{name: "empty Claude stable prior renderer", homeDir: ".claude", pi: true, empty: true, only: true, stable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			choices := func(claude, pi bool) string {
				doc := fmt.Sprintf("schema = 1\n[runtimes]\nclaude_code = %t\npi = %t\n", claude, pi)
				if tc.dashboard {
					doc += "[components]\ndashboard = false\n"
				}
				return doc
			}
			original := choices(!tc.pi, tc.pi)
			edited := choices(!tc.swap, true) + "# editor saved this\n"
			home := toolHome(t, original, "0.2.0", "")
			setDashboardTestEnv(t, home)
			t.Chdir(home)
			t.Setenv("NO_COLOR", "1")
			t.Setenv("PATH", filepath.Join(home, "bin"))
			t.Setenv("TMPDIR", t.TempDir()) // owns test subprocess scratch
			t.Setenv("JHON_SOURCE", source)
			t.Setenv(rollbackChild, "1")
			t.Setenv("ROLLBACK_EXE", exe)
			t.Setenv("FIXTURE_ONLY", fmt.Sprint(tc.only))
			t.Setenv("FIXTURE_STABLE", fmt.Sprint(tc.stable))
			t.Setenv("FIXTURE_OWNER_HOME", home)
			settings := filepath.Join(home, "settings.toml")
			t.Setenv("ROLLBACK_OWNER_SETTINGS", settings)
			edit := filepath.Join(home, "editor-swap")
			if !tc.stable {
				syncPut(t, edit, edited)
			}
			wantSettings := edit
			if tc.stable {
				wantSettings, edited = settings, original
			}
			editInfo, err := os.Stat(wantSettings)
			must(t, err)
			runtime := filepath.Join(home, tc.homeDir)
			projection := filepath.Join(runtime, tc.projection)
			payload := projection
			if tc.link {
				payload = filepath.Join(home, "owner-content.md")
				must(t, os.MkdirAll(filepath.Dir(projection), 0o700))
				must(t, os.Symlink(payload, projection))
			}
			var projectionInfo os.FileInfo
			if !tc.empty {
				syncPut(t, payload, tc.payload)
				projectionInfo, err = os.Lstat(projection)
				must(t, err)
			}
			skills := filepath.Join(home, ".agents/skills")
			syncPut(t, filepath.Join(skills, ".jhon-owned"), "legacy-skill\n")
			syncPut(t, filepath.Join(skills, "legacy-skill/SKILL.md"), "fixture\n")
			share := filepath.Join(home, ".local/share/jhon")
			kept := filepath.Join(share, "releases", strings.Repeat("a", 40))
			active := filepath.Join(share, "releases", strings.Repeat("b", 40))
			current := filepath.Join(share, "current")
			for _, dir := range []string{"prose", "runtimes"} {
				must(t, os.CopyFS(filepath.Join(kept, dir), os.DirFS(filepath.Join(source, dir))))
			}
			syncPut(t, filepath.Join(kept, release.ShellPackage), "{}\n")
			for dir, version := range map[string]string{kept: "0.1.0", active: "0.2.0"} {
				must(t, os.MkdirAll(dir, 0o700))
				for _, refs := range []string{"docs", "engine"} {
					must(t, os.Symlink(filepath.Join(source, refs), filepath.Join(dir, refs)))
				}
				bin := filepath.Join(dir, release.Binary)
				syncPut(t, bin, fmt.Sprintf(`#!/bin/sh
case "$1:$2" in
version:--json) echo '{"version":%q,"commit":%q}'; exit 0;;
settings:get) echo probe >> "$FIXTURE_OWNER_HOME/probes"; echo true; exit 0;;
render-engine:--install)
    [ "$(/usr/bin/readlink %q)" = %q ] || exit 41
    if [ "$FIXTURE_STABLE" = false ]; then /bin/mv "$HOME/editor-swap" "$JHON_SETTINGS" || exit 42; fi
    echo install-after-switch > "$HOME/boundary"
    if [ "$FIXTURE_ONLY" = true ]; then unset %s; fi
    "$ROLLBACK_EXE" -test.run='^TestRollbackSubprocess$' -- "$@"
    status=$?
    if [ -d "$HOME/.claude/agents" ]; then echo wrote > "$HOME/claude-wrote"; fi
    if [ -d "$HOME/.pi/jhon/agents" ]; then echo wrote > "$HOME/pi-wrote"; fi
    if [ -L "$HOME/.local/bin/jhon" ]; then echo linked > "$HOME/cli-linked"; fi
    if [ ! -e "$HOME/.agents/skills/legacy-skill" ]; then echo pruned > "$HOME/skills-pruned"; fi
    exit "$status";;
esac
exec "$ROLLBACK_EXE" -test.run='^TestRollbackSubprocess$' -- "$@"
`, version, filepath.Base(dir), current, kept, render.RollbackScopedInstallEnv))
				must(t, os.Chmod(bin, 0o700))
			}
			must(t, os.Symlink(active, current))
			code, stdout, stderr := captureAll(t, []string{"update", "--rollback"})
			const refusal = "jhon: the settings file changed while preparing rollback; retry\n"
			wantCurrent := active
			const sharedWork = "this older release did not refresh the shared installation (the jhon command link, commands and skills); run 'jhon setup' to refresh it\n"
			if tc.stable && tc.only {
				wantCurrent = kept
				skipped := map[string]string{".pi": "skip: pi (runtimes.pi = false); ~/.pi/jhon is left as is\n", ".claude": "skip: claude-code (runtimes.claude_code = false); ~/.claude is left as is\n"}[tc.homeDir]
				if code != 0 || stderr != "" || !strings.Contains(stdout, "\n"+skipped+sharedWork) ||
					strings.Count(stdout, "skip: ") != 1 || strings.Count(stdout, sharedWork) != 1 ||
					strings.Contains(stdout, "skills:\n") || !strings.HasSuffix(stdout, "rolled back to jhon 0.1.0\n") {
					t.Errorf("prior renderer rollback = (%d, %q, %q), want one %q", code, stdout, stderr, skipped+sharedWork)
				}
			} else if tc.stable {
				wantCurrent = kept
				if strings.Contains(stdout, "shared installation") {
					t.Errorf("current renderer did the shared work, but stdout = %q", stdout)
				}
				off := map[string]string{".pi": "skip: pi (runtimes.pi = false); ", ".claude": "skip: claude-code (runtimes.claude_code = false); "}[tc.homeDir]
				if !strings.Contains(stdout, off) {
					t.Errorf("rollback no longer says the disabled runtime was skipped: want %q in %q", off, stdout)
				}
				placed := map[string]string{".pi": off + "~/.pi/jhon is left as is\ncommands:\n", ".claude": off + "~/.claude is left as is\npi:\n"}[tc.homeDir]
				if strings.Count(stdout, "skip: ") != 1 || !strings.Contains(stdout, "\n"+placed) {
					t.Errorf("skip line is not once in its place: want %q in %q", placed, stdout)
				}
				if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "rolling back jhon 0.2.0 -> 0.1.0\n") ||
					!strings.Contains(stdout, "skills:\n") || !strings.HasSuffix(stdout, "rolled back to jhon 0.1.0\n") {
					t.Errorf("successful rollback = (%d, %q, %q)", code, stdout, stderr)
				}
			} else if code != 1 || stdout != "" || stderr != refusal {
				t.Errorf("rollback = (%d, %q, %q), want (1, empty, %q)", code, stdout, stderr, refusal)
			}
			if tc.empty {
				syncAbsent(t, filepath.Join(home, "probes"))
				if tc.pi {
					syncAbsent(t, filepath.Join(home, "claude-wrote"))
					syncContents(t, filepath.Join(home, "pi-wrote"), "wrote\n")
				} else {
					syncAbsent(t, filepath.Join(home, "pi-wrote"))
					syncContents(t, filepath.Join(home, "claude-wrote"), "wrote\n")
				}
			}
			syncContents(t, filepath.Join(home, "boundary"), "install-after-switch\n")
			if tc.swap {
				// Check inside the child boundary: parent recovery of the
				// formerly enabled runtime must not hide a write here.
				syncAbsent(t, filepath.Join(home, "claude-wrote"))
			}
			if tc.only {
				// A prior renderer only needs the public --only flag to protect
				// the excluded runtime, without shared install work.
				syncAbsent(t, filepath.Join(home, "cli-linked"))
				syncAbsent(t, filepath.Join(home, "skills-pruned"))
			} else {
				syncContents(t, filepath.Join(home, "cli-linked"), "linked\n")
				syncContents(t, filepath.Join(home, "skills-pruned"), "pruned\n")
			}
			cliLink := filepath.Join(home, ".local/bin/jhon")
			if tc.stable && !tc.only {
				if got, err := os.Readlink(cliLink); got != filepath.Join(current, release.Binary) || err != nil {
					t.Errorf("CLI link = %q (%v), want link through current", got, err)
				}
				syncAbsent(t, filepath.Join(skills, "legacy-skill"))
				syncAbsent(t, filepath.Join(skills, ".jhon-owned"))
				if record, ok := session.ReadInstall(home); !ok || record.Commit != filepath.Base(kept) {
					t.Errorf("install record = %+v (%t), want retained release", record, ok)
				}
			} else {
				syncAbsent(t, cliLink)
				if !tc.stable {
					syncAbsent(t, session.InstallPath(home))
				}
				syncContents(t, filepath.Join(skills, "legacy-skill/SKILL.md"), "fixture\n")
				syncContents(t, filepath.Join(skills, ".jhon-owned"), "legacy-skill\n")
			}
			syncContents(t, settings, edited)
			if after, err := os.Stat(settings); err != nil || !os.SameFile(editInfo, after) {
				t.Errorf("editor's settings file was replaced: %v", err)
			}
			if got, err := os.Readlink(current); got != wantCurrent || err != nil {
				t.Errorf("active release = %q (%v), want %q", got, err, wantCurrent)
			}
			generated := "full-pi.md"
			if tc.pi {
				generated = "full-claude-code.md"
			}
			syncAbsent(t, filepath.Join(kept, "prose", generated))
			if tc.empty {
				syncAbsent(t, runtime)
				return
			}
			if now, err := os.Lstat(projection); err != nil || !os.SameFile(projectionInfo, now) {
				t.Errorf("disabled runtime's projection was replaced: %v", err)
			}
			syncContents(t, payload, tc.payload)
			var gotPaths []string
			must(t, fs.WalkDir(os.DirFS(runtime), ".", func(path string, _ fs.DirEntry, err error) error {
				gotPaths = append(gotPaths, path)
				return err
			}))
			wantPaths := []string{".", "jhon", tc.projection}
			if tc.pi {
				wantPaths = []string{".", tc.projection}
			}
			if !slices.Equal(gotPaths, wantPaths) {
				t.Errorf("excluded runtime tree = %v, want %v", gotPaths, wantPaths)
			}
		})
	}
}
