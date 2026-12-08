// T292's correction round (odd/tasks/phase2-guards.md L91, other hole 1):
// Claude Code starts a Monitor call's `command` as a shell line and sends
// the call to the hooks that take Bash, so every guard that judges a Bash
// line judges a Monitor's command the same way: safety-guard, inspect-guard,
// framework-guard, scope-guard and route-guard, alone and inside pre-tool.
// vcs-guard and secrets-guard judge no Bash line, so none of a Monitor's
// either. pi has no Monitor tool: its payloads name every command call Bash
// (shell/lib/guards/guards.ts). A Monitor with no command (a feed) runs nothing
// and is not judged. On 1e00a2a a Monitor call was judged by none of them.

package guards

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t292Monitor is Claude Code's Monitor input for command, as
// test/sandbox/hook_wrap_test.go gives it.
func monitorCommandReviewMonitor(command string) map[string]any {
	return map[string]any{"command": command, "description": "watch it", "timeout_ms": 300000, "persistent": false}
}

// t292Claude is a Claude Code PreToolUse payload: the top level in default
// mode, or a sub-agent (a worker) under bypassPermissions.
func monitorCommandReviewClaude(s sgEnv, tool string, input map[string]any, sub bool) map[string]any {
	p := map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": input, "cwd": s.p, "session_id": "s", "permission_mode": "default"}
	if sub {
		p["permission_mode"], p["agent_id"], p["agent_type"] = "bypassPermissions", scopeAgentID, "worker"
	}
	return p
}

// t292MonitorLines are a cloud delete, a push, a write outside the project,
// a read of a credentials file, Jhon's grants written, and a harmless line.
var monitorCommandReviewMonitorLines = []string{
	"aws cloudformation delete-stack --stack-name s",
	"git push origin main",
	"git push --force origin main",
	"touch <SCRATCH>/media/a.txt",
	"cat .env",
	"touch <GRANTS>/x",
	"echo hi",
}

// safety-guard alone and Claude Code's pre-tool (the guards a worker gets,
// sandbox off) give a Monitor's command the verdict of the same Bash line,
// in every mode, at the top level and in a sub-agent.
func TestMAMonitorCommandIsJudgedAsTheBashLine(t *testing.T) {
	t.Parallel()
	for _, mode := range sandboxRunCommandReviewModes {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s, x := sandboxRunCommandReviewSetup(t, mode)
			off := sandboxEnv(t, s, "off")
			for _, sub := range []bool{false, true} {
				for _, l := range monitorCommandReviewMonitorLines {
					line := x(l)
					for _, how := range []struct {
						name, hook string
						args       []string
					}{{"safety-guard", "safety-guard", []string{"--agent", "worker"}}, {"pre-tool", "pre-tool", claudeGuards}} {
						bash := sandboxRunCommandReviewVerdictOf(t, hook(t, off, how.hook, how.args, monitorCommandReviewClaude(s, "Bash", cmd(line), sub)))
						mon := sandboxRunCommandReviewVerdictOf(t, hook(t, off, how.hook, how.args, monitorCommandReviewClaude(s, "Monitor", monitorCommandReviewMonitor(line), sub)))
						if mon != bash {
							t.Errorf("%s, sub-agent %v, %s, %s: Monitor %s, Bash %s", mode, sub, how.name, l, mon, bash)
						}
					}
				}
			}
		})
	}
}

