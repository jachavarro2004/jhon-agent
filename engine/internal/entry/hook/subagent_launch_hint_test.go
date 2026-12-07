package hook

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// T277 C3 (phase2-guards L414): launching a sub-agent does not by itself
// point Claude Code's session to the full context; the pointer comes, once
// per session, only when the work in the session's folder is not small
// (ldd.NotSmall, SessionStart's reading). A launch on small work, or with
// no change selected, gives nothing.

// launchIn is agent-hooks' PostToolUse answer to a sub-agent launch (tool)
// from repo.
func launchIn(t *testing.T, session, tool, repo string) string {
	t.Helper()
	p, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "agent_type": "jhon-orchestrator", "session_id": session,
		"cwd": repo, "tool_name": tool, "tool_input": map[string]any{"subagent_type": "worker", "prompt": "x"}, "tool_response": map[string]any{}})
	code, out, errs := runAgentHooks(t, string(p))
	if code != 0 || errs != "" {
		t.Fatalf("code %d, %q", code, errs)
	}
	return out
}

// t277SmallRepo is changeRepo's repository on fix/typo with a code edit and its
// test: a small change, no folder.
func subagentLaunchHintSmallRepo(t *testing.T) string {
	t.Helper()
	repo := changeRepo(t, false)
	if out, err := exec.Command("git", "-C", repo, "checkout", "-q", "-b", "fix/typo").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for p, text := range map[string]string{"a/b.go": "package a\n\nvar B = 1\n", "a/b_test.go": "package a\n"} {
		if err := os.WriteFile(filepath.Join(repo, p), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if s, err := ldd.StatusOf(repo, nil); err != nil || s.Change == nil || !s.Small() {
		t.Fatalf("not a small change: %v %+v", err, s.Change)
	}
	return repo
}

func TestSubAgentLaunchOnSmallWorkGivesNoPointer(t *testing.T) {
	leanHome(t)
	for name, repo := range map[string]string{"no change selected": changeRepo(t, false), "a small change": subagentLaunchHintSmallRepo(t)} {
		for _, tool := range []string{"Agent", "Task"} {
			if out := launchIn(t, "s-"+tool+"-"+strings.ReplaceAll(name, " ", "-"), tool, repo); out != "" {
				t.Errorf("%s, %s launch: want nothing, got %q", name, tool, out)
			}
		}
	}
}

func TestSubAgentLaunchOnWorkNotSmallPointsOnce(t *testing.T) {
	_, full := leanHome(t)
	repo := changeRepo(t, true)
	for _, tool := range []string{"Agent", "Task"} {
		session := "s-not-small-" + tool
		out := launchIn(t, session, tool, repo)
		if !strings.Contains(out, full) || !strings.Contains(out, "before the next edit") {
			t.Errorf("%s launch, not small: want the pointer to %s, got %q", tool, full, out)
		}
		if again := launchIn(t, session, tool, repo); again != "" {
			t.Errorf("%s: the pointer came twice in one session: %q", tool, again)
		}
	}
}
