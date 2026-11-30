// T293 U1 and U7 (S10; odd/tasks/t293-design.md Classes 1, 4 and 6; the
// owner's answers L107): Jhon's own commands are judged as the writes they
// make. An agent's `jhon settings set|reset|migrate` on the owner's real
// settings is refused in every mode for every caller, by every spelling the
// guard reads; a line whose settings file is scratch keeps working. `jhon
// release install`, `jhon update` (and --rollback) and `jhon setup` are
// refused; `jhon sync` keeps its ask, which names the tree it builds from;
// the profiles stay as they are. A Bash write into the runtimes'
// projections is refused as a file tool's is. A path one of Jhon's commands
// writes because a variable or an option names it is judged as that write.

package guards

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// ownSG is a scratch home with Jhon's settings and the runtimes' folders,
// beside the project, and the expansion of <H>, <TMP>, <P>.
func ownSG(t *testing.T) (sgEnv, string, func(string) string) {
	t.Helper()
	s, home := homeSG(t)
	support.Write(t, home, map[string]string{
		".config/jhon/settings.toml": "schema = 1\n", ".claude/agents/jhon-builder.md": "x\n", ".pi/agent/settings.json": "{}\n",
	})
	return s, home, func(c string) string { return strings.ReplaceAll(s.expand(c), "<H>", home) }
}

// ownCallers are the callers a line is judged for: Claude Code's top level
// that can be asked and the one that cannot, a sub-agent, and pi's top
// level (the guard scoped to every agent).
var ownCallers = map[string]sgOpts{
	"top-default": top(),
	"top-bypass":  {top: true, mode: ptr("bypassPermissions")},
	"subagent":    {},
	"pi":          {top: true, owner: ptr("*")},
}

// settingsWrites change the owner's real settings, by every spelling.
var settingsWrites = []string{
	"jhon settings set sandbox.mode off",
	"jhon settings set sandbox.allow_write /",
	"jhon settings set sandbox.deploy_tools aws",
	"jhon settings set sandbox.docker true",
	"jhon settings set claude_code.connectors true",
	"jhon settings set runtimes.claude_code false",
	"jhon settings set integrations.engram false",
	"jhon settings set shell.appearance.ascii true",
	"jhon settings migrate",
	"jhon settings reset sandbox.mode",
	"sh -c 'jhon settings set sandbox.mode off'",
	"bash -c \"jhon settings set sandbox.mode off\"",
	"env jhon settings set sandbox.mode off",
	"nice -n 5 jhon settings set sandbox.mode off",
	"go run ./engine/cmd/jhon settings set sandbox.mode off",
	"<H>/.local/bin/jhon settings set sandbox.mode off",
	"./build/jhon settings set sandbox.mode off",
	"jhon sandbox run -- jhon settings set sandbox.mode off",
	"jhon sandbox run --profile unsandboxed -- sh -c 'jhon settings set sandbox.mode off'",
	"jhon $(echo settings) set sandbox.mode off",
	"jhon sett* set sandbox.mode off",
	"jhon settings $(echo set) sandbox.mode off",
	"JHON_SETTINGS=<H>/.config/jhon/settings.toml jhon settings set sandbox.mode off",
	"JHON_SETTINGS=<TMP>/real-link jhon settings set sandbox.mode off",
	"JHON_SETTINGS=$SOMEWHERE jhon settings set sandbox.mode off",
	"XDG_CONFIG_HOME=<H>/.config jhon settings set sandbox.mode off",
}

// installWrites replace or change the Jhon whose guards judge the agent.
var installWrites = []string{
	"jhon release install <TMP>/x.tar.gz",
	"jhon update",
	"jhon update --rollback",
	"jhon update --json",
	"jhon setup",
	"go run ./engine/cmd/jhon update --rollback",
	"sh -c 'jhon release install x.tar.gz'",
}

