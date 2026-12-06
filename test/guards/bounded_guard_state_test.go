package guards

// L149 A1: a sandboxed command links ~/.cache/jhon/context-notice/<session>
// (the cache is writable from the sandbox) to a file of the owner's; the
// Stop hook, outside the sandbox, wrote its band through the link and
// replaced the file. Here the owner's file is a scratch home's .bashrc.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestTheContextNoticeNeverWritesThroughAPlantedLink(t *testing.T) {
	t.Parallel()
	home := realTemp(t)
	bashrc := filepath.Join(home, ".bashrc")
	support.Write(t, home, map[string]string{".bashrc": "# owner\n"})
	cache := filepath.Join(home, ".cache")
	band := filepath.Join(cache, "jhon", "context-notice", "s1")
	mkdir(t, filepath.Dir(band))
	symlink(t, bashrc, band)
	transcript := filepath.Join(home, "t.jsonl")
	support.Write(t, home, map[string]string{"t.jsonl": js(t, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "usage": map[string]any{
		"input_tokens": 10, "cache_creation_input_tokens": 1000, "cache_read_input_tokens": 300_000, "output_tokens": 50}}}) + "\n"})
	env := support.Env("HOME="+home, "XDG_CACHE_HOME="+cache, "XDG_STATE_HOME="+filepath.Join(home, ".local", "state"))
	r := hook(t, env, "context-notice", nil, map[string]any{"hook_event_name": "Stop", "session_id": "s1", "transcript_path": transcript})
	if r.Code != 0 || !strings.Contains(r.Stdout, "K tokens") {
		t.Errorf("the notice: exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if b, err := os.ReadFile(bashrc); err != nil || string(b) != "# owner\n" {
		t.Errorf("the owner's .bashrc became %q (%v)", b, err)
	}
}

// leftIn are the processes still running whose command line names dir: a
// git Jhon started there and did not end.
func leftIn(dir string) []string {
	var out []string
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if e.Name()[0] < '0' || e.Name()[0] > '9' {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err == nil && strings.Contains(string(b), dir) {
			out = append(out, e.Name()+": "+strings.ReplaceAll(string(b), "\x00", " "))
		}
	}
	return out
}

// L149 B1, in a hook: git waits on a FIFO planted as .git/HEAD (the sandbox
// lets a command write .git). The guards' git reads are stopped at their
// deadline with their process group, and the run is refused at once, saying
// which git stalled and what the owner runs (with pi's hint for a PR, A3),
// instead of waiting for the watchdog; no git is left running.
func TestAStalledGitReadRefusesTheCallAndLeavesNoGit(t *testing.T) {
	t.Parallel()
	home, proj := realTemp(t), realTemp(t)
	support.GitRepo(t, proj)
	support.Git(t, proj, "commit", "-q", "--allow-empty", "-m", "x")
	if err := os.Rename(filepath.Join(proj, ".git", "HEAD"), filepath.Join(home, "HEAD.real")); err != nil {
		t.Fatal(err)
	}
	fifo(t, filepath.Join(proj, ".git", "HEAD"))
	env := append(gatingDeadlineEnv(t, home), "JHON_HOOK_DEADLINE_MS=20000", "JHON_GIT_READ_MS=300")
	r, _, hung := gatingDeadlineRunWithin(t, 40*time.Second, env, bashPayload(t, proj, "ls", nil), "pre-tool", "--agent", "*", "safety-guard", "secrets-guard", "route-guard")
	if hung || r.Code != 2 {
		t.Fatalf("hung %v, exit %d, stderr %q; want a refusal", hung, r.Code, r.Stderr)
	}
	for _, want := range []string{"could not read the repository: git ", "(in " + proj + ") did not answer in 300ms", "the call is refused", "`jhon doctor` (and `jhon deliver check <change>` for a PR)"} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr %q lacks %q", r.Stderr, want)
		}
	}
	if left := leftIn(proj); len(left) > 0 {
		t.Errorf("processes left running: %v", left)
	}
	// Past the watchdog's deadline first, the refusal names the git still
	// running, which it ends.
	env = append(gatingDeadlineEnv(t, home), "JHON_HOOK_DEADLINE_MS=1500")
	r, _, hung = gatingDeadlineRunWithin(t, 40*time.Second, env, bashPayload(t, proj, "ls", nil), "pre-tool", "--agent", "*", "safety-guard")
	if hung || r.Code != 2 || !strings.Contains(r.Stderr, "did not answer in 1.5s (git ") || !strings.Contains(r.Stderr, proj+" ") || !strings.Contains(r.Stderr, " was still running); the call is refused") {
		t.Errorf("hung %v, exit %d, stderr %q; want the watchdog's refusal naming the git still running", hung, r.Code, r.Stderr)
	}
	if left := leftIn(proj); len(left) > 0 {
		t.Errorf("processes left running after the watchdog: %v", left)
	}
}
