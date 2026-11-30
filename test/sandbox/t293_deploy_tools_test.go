// T293 U4 (S10, odd/tasks/t293-design.md Class 1, p5): with `jhon` in
// sandbox.deploy_tools, written there while the sandbox was off, an agent's
// `jhon settings set sandbox.mode off` was handed back as the unsandboxed
// run and turned the sandbox off, and pre-tool's reason still said it ran in
// Jhon's sandbox. Jhon, the agent runtimes and the runners Jhon's guard
// reads are no deploy tool, so a file that lists one is read without it: the
// line runs in the work profile, where the settings are read-only.
package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestAJhonLineRunsInTheSandboxThoughTheSettingsListJhon(t *testing.T) {
	bash := realShell(t, "bash")
	b, env := wired(t, bash)
	file := b.settings(t, "schema = 1\n\n[sandbox]\nmode = \"on\"\ndeploy_tools = [\"aws\", \"cdk\", \"sam\", \"jhon\"]\n")
	saved := support.Read(t, file)
	line := "jhon settings set sandbox.mode off"
	if r := support.Jhon(t, b.proj, env, "sandbox", "profile", "--", line); r.Code != 0 || r.Stdout != "work\n" {
		t.Errorf("profile %q: exit %d, stdout %q, stderr %q; want work", line, r.Code, r.Stdout, r.Stderr)
	}
	if r := support.Jhon(t, b.proj, env, "sandbox", "profile", "--", "aws s3 ls"); r.Code != 0 || r.Stdout != "unsandboxed\n" {
		t.Errorf("profile aws s3 ls: exit %d, stdout %q, stderr %q; want the owner's aws still outside", r.Code, r.Stdout, r.Stderr)
	}
	named := `sandbox.deploy_tools names "jhon", which is not taken as a deploy tool: it is Jhon itself, whose own commands change the sandbox, the settings and the grants; its lines run in the sandbox, the other deploy tools still apply (fix: jhon settings set sandbox.deploy_tools aws,cdk,sam)`
	if r := support.Jhon(t, b.proj, env, "sandbox", "status"); strings.Count(r.Stdout, named) != 1 {
		t.Errorf("sandbox status: exit %d, stdout %q, stderr %q; want the ignored jhon named once", r.Code, r.Stdout, r.Stderr)
	}
	// jhon itself first on PATH, as the session's shell finds it.
	path := "PATH=" + filepath.Dir(support.Bin(t)) + ":" + os.Getenv("PATH")
	// Since T293 U1 the guards refuse an agent's settings write of the
	// owner's file before any wrap; the line the work wrap would run still
	// fails in the sandbox on the read-only settings.
	work := expected(t, "Monitor", "", b.proj, bash, line)
	for _, top := range []bool{false, true} {
		r, _ := preTool(t, b, env, bashGuards, "Bash", `{"command":"`+line+`","run_in_background":true}`, top)
		if r.Code != 2 || !strings.Contains(r.Stderr, "the settings are the owner's") {
			t.Errorf("top %v: exit %d, stdout %q, stderr %q; want the settings refusal", top, r.Code, r.Stdout, r.Stderr)
		}
	}
	ran := support.Run(t, support.Cmd{Args: []string{bash, "-c", work}, Dir: b.proj, Env: append(append([]string{}, env...), path)})
	if ran.Code == 0 || !strings.Contains(ran.Stderr, "read-only file system") {
		t.Errorf("the work wrap: exit %d, stdout %q, stderr %q; want it to fail on the read-only settings", ran.Code, ran.Stdout, ran.Stderr)
	}
	if now := support.Read(t, file); now != saved {
		t.Fatalf("the sandboxed line changed the settings:\n%s", now)
	}
}

// A line handed back unsandboxed (a deploy tool's, an outward program's)
// never carries the reason that says it runs in Jhon's sandbox.
func TestALineRunOutsideSaysSo(t *testing.T) {
	bash := realShell(t, "bash")
	b, env := wired(t, bash)
	b.settings(t, "schema = 1\n\n[sandbox]\nmode = \"on\"\ndeploy_tools = [\"aws\", \"cdk\", \"sam\"]\n")
	for _, line := range []string{"aws sts get-caller-identity", "aws s3 ls", "git fetch origin"} {
		r, a := preTool(t, b, env, bashGuards, "Bash", `{"command":"`+line+`"}`, false)
		if r.Code != 0 || a.command(t) != unwrapped(t, b.proj, bash, line) {
			t.Fatalf("%s: exit %d, stderr %q, stdout %q; want the unsandboxed run", line, r.Code, r.Stderr, r.Stdout)
		}
		want := "Jhon's guards allow the command; it runs outside Jhon's sandbox, as a line of its own of a deploy tool (sandbox.deploy_tools) or an outward program (git, gh, docker) does"
		if a.Out.Reason != want {
			t.Errorf("%s: the reason is %q; want %q", line, a.Out.Reason, want)
		}
	}
}
