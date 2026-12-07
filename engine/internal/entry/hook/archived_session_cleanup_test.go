package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// T347 (K5): the leftovers of an archived change go at the start of the
// main session of either runtime, once, and the start says so; never for
// a sub-agent, a headless run, a resume, or inside the sandbox.

// t347HookRepo is a repository on main, pushed to its origin, that holds
// change c archived, with c's worktree <dir>/repo-worktrees/c on feat/c,
// merged by a rebase after another change.
func archivedSessionCleanupHookRepo(t *testing.T) (root, wt string) {
	t.Helper()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	root, wt = filepath.Join(dir, "repo"), filepath.Join(dir, "repo-worktrees", "c")
	git := func(in string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", in, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	put := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.Mkdir(root, 0o755)
	git(root, "init", "-q")
	put(filepath.Join(root, "openspec/config.yaml"), "delivery: change\n")
	git(root, "add", "-A")
	git(root, "commit", "-q", "-m", "base")
	git(root, "worktree", "add", "-q", "-b", "feat/c", wt)
	put(filepath.Join(wt, "openspec/changes/archive/2026-12-05-c/tasks.md"), "- [x] a\n")
	put(filepath.Join(wt, "src/c.py"), "C = 1\n")
	git(wt, "add", "-A")
	git(wt, "commit", "-q", "-m", "c")
	put(filepath.Join(root, "src/other.py"), "O = 1\n")
	git(root, "add", "-A")
	git(root, "commit", "-q", "-m", "other")
	git(root, "cherry-pick", "feat/c")
	origin := filepath.Join(dir, "origin.git")
	os.Mkdir(origin, 0o755)
	git(origin, "init", "-q", "--bare")
	git(root, "remote", "add", "origin", origin)
	git(root, "push", "-q", "-u", "origin", "main")
	git(root, "remote", "set-head", "origin", "main")
	return root, wt
}

func archivedSessionCleanupLines(wt string) []string {
	return []string{
		"Jhon removed the worktree " + wt + " of archived change c: all of it is on origin/main",
		"Jhon deleted the branch feat/c of archived change c: all of it is on origin/main",
	}
}

func TestClaudeCodesMainStartRemovesTheLeftoversOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".claude", "agents")
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "jhon-orchestrator.md"), []byte(agentFile), 0o644); err != nil {
		t.Fatal(err)
	}
	start := func(cwd, source, extra string) map[string]any {
		t.Helper()
		_, out, errs := runAgentHooks(t, `{"hook_event_name":"SessionStart","source":"`+source+`","agent_type":"jhon-orchestrator"`+extra+`,"cwd":"`+cwd+`"}`, "--part", "1")
		var got map[string]any
		if errs != "" || json.Unmarshal([]byte(out), &got) != nil {
			t.Fatalf("%q %q", out, errs)
		}
		return got
	}
	// Never: a headless run (-p, the SDK), a resume, a sub-agent, a pi child, the sandbox.
	for _, tc := range []struct{ name, entry, source, extra, env string }{
		{"print mode", "sdk-cli", "startup", "", ""},
		{"no entry point", "", "startup", "", ""},
		{"a resume", "cli", "resume", "", ""},
		{"a sub-agent", "cli", "startup", `,"agent_id":"a1"`, ""},
		{"a pi child", "cli", "startup", "", "JHON_PI_CHILD"},
		{"the sandbox", "cli", "startup", "", "JHON_IN_SANDBOX"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, wt := archivedSessionCleanupHookRepo(t)
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", tc.entry)
			if tc.env != "" {
				t.Setenv(tc.env, "1")
			}
			if got := start(root, tc.source, tc.extra); got["systemMessage"] != nil {
				t.Errorf("said %q", got["systemMessage"])
			}
			if _, err := os.Stat(wt); err != nil {
				t.Errorf("removed: %v", err)
			}
		})
	}
	// ldd.clean_archived off: the main start removes nothing and says nothing.
	root, wt := archivedSessionCleanupHookRepo(t)
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	off := filepath.Join(t.TempDir(), "settings.toml")
	if err := os.WriteFile(off, []byte("schema = 1\n\n[ldd]\nclean_archived = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JHON_SETTINGS", off)
	if got := start(root, "startup", ""); got["systemMessage"] != nil {
		t.Errorf("off: said %q", got["systemMessage"])
	}
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("off: removed: %v", err)
	}
	t.Setenv("JHON_SETTINGS", filepath.Join(t.TempDir(), "none.toml"))
	if got := start(root, "startup", ""); got["systemMessage"] != strings.Join(archivedSessionCleanupLines(wt), "\n") {
		t.Errorf("the main start: %q", got["systemMessage"])
	}
	if _, err := os.Stat(wt); err == nil {
		t.Error("the worktree is still there")
	}
	if got := start(root, "startup", ""); got["systemMessage"] != nil {
		t.Errorf("a second start: %q", got["systemMessage"])
	}
}

func TestPisMainStartRemovesTheLeftovers(t *testing.T) {
	run := func(cwd string) (int, string) {
		var out bytes.Buffer
		code := ArchivedCleanup(nil, IO{strings.NewReader(`{"cwd":"` + cwd + `"}`), &out, &bytes.Buffer{}})
		return code, out.String()
	}
	for _, env := range []string{"JHON_PI_CHILD", "JHON_IN_SANDBOX"} {
		root, wt := archivedSessionCleanupHookRepo(t)
		t.Setenv(env, "1")
		if code, out := run(root); code != 0 || out != `{"lines":[]}` {
			t.Errorf("%s: %d %q", env, code, out)
		}
		if _, err := os.Stat(wt); err != nil {
			t.Errorf("%s: removed: %v", env, err)
		}
		t.Setenv(env, "")
	}
	root, wt := archivedSessionCleanupHookRepo(t)
	want := marshal(map[string]any{"lines": archivedSessionCleanupLines(wt)})
	if code, out := run(root); code != 0 || out != want {
		t.Errorf("%d %q\nwant %q", code, out, want)
	}
	if code, out := run(root); code != 0 || out != `{"lines":[]}` {
		t.Errorf("a second start: %d %q", code, out)
	}
}
