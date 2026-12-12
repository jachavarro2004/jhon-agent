// Claude Code only (T229 S6): a release installed and run with no node and
// no pi. The PATH holds only the basics the install and the commands use,
// found on this machine, and stand-ins for claude, engram and codegraph; the
// HOME has no ~/.pi. The profile is chosen with `jhon settings set`, as a
// user would after the install. TestCleanInstall does not prove this: it
// creates ~/.pi and inherits the developer's PATH.
//
// A missing basic skips the test unless JHON_REQUIRE_CLAUDE_ONLY is set, as
// in the validate workflow's claude-code-only job, where a skip would leave
// the profile unproven.
package release

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// claudeOnlyBasics are the programs the install and the commands below run.
var claudeOnlyBasics = []string{"git", "tar", "gzip", "sh"}

func TestClaudeCodeOnly(t *testing.T) {
	missing := func(why string, err error) {
		t.Helper()
		if os.Getenv("JHON_REQUIRE_CLAUDE_ONLY") != "" {
			t.Fatalf("JHON_REQUIRE_CLAUDE_ONLY is set and %s: %v", why, err)
		}
		t.Skipf("%s: %v", why, err)
	}
	// go is the maintainer's, for packing the release; the user never runs it.
	if _, err := exec.LookPath("go"); err != nil {
		missing("packing the release needs go on PATH", err)
	}
	for _, tool := range claudeOnlyBasics {
		if _, err := exec.LookPath(tool); err != nil {
			missing("the Claude Code only install needs "+tool+" on PATH", err)
		}
	}
	parallel(t)

	// The user's PATH: the basics, and stand-ins for claude (it records its
	// arguments), engram and codegraph. Nothing else.
	bin := temp(t)
	for _, tool := range claudeOnlyBasics {
		p, _ := exec.LookPath(tool)
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	seen := filepath.Join(temp(t), "argv")
	recordArgv(t, filepath.Join(bin, "claude"), seen)
	for _, stub := range []string{"engram", "codegraph"} {
		if err := os.WriteFile(filepath.Join(bin, stub), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home := temp(t)
	user := []string{
		"HOME=" + home,
		"PATH=" + bin,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"TMPDIR=" + temp(t),
	}
	project := temp(t)
	as := func(t *testing.T, stdin string, args ...string) support.Result {
		t.Helper()
		return support.Run(t, support.Cmd{Args: args, Dir: project, Env: user, Stdin: stdin})
	}
	for _, absent := range []string{"node", "pi"} {
		if r := as(t, "", "sh", "-c", "command -v "+absent); r.Code == 0 {
			t.Fatalf("%s is on the user's PATH: %s", absent, r.Stdout)
		}
	}

	// The maintainer packs the release; the user installs it as install.sh does.
	src := scratchSource(t)
	out := temp(t)
	wantCode(t, run(t, scratchHome(t), cliOf(src), []string{"release", "pack", "--version", "0.2.0", "--out", out}), 0)
	artifact := filepath.Join(out, artifactName("0.2.0"))
	unpacked := temp(t)
	sh(t, unpacked, "tar", "-xzf", artifact, "build/jhon")
	wantCode(t, as(t, "", filepath.Join(unpacked, "build", "jhon"), "release", "install", artifact), 0)
	equal(t, exists(filepath.Join(home, ".pi")), false, "~/.pi after the install")
	// The install renders Claude Code: claude is on PATH.
	equal(t, exists(filepath.Join(home, ".claude", "agents", "jhon-orchestrator.md")), true, "~/.claude/agents/jhon-orchestrator.md after the install")
	jhon := filepath.Join(home, ".local", "bin", "jhon")

	wantCode(t, as(t, "", jhon, "settings", "set", "runtimes.claude_code", "true"), 0)
	wantCode(t, as(t, "", jhon, "settings", "set", "runtimes.pi", "false"), 0)

	t.Run("jhon doctor is healthy, names the profile, and has no pi problem", func(t *testing.T) {
		d := as(t, "", jhon, "doctor")
		wantCode(t, d, 0)
		match(t, d.Stdout, `(?m)^  profile: Claude Code only;`)
		noMatch(t, d.Out(), `(?m)^  (warn|FAIL)  .*\bpi\b`)
		match(t, d.Stdout, `(?m)^healthy$`)
	})

	t.Run("jhon start runs claude as jhon-orchestrator with the release's plugin", func(t *testing.T) {
		r := as(t, "", jhon, "start", "--approve-hooks", "-p", "hello")
		wantCode(t, r, 0)
		argv := seenArgv(seen)
		if len(argv) != 6 {
			t.Fatalf("claude ran with %q", argv)
		}
		equal(t, []string{argv[0], argv[1], argv[2], argv[4], argv[5]}, []string{"--agent", "jhon-orchestrator", "--plugin-dir", "-p", "hello"})
		match(t, argv[3], `^`+regexp.QuoteMeta(share(home))+`/.*/runtimes/claude-code/plugin$`)
		equal(t, exists(argv[3]), true, argv[3])
	})

	t.Run("jhon start pi says how to add pi", func(t *testing.T) {
		r := as(t, "", jhon, "start", "pi")
		wantCode(t, r, 1)
		match(t, r.Stderr, "has no settings.json; run `jhon setup` and pick pi among its runtimes first")
		equal(t, exists(filepath.Join(home, ".pi")), false, "~/.pi after jhon start pi")
	})

	t.Run("a guard decides as it does with the pi profile", func(t *testing.T) {
		payload, err := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": "rm -rf ~"}, "cwd": project, "session_id": "s", "permission_mode": "default"})
		if err != nil {
			t.Fatal(err)
		}
		guard := []string{jhon, "hook", "pre-tool", "--agent", "*", "safety-guard", "secrets-guard", "route-guard"}
		claudeOnly := as(t, string(payload), guard...)
		wantCode(t, claudeOnly, 2)
		match(t, claudeOnly.Stderr, `rm -r ~: it reaches the home directory`)
		settings := filepath.Join(temp(t), "settings.toml")
		support.Write(t, filepath.Dir(settings), map[string]string{"settings.toml": "schema = 1\n\n[runtimes]\nclaude_code = false\npi = true\n"})
		piEnv := append(slices.Clone(user), "JHON_SETTINGS="+settings)
		// The override takes effect: doctor names the pi profile, not Claude Code only.
		d := support.Run(t, support.Cmd{Args: []string{jhon, "doctor"}, Dir: project, Env: piEnv})
		match(t, d.Stdout, `(?m)^  profile: pi with jhon-shell only;`)
		noMatch(t, d.Stdout, `profile: Claude Code only`)
		piProfile := support.Run(t, support.Cmd{Args: guard, Dir: project, Env: piEnv, Stdin: string(payload)})
		equal(t, piProfile, claudeOnly)
	})
}
