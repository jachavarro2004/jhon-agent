package guards

// T305's verifier (S11, odd/tasks/phase2-guards.md T301/T305): a command in
// the sandbox's work profile may write the project's .git/config
// (engine/internal/sandbox/gitenv.go) and a FIFO in a folder it can write
// outside the project (/tmp, /dev/shm). The refusal tells the owner the
// command that lists the FIFOs where Jhon or git reads; typed, it must list
// the one that holds the hook, wherever git reads it from.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t305vRefusedThenFound runs pre-tool as pi does from proj, wants the
// watchdog's refusal, then runs the find command it names and wants planted
// in its output.
func t305vRefusedThenFound(t *testing.T, home, proj, planted string) {
	t.Helper()
	r, _, hung, _ := t301RunWithin(t, t301Outer, t301Env(t, home), bashPayload(t, proj, "git status", nil),
		"pre-tool", "--agent", "*", "safety-guard", "vcs-guard", ".git", "secrets-guard", "route-guard")
	if hung || r.Code != 2 || r.Stdout != "" || !strings.Contains(r.Stderr, "did not answer in 1.5s; the call is refused") {
		t.Fatalf("pre-tool: hung %v, exit %d, stdout %q, stderr %q; want the watchdog's refusal", hung, r.Code, r.Stdout, r.Stderr)
	}
	command := findOf(t, r.Stderr)
	found := support.Run(t, support.Cmd{Args: []string{"sh", "-c", command}, Dir: home, Env: support.Env()})
	if !strings.Contains(found.Stdout, planted+"\n") {
		t.Errorf("the refusal's command %q: exit %d, stdout %q, stderr %q; want it to list the FIFO %s that holds the hook", command, found.Code, found.Stdout, found.Stderr, planted)
	}
}

// [include] path = <a FIFO outside the project> in the repository's config.
func TestT305VTheRefusalsFindListsAFIFOTheGitConfigIncludes(t *testing.T) {
	t.Parallel()
	home, proj, elsewhere := realTemp(t), realTemp(t), realTemp(t)
	support.GitRepo(t, proj)
	planted := filepath.Join(elsewhere, "inc")
	fifo(t, planted)
	cfg := filepath.Join(proj, ".git", "config")
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, append(b, []byte("[include]\n\tpath = "+planted+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	t305vRefusedThenFound(t, home, proj, planted)
}

// A `.git` file naming a worktree's admin folder whose commondir names a
// common git folder outside both, whose config is a FIFO.
func TestT305VTheRefusalsFindListsAFIFOInTheCommonGitFolder(t *testing.T) {
	t.Parallel()
	home, proj, elsewhere := realTemp(t), realTemp(t), realTemp(t)
	admin := filepath.Join(elsewhere, "adm", "wt")
	common := filepath.Join(elsewhere, "common")
	support.Write(t, proj, map[string]string{".git": "gitdir: " + admin + "\n"})
	support.Write(t, admin, map[string]string{"HEAD": "ref: refs/heads/main\n", "commondir": common + "\n", "gitdir": filepath.Join(proj, ".git") + "\n"})
	mkdir(t, filepath.Join(common, "refs"))
	mkdir(t, filepath.Join(common, "objects"))
	planted := filepath.Join(common, "config")
	fifo(t, planted)
	t305vRefusedThenFound(t, home, proj, planted)
}