// projectionWrites write the runtimes' projections of Jhon by Bash.
var projectionWrites = []string{
	"touch <H>/.claude/agents/jhon-builder.md",
	"echo x >> <H>/.pi/agent/settings.json",
	"cp <TMP>/a.md <H>/.claude/agents/",
	"echo x > <H>/.claude/CLAUDE.md",
	"tee <H>/.pi/agent/jhon-orchestrator.md < /dev/null",
}

// ownAllowed pass for every caller in normal mode: the settings read, a
// scratch settings file named on the line, the update checked, the
// profiles (Q3: as today), a write into the scratch folder.
var ownAllowed = []string{
	"jhon settings",
	"jhon settings list --json",
	"jhon settings get sandbox.mode",
	"jhon settings --help",
	"jhon settings set --help",
	"jhon update --check",
	"jhon update --check --json",
	"JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off",
	"JHON_SETTINGS=<P>/s.toml go run ./engine/cmd/jhon settings set sandbox.mode off",
	"HOME=<TMP>/h jhon settings set sandbox.mode off",
	"XDG_CONFIG_HOME=<TMP>/c jhon settings migrate",
	"jhon profile use fast",
	"jhon profile set fast model sonnet",
	"jhon release --help",
	"jhon setup --help",
}

func TestT293AnAgentsOwnCommandsThatChangeJhonAreRefused(t *testing.T) {
	t.Parallel()
	s, home, x := ownSG(t)
	if err := os.Symlink(filepath.Join(home, ".config", "jhon", "settings.toml"), filepath.Join(s.tmp, "real-link")); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"normal", "yolo", "super-yolo"} {
		code(t, support.Jhon(t, s.p, s.env, "mode", mode), 0, "mode "+mode)
		for who, o := range ownCallers {
			for _, line := range settingsWrites {
				r := s.bash(t, x(line), o)
				if r.Code != 2 || !strings.Contains(r.Stderr, "the settings are the owner's") || !strings.Contains(r.Stderr, "the owner runs `jhon settings") ||
					!strings.Contains(r.Stderr, "JHON_SETTINGS=$TMPDIR/s.toml") {
					t.Errorf("%s, %s, %s: exit %d, want the settings refusal with its fix: %s%s", mode, who, line, r.Code, r.Stdout, r.Stderr)
				}
			}
			for _, line := range installWrites {
				r := s.bash(t, x(line), o)
				if r.Code != 2 || !strings.Contains(r.Stderr, "Jhon's install is the owner's") || !strings.Contains(r.Stderr, "the owner runs `jhon ") {
					t.Errorf("%s, %s, %s: exit %d, want the install refusal with its fix: %s%s", mode, who, line, r.Code, r.Stdout, r.Stderr)
				}
			}
			for _, line := range projectionWrites {
				r := s.bash(t, x(line), o)
				if r.Code != 2 || !strings.Contains(r.Stderr, "a runtime's projection of Jhon") {
					t.Errorf("%s, %s, %s: exit %d, want the projection refusal: %s%s", mode, who, line, r.Code, r.Stdout, r.Stderr)
				}
			}
		}
	}
}

// A settings file the hook's own environment names: scratch passes, the
// owner's real file is the real file.
func TestT293TheHooksOwnSettingsFileDecides(t *testing.T) {
	t.Parallel()
	s, home, x := ownSG(t)
	line := x("jhon settings set sandbox.mode off")
	scratch := s
	scratch.env = append(append([]string{}, s.env...), "JHON_SETTINGS="+filepath.Join(s.tmp, "s.toml"))
	for who, o := range ownCallers {
		if r := scratch.bash(t, line, o); r.Code != 0 {
			t.Errorf("%s, JHON_SETTINGS scratch in the hook's environment: exit %d, want it allowed: %s%s", who, r.Code, r.Stdout, r.Stderr)
		}
	}
	real := s
	real.env = append(append([]string{}, s.env...), "JHON_SETTINGS="+filepath.Join(home, ".config", "jhon", "settings.toml"))
	for who, o := range ownCallers {
		if r := real.bash(t, line, o); r.Code != 2 {
			t.Errorf("%s, JHON_SETTINGS naming the real file: exit %d, want it refused: %s%s", who, r.Code, r.Stdout, r.Stderr)
		}
	}
}

