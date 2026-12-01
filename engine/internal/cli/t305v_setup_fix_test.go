package cli

// T305's verifier (S11): doctor's warning of a Claude Code older than the
// first that honours onFailure names the fix the owner runs; when it names
// `jhon setup`, setup must install Claude Code where that older one is
// installed. Setup installs only what one of its checks gives a fix for.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/setupui"
)

func TestT305VTheOnFailureWarningsFixInstallsTheClaudeCodeItWarnsOf(t *testing.T) {
	saved := probeVersion
	t.Cleanup(func() { probeVersion = saved })
	probeVersion = func(command string) (string, bool) {
		if command == "claude" {
			return "2.1.273 (Claude Code)\n", true
		}
		return "", false
	}
	var b strings.Builder
	doctor{o: &release.Out{W: &b, E: &b}}.versions()
	warning := ""
	for _, l := range strings.Split(b.String(), "\n") {
		if strings.Contains(l, "onFailure") {
			warning = l
		}
	}
	if warning == "" {
		t.Fatalf("no onFailure warning for claude 2.1.273:\n%s", b.String())
	}
	if !strings.Contains(warning, "jhon setup") {
		return
	}
	sys := setupui.NewSystem(filepath.Join(t.TempDir(), "settings.toml"), filepath.Join(t.TempDir(), "jhon"), setupPins(), nil)
	sys.LookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil } // claude 2.1.273 is on PATH
	for _, c := range sys.Checks(setupui.Choices{ClaudeCode: true}) {
		if c.Name == "claude" && c.Fix == "" {
			t.Errorf("doctor's warning %q names `jhon setup`, but setup, with claude 2.1.273 on PATH, offers no install of Claude Code (its check: %+v)", warning, c)
		}
	}
}
