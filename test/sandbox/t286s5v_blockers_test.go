package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T286 S5 verifier, blocker 1: in normal mode the hook asks once for the
// agent's `pnpx cdk deploy …` (and `<path>/npx cdk deploy …`), which
// safety-guard judges as `cdk deploy …`; the owner's yes must cover the
// call the trusted cdk makes in the copy's place, as it does for npx.
func TestT286S5VTheOwnersYesCoversEveryRunnerTheGuardUnwraps(t *testing.T) {
	bash := realShell(t, "bash")
	for _, spelling := range []string{"pnpx", "TOOLS/npx"} {
		b := s5Box(t, `"default", "prod"`)
		tools := filepath.Join(b.base, "tools")
		runner := "#!/bin/sh\nPATH=$PWD/node_modules/.bin:$PATH\nwhile [ \"${1#-}\" != \"$1\" ]; do [ \"$1\" = -- ] && { shift; break; }; shift; done\nexec \"$@\"\n"
		support.Write(t, tools, map[string]string{"pnpx": runner})
		if err := os.Chmod(filepath.Join(tools, "pnpx"), 0o755); err != nil {
			t.Fatal(err)
		}
		b.settings(t, "schema = 1\n\n[sandbox]\nmode = \"on\"\ndeploy_tools = [\"aws\", \"cdk\", \"sam\"]\ndeploy_profiles = [\"default\", \"prod\"]\n")
		if m := support.Jhon(t, b.proj, b.env, "mode", "normal"); m.Code != 0 {
			t.Fatalf("jhon mode normal: %s", m.Out())
		}
		env := append(append([]string{}, b.env...), "JHON_SANDBOX_PROJECT="+b.proj, "SHELL="+bash)
		line := strings.ReplaceAll(spelling, "TOOLS", tools) + " cdk deploy --profile prod"
		pre, a := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, line)+`}`, true)
		if pre.Code != 0 || a.Out.Decision != "ask" || !strings.Contains(a.Out.Reason, "cdk deploy") {
			t.Fatalf("pre-tool for %q: exit %d, %q %q; want an ask for cdk deploy", line, pre.Code, a.Out.Decision, a.Out.Reason)
		}
		r := support.Run(t, support.Cmd{Args: []string{bash, "-c", a.command(t)}, Dir: b.proj, Env: env})
		if ran := readLines(t, filepath.Join(b.proj, "ran.log")); r.Code != 0 || !slices.Equal(ran, []string{"cdk ran deploy --profile prod key=FIXTURE-SESSION-KEY-ID"}) || !strings.Contains(r.Stderr, "the line's own judgement covers cdk deploy (the owner's yes to the line)") {
			t.Errorf("the owner's yes to %q: exit %d, ran %q, stderr %q; want the call covered and run", line, r.Code, ran, r.Stderr)
		}
	}
}

// T286 S5 verifier, blocker 2: a line in which the trusted cdk takes one
// call's place and the project's copy also runs, started in a way the shim
// cannot take (node's own options before the bin, which the docs list as
// "not taken … runs the copy as before"), must not lose the note that the
// copy ran in the sandbox with no credentials.
func TestT286S5VTheNoteNeverHidesACopyThatRan(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	// The test's trusted node (s5Box's, a program file since the trusted
	// node must be one, L136): skips node's own options, then runs the file
	// as a shell script. (The verifier's own script stand-in no longer
	// qualifies as the trusted node.)
	r := b.sh(t, b.proj, "", "npx cdk synth --profile prod && node --max-old-space-size=4096 node_modules/aws-cdk/bin/cdk deploy --profile prod")
	copied := readLines(t, filepath.Join(b.proj, "copy.log"))
	if len(copied) != 1 || !strings.HasPrefix(copied[0], "project cdk ran deploy") {
		t.Fatalf("setup: the copy ran %q; want once, for deploy (stderr %q)", copied, r.Stderr)
	}
	if !strings.Contains(r.Stderr, copyNoteHead) {
		t.Errorf("the copy ran in the sandbox with no credentials, but the note does not say so: %q", r.Stderr)
	}
}