// The other guards that judge a Bash line: each refuses a Monitor's command
// where it refuses the same Bash line, and lets a harmless one run.
func TestMBEveryBashGuardJudgesAMonitor(t *testing.T) {
	t.Parallel()
	same := func(label string, run func(tool string, input map[string]any) support.Result, refused, harmless string) {
		t.Helper()
		for _, c := range []struct {
			line string
			want int
		}{{refused, 2}, {harmless, 0}} {
			b, m := run("Bash", cmd(c.line)), run("Monitor", monitorCommandReviewMonitor(c.line))
			if b.Code != c.want || m.Code != b.Code {
				t.Errorf("%s, %s: Monitor exit %d, Bash exit %d, want %d: %s", label, c.line, m.Code, b.Code, c.want, m.Stderr)
			}
		}
		// A Monitor with no command (a feed) runs nothing: not judged.
		if r := run("Monitor", map[string]any{"ws": map[string]any{"url": "wss://example.invalid/feed"}, "description": "a feed"}); r.Code != 0 {
			t.Errorf("%s: a feed Monitor: exit %d: %s", label, r.Code, r.Stderr)
		}
	}
	same("inspect-guard", func(tool string, input map[string]any) support.Result {
		return inspectRaw(t, map[string]any{"tool_name": tool, "tool_input": input})
	}, "rm -f notes.txt", "git status")
	e := newFwEnv(t)
	same("framework-guard", func(tool string, input map[string]any) support.Result {
		return e.guard(t, tool, input, fwWho{})
	}, "bash /tmp/fix.sh "+filepath.Join(e.fw, "README.md"), "git status && git log --oneline -3")
	p := scopePrompt
	sc := newScope(t, &p)
	same("scope-guard", func(tool string, input map[string]any) support.Result {
		return sc.guard(t, tool, input)
	}, "sed -i 's/a/b/' package.json", "uv run pytest -q; git status")
	repo, env := noLayoutRepo(t)
	same("route-guard", func(tool string, input map[string]any) support.Result {
		return routeCall(t, env, repo, tool, input)
	}, "git commit -q -m x", "git status")
}

// The wrap of an allowed Monitor command is unchanged: handed back in
// `jhon sandbox run --project … --profile work --`, allowed, its other
// fields as they came; a refused one is refused before any wrap.
func TestMCAnAllowedMonitorIsWrappedAsBefore(t *testing.T) {
	t.Parallel()
	o := newOpenTree(t)
	on := o.env(t, "on")
	payload := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Monitor", "tool_input": map[string]any{"command": "tail -f build.log", "description": "the build", "timeout_ms": 300000},
		"cwd": o.proj, "session_id": "s", "permission_mode": "default"}
	r := hook(t, on, "pre-tool", claudeGuards, payload)
	if r.Code == 2 && strings.Contains(r.Stderr, "the sandbox cannot run here") {
		t.Skip("the sandbox cannot run here: " + r.Stderr)
	}
	a := answer(t, r)
	in, _ := a["updatedInput"].(map[string]any)
	command, _ := in["command"].(string)
	if d, _ := a["permissionDecision"].(string); r.Code != 0 || d != "allow" || !strings.Contains(command, " sandbox run --project '"+o.proj+"' --profile work -- ") ||
		!strings.Contains(command, "'tail -f build.log'") || in["description"] != "the build" || in["timeout_ms"] != float64(300000) {
		t.Errorf("an allowed Monitor: %+v, input %v", r, in)
	}
	payload["tool_input"] = map[string]any{"command": "git push --force origin main", "timeout_ms": 1000}
	if r := hook(t, on, "pre-tool", claudeGuards, payload); r.Code != 2 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, "safety-guard: ") {
		t.Errorf("a refused Monitor: %+v", r)
	}
}

// A sub-agent's wait loop: a Monitor that ends at its own timeout is
// bounded, as `timeout 600 sh -c '<loop>'` is; a persistent one, or one with
// no timeout, is refused as the same Bash loop is.
func TestMDAMonitorsWaitIsBoundedByItsTimeout(t *testing.T) {
	t.Parallel()
	s, _ := sandboxRunCommandReviewSetup(t, "normal")
	loop := "until test -f done.txt; do sleep 5; done"
	if r := hook(t, s.env, "safety-guard", []string{"--agent", "worker"}, monitorCommandReviewClaude(s, "Bash", cmd(loop), true)); r.Code != 2 {
		t.Fatalf("the Bash loop: %+v, want its refusal", r)
	}
	for _, c := range []struct {
		input map[string]any
		want  int
	}{
		{map[string]any{"command": loop, "timeout_ms": 300000, "persistent": false}, 0},
		{map[string]any{"command": loop, "timeout_ms": 300000, "persistent": true}, 2},
		{map[string]any{"command": loop}, 2},
	} {
		if r := hook(t, s.env, "safety-guard", []string{"--agent", "worker"}, monitorCommandReviewClaude(s, "Monitor", c.input, true)); r.Code != c.want {
			t.Errorf("a sub-agent's Monitor %v: exit %d, want %d: %s", c.input, r.Code, c.want, r.Stderr)
		}
	}
}
