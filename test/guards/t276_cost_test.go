//go:build unix

package guards

// T276: the cost of a guarded call, counted in the processes it starts.
// safety-guard listed the project's worktrees (`git worktree list`, and the
// `git config --get-regexp` of the filter drivers before it) on every Bash
// line; it lists them now only for a write or a removal no other area of
// the working set holds, and a linked worktree is the project's own as
// before. pi's edit or write asks pre-tool whether its file has a
// formatter, so its result starts no format-edit when it has none.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// gitLogged is an environment whose git logs each run's arguments, one line
// each, to the file it returns, before it runs the real git.
func gitLogged(t *testing.T, env []string) ([]string, string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	dir := realTemp(t)
	log := filepath.Join(dir, "git.log")
	support.Write(t, dir, map[string]string{"bin/git": "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + log + "'\nexec '" + real + "' \"$@\"\n"})
	if err := os.Chmod(filepath.Join(dir, "bin", "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := []string{"PATH=" + filepath.Join(dir, "bin") + string(os.PathListSeparator) + os.Getenv("PATH")}
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	return out, log
}

// gitRuns are the git runs logged since the last call, and the log emptied.
func gitRuns(t *testing.T, log string) []string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	_ = os.Remove(log)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func listsWorktrees(runs []string) bool {
	return strings.Contains(strings.Join(runs, "\n"), "worktree list")
}

// readsFilters is whether runs read the filter drivers' names
// (`git config --name-only -z --get-regexp ^filter…`), which jhon's git
// reads before a command that may run one, `git worktree list` among them.
func readsFilters(runs []string) bool {
	return strings.Contains(strings.Join(runs, "\n"), "--get-regexp ^filter")
}

func TestT276SafetyGuardListsWorktreesOnlyForAWriteThatNeedsThem(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	// Outside /tmp, which is scratch: a removal there needs no worktree.
	base := varTemp(t, "jhon-t276-")
	repo := support.GitRepo(t, mkdir(t, filepath.Join(base, "repo")))
	// A worktree outside <repo>-worktrees: only `git worktree list` knows it.
	wt := filepath.Join(base, "elsewhere", "feature")
	support.Git(t, repo, "worktree", "add", "-q", wt, "-b", "feature")
	mkdir(t, filepath.Join(wt, "build"))
	stranger := mkdir(t, filepath.Join(base, "stranger"))
	env, log := gitLogged(t, append(s.env, sandboxOff(t, s.scratch)))
	run := func(command string) support.Result {
		t.Helper()
		_ = os.Remove(log)
		return hook(t, env, "safety-guard", []string{"--agent", "worker"},
			map[string]any{"tool_name": "Bash", "tool_input": cmd(command), "cwd": repo, "session_id": "s", "permission_mode": "bypassPermissions", "agent_type": "worker"})
	}
	pi := func(command string) support.Result {
		t.Helper()
		_ = os.Remove(log)
		return hook(t, env, "pre-tool", []string{"--agent", "*", "safety-guard", "vcs-guard", ".git", "framework-guard", "/opt/jhon-framework-under-test", "secrets-guard", "route-guard"},
			map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": cmd(command), "cwd": repo, "permission_mode": "default"})
	}
	// Lines that write nothing outside the project: no worktree list, no
	// filter drivers' names read for it; allowed as before (route-guard's
	// note to set LDD up on a write is no decision).
	for _, command := range []string{"ls -la src | head -20", "git status --short", "go test ./... 2>&1 | tail", "echo x > notes.txt", "rm -rf build"} {
		for _, name := range []string{"safety-guard", "pre-tool"} {
			var r support.Result
			if name == "safety-guard" {
				r = run(command)
			} else {
				r = pi(command)
			}
			code(t, r, 0, name+" "+command)
			noDecision(t, r.Stdout, name+" "+command)
			if r.Stderr != "" {
				t.Errorf("%s %q: stderr %q; want none", name, command, r.Stderr)
			}
			if runs := gitRuns(t, log); listsWorktrees(runs) || readsFilters(runs) {
				t.Errorf("%s %q started git %q; a line that writes nothing outside the project lists no worktree and reads no filter driver", name, command, runs)
			}
		}
	}
	// Removal in a linked worktree: the project's own, as before; the
	// worktrees are listed for it.
	r := run("rm -rf " + filepath.Join(wt, "build"))
	code(t, r, 0, "removal inside a linked worktree")
	if runs := gitRuns(t, log); !listsWorktrees(runs) {
		t.Errorf("removal inside a linked worktree: git %q; the worktrees are listed to judge it", runs)
	}
	// Removal elsewhere: refused, as before.
	r = run("rm -rf " + stranger)
	code(t, r, 2, "removal outside the project")
	matches(t, r.Stderr, "safety-guard: refused: rm -r "+regexp.QuoteMeta(stranger)+": it is outside the project", "removal outside the project")
}

// pi's edit or write that asks (jhon_formatter_query) is told when no
// formatter could ever take its file: its extension is one no formatter
// takes (discover.MayFormat). A file a formatter could take is not, even
// where its project states none yet, as a sibling call of the same message
// may write the go.mod or install the prettier (E2); without the question
// the answer is as before.
func TestT276PreToolTellsPiWhichEditsHaveNoFormatter(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	gomod := mkdir(t, filepath.Join(s.scratch, "gomod"))
	support.GitInit(t, gomod)
	support.Write(t, gomod, map[string]string{"go.mod": "module example.com/x\n", "a.go": "package x\n"})
	// Under LDD, so route-guard says nothing of a code edit.
	for _, p := range []string{s.p, gomod} {
		support.Write(t, p, map[string]string{"ldd/config.yaml": "context: test\n"})
	}
	env := append(s.env, sandboxOff(t, s.scratch))
	call := func(cwd, tool, file string, ask bool) support.Result {
		t.Helper()
		p := map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": map[string]any{"file_path": file, "content": "package x\n"}, "cwd": cwd, "permission_mode": "default"}
		if ask {
			p["jhon_formatter_query"] = true
		}
		return hook(t, env, "pre-tool", []string{"--agent", "*", "safety-guard", "vcs-guard", ".git", "framework-guard", "/opt/jhon-framework-under-test", "secrets-guard", "route-guard"}, p)
	}
	none := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","jhonFormatter":"none"}}`
	for _, c := range []struct {
		cwd, tool, file string
		want            string
	}{
		{s.p, "Write", "README.md", none},                               // relative, a document: no formatter takes .md
		{s.p, "Write", filepath.Join(s.p, "notes", "plan.txt"), none},   // nor .txt
		{s.p, "Write", filepath.Join(s.p, "src", "package.json"), none}, // nor .json, a project marker included
		{s.p, "Edit", filepath.Join(s.p, "src", "a.go"), ""},            // .go with no go.mod yet: a sibling call may write one (E2)
		{s.p, "Write", filepath.Join(s.p, "web", "a.ts"), ""},           // .ts with no prettier yet: a sibling may install it
		{gomod, "Edit", filepath.Join(gomod, "a.go"), ""},               // gofmt formats it: no answer, as before
		{gomod, "Write", filepath.Join(gomod, "b", "c.go"), ""},         // a new folder of the module
	} {
		r := call(c.cwd, c.tool, c.file, true)
		code(t, r, 0, c.tool+" "+c.file)
		if strings.TrimSpace(r.Stdout) != c.want || r.Stderr != "" {
			t.Errorf("%s %s asked: stdout %q, stderr %q; want %q", c.tool, c.file, r.Stdout, r.Stderr, c.want)
		}
		// Not asked (Claude Code, or a shell before T276): the answer as before.
		if r := call(c.cwd, c.tool, c.file, false); r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
			t.Errorf("%s %s not asked: exit %d, stdout %q, stderr %q; want 0 and nothing", c.tool, c.file, r.Code, r.Stdout, r.Stderr)
		}
	}
	// A refusal stays a refusal, with nothing added.
	r := call(s.p, "Write", filepath.Join(s.p, ".git", "config"), true)
	code(t, r, 2, "a write into .git")
	if r.Stdout != "" {
		t.Errorf("a refused write: stdout %q; want nothing", r.Stdout)
	}
}
