package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
)

// T301: doctor warns, never fails, when the installed Claude Code is older
// than the first that honours a hook's onFailure "block", with the fix;
// from that version on it says nothing of it.
func TestDoctorWarnsOfAClaudeCodeThatIgnoresOnFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JHON_SETTINGS", filepath.Join(t.TempDir(), "settings.toml"))
	warn := "is older than 2.1.295, the first Claude Code that honours a hook's onFailure \"block\": there a guard hook that fails or times out lets its call through, and only Jhon's own 9s deadline refuses it — run 'jhon setup', which installs Claude Code " + render.ClaudeCodeVersion
	for version, warns := range map[string]bool{"2.1.273": true, "2.0.999": true, "2.1.295-rc.1": true, "1.9.400": true, "2.1.295": false, "2.1.310": false, render.ClaudeCodeVersion: false, "3.0.0": false} {
		saved := probeVersion
		probeVersion = func(command string) (string, error) {
			if command == "claude" {
				return version + " (Claude Code)\n", nil
			}
			return "", errNotInstalled
		}
		var b strings.Builder
		o := &release.Out{W: &b, E: &b}
		doctor{o: o}.versions()
		probeVersion = saved
		got := b.String()
		if want := "  warn  claude " + version + " " + warn + "\n"; strings.Contains(got, want) != warns {
			t.Errorf("claude %s: warns %v; want %v:\n%s", version, !warns, warns, got)
		}
		if !warns && strings.Contains(got, "onFailure") {
			t.Errorf("claude %s: speaks of onFailure:\n%s", version, got)
		}
		if o.Failed != 0 {
			t.Errorf("claude %s failed doctor: %d", version, o.Failed)
		}
	}
}
