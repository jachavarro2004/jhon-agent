package guards

import (
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestT274cVCSRefusalNamesOwnerAction(t *testing.T) {
	t.Parallel()
	agent := "general"
	file := vcsRepo + "/.hg/hgrc"
	r := vcsCall(t, agent, file, &agent, "Write", vcsRepo)
	wantRefused(t, r, "vcs-guard: "+file+" is inside a VCS directory (.hg); no one writes there through Write. Ask the owner to make the intended change using the version control system's own tools, not a file tool.\n", "VCS metadata")
}

func TestT274cNonGrantableAskNamesApproval(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range []struct{ command, reason string }{
		{"git config --global user.name x", "git-config: git config: it writes the global configuration, which every repository reads"},
		{"jhon start --approve-hooks", "settings: jhon start --approve-hooks: it approves, for the owner, the hooks, extensions and MCP servers a session runs outside the sandbox"},
	} {
		r := s.bash(t, c.command, sgOpts{})
		wantRefused(t, r, "safety-guard: "+c.reason+"; it is refused outside a prompt the owner can answer. No grant covers this request. Ask the top-level session to present it for approval. If no prompt is available, ask the owner to review and run the intended operation in their own terminal.\n", "no interactive prompt")
		r = s.bash(t, c.command, top())
		want := js(t, map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName": "PreToolUse", "permissionDecision": "ask",
			"permissionDecisionReason": c.reason + ". Approve this request only if you intend the operation; no grant covers it.",
		}}) + "\n"
		if r.Code != 0 || r.Stdout != want || r.Stderr != "" {
			t.Errorf("interactive: exit %d, stdout %q, stderr %q; want exit 0, stdout %q, no stderr", r.Code, r.Stdout, r.Stderr, want)
		}
	}
}

func TestT274cFrameworkRefusalNamesNextStepWithoutRepeatingCode(t *testing.T) {
	t.Parallel()
	e := newFwEnv(t)
	file := filepath.Join(e.fw, "src", "tdd-evidence.ts")
	before := support.Read(t, file)
	r := e.guard(t, "Write", write(file), fwWho{})
	const rule = "no Jhon agent writes the framework's source, releases, current pointer, CLI link, owned projections, or ~/.claude/CLAUDE.md, or runs git on them (docket AV2). If this blocks project work, tell the owner which framework change is needed and why. The owner makes that change in a separate framework docket outside Jhon agents. Do not retry the protected operation another way (contracts/runtime-boundaries.md)."
	wantRefused(t, r, "framework-guard: Write of "+file+" is under the protected path "+e.fw+": "+rule+"\n", "framework write")
	if after := support.Read(t, file); after != before {
		t.Fatal("refused framework write changed the file")
	}

	r = e.guard(t, "Bash", cmd(`node --experimental-strip-types -e "require('`+e.current+`/shell/lib/agents.ts')"`), fwWho{})
	wantRefused(t, r, "framework-guard: node runs code naming the protected path "+e.current+". Do not run or import Jhon's code by hand. To launch a sub-agent, use the subagent tool (pi) or the Agent tool (Claude Code). To read the change, use inspect. "+rule+"\n", "framework import")
}

func TestT274cBrokenGuardRenderNamesDocumentedRepair(t *testing.T) {
	t.Parallel()
	const repair = "; the render is broken. Ask the owner to run `jhon doctor`, then `jhon sync` in Jhon's source checkout to reinstall the generated hooks. Restart the session after repair.\n"
	payload := map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": "/x"}}
	for _, c := range []struct {
		guard  string
		args   []string
		reason string
	}{
		{"vcs-guard", []string{"--agent"}, "--agent was given without an agent name"},
		{"vcs-guard", []string{"--agent", "general"}, "no VCS directory names were given"},
		{"framework-guard", nil, "the guard was rendered without --agent <owner>"},
		{"framework-guard", []string{"--agent", "general"}, "no protected paths were given"},
		{"safety-guard", []string{"--agent"}, "--agent was given without an agent name"},
		{"secrets-guard", []string{"--agent"}, "--agent was given without an agent name"},
	} {
		t.Run(c.guard+"/"+c.reason, func(t *testing.T) {
			wantRefused(t, hook(t, nil, c.guard, c.args, payload), c.guard+": "+c.reason+repair, "broken render")
		})
	}
}