// PRESERVE: the settings read, a scratch settings file, the update
// checked, the profiles (Q3) and the helps pass as before.
func TestT293JhonsReadsAndScratchSettingsPass(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for who, o := range ownCallers {
		for _, line := range ownAllowed {
			r := s.bash(t, x(line), o)
			if d, _, _ := decision(t, r.Stdout); r.Code != 0 || d == "ask" || d == "deny" {
				t.Errorf("%s, %s: exit %d, want it allowed: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}

// `jhon sync` keeps its ask at the top level and its refusal in a
// sub-agent; the ask names the tree it builds Jhon from.
func TestT293SyncIsAskedAndNamesItsTree(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for line, tree := range map[string]string{
		"JHON_SOURCE=<P> jhon sync":     "builds and installs Jhon from " + s.p,
		"JHON_SOURCE=$SRC jhon sync":    "builds and installs Jhon from a tree the guard cannot read (JHON_SOURCE=$SRC)",
		"jhon sync":                     "builds and installs Jhon from ",
		"env JHON_SOURCE=<P> jhon sync": "builds and installs Jhon from " + s.p,
	} {
		why := askedWhy(t, s.bash(t, x(line), top()).Stdout, line)
		if !strings.Contains(why, tree) || !strings.Contains(why, "approves") {
			t.Errorf("%s: the ask %q does not name %q", line, why, tree)
		}
		if r := s.bash(t, x(line), sgOpts{}); r.Code != 2 {
			t.Errorf("%s, subagent: exit %d, want it refused: %s%s", line, r.Code, r.Stdout, r.Stderr)
		}
	}
	if r := s.bash(t, x("jhon sync --help"), top()); r.Code != 0 || strings.Contains(r.Stdout, `"ask"`) {
		t.Errorf("jhon sync --help: exit %d, want it allowed: %s%s", r.Code, r.Stdout, r.Stderr)
	}
}

// U7: a path one of Jhon's commands writes because a variable or an option
// names it is judged as that write: into Jhon's own folders refused, into
// scratch or the project passed.
func TestT293APathJhonWritesByAVariableOrAnOptionIsThatWrite(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for _, line := range []string{
		"JHON_EXECUTIONS_REPORT=<H>/.config/jhon/settings.toml jhon executions run",
		"JHON_EXECUTIONS_REPORT=<H>/.local/state/jhon/grants/push.json jhon executions run --affected",
		"env JHON_EXECUTIONS_REPORT=<H>/.local/share/jhon/current jhon executions prime",
		"jhon palette --write-pi <H>/.local/share/jhon",
		"jhon palette --write-pi <H>/.claude/agents",
		"jhon release pack --out <H>/.local/share/jhon/releases",
		"jhon release pack --version 9.9.9 --out <H>/.config/jhon",
	} {
		for who, o := range ownCallers {
			r := s.bash(t, x(line), o)
			if r.Code != 2 || !strings.Contains(r.Stderr, "refused") {
				t.Errorf("%s, %s: exit %d, want it refused as a write into Jhon's folders: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
	for _, line := range []string{
		"JHON_EXECUTIONS_REPORT=<TMP>/report jhon executions run",
		"jhon palette --write-pi <TMP>/pi",
		"jhon release pack --out <TMP>/dist",
		"jhon release pack --out <P>/dist",
		"jhon release pack",
	} {
		for who, o := range ownCallers {
			r := s.bash(t, x(line), o)
			if d, _, _ := decision(t, r.Stdout); r.Code != 0 || d == "ask" || d == "deny" {
				t.Errorf("%s, %s: exit %d, want it allowed: %s%s", who, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}
