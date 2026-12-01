//go:build !windows

package ldd

// T318 under T317's rule (odd/tasks/phase2-guards.md): every refusal,
// ask and note the base's guard builds, and the shallow no-base reason
// risk, status and deliver check give, interpolates values an agent's line
// or a repository's configuration chooses (a remote's name, a URL, a
// branch, a ref, a refspec, a config key and value, the ssh command). Each
// shows in words with its controls escaped (typed.Shown), and a line to
// type quotes it as a word (typed.Word) or, when it cannot be typed
// safely, gives no line and names it in words (typed.Untypable).

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t318Gated is a repository under LDD on a feature branch, main at its
// base, origin's remote-tracking refs at main and origin/HEAD at
// origin/main.
func t318Gated(t *testing.T) string {
	t.Helper()
	root := filepath.Join(temp(t), "p")
	support.Write(t, root, map[string]string{
		"openspec/config.yaml": "test_command_override:\n  a: \"true\"\n",
		"a/go.mod":             "module example.com/a\n",
		"a/a.go":               "package a\n",
	})
	support.GitInit(t, root)
	commit(t, root, "base")
	support.Git(t, root, "branch", "-M", "main")
	support.Git(t, root, "remote", "add", "origin", "https://github.com/acme/app.git")
	support.Git(t, root, "update-ref", "refs/remotes/origin/main", "main")
	support.Git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "- [ ] 1.1 a\n", "a/a.go": "package a\n\nconst X = 1\n"})
	commit(t, root, "change")
	return root
}

// TestT318TheBaseGuardsWordsHoldNoRawControl holds route-guard's refusals
// of the base's moves, with t317H in what the line or the configuration
// names, to t317Clean, and wants each refused.
func TestT318TheBaseGuardsWordsHoldNoRawControl(t *testing.T) {
	t.Parallel()
	root := t318Gated(t)
	// A remote the configuration names as main's upstream (a judged one),
	// and a default branch whose name holds what a ref can (t317Ref).
	support.Git(t, root, "config", "branch.main.remote", t317H)
	support.Git(t, root, "update-ref", "refs/remotes/origin/"+t317Ref, "main")
	env := support.Env("JHON_SANDBOX=off", "HOME="+temp(t))
	q := t317Quote(t317H)
	for _, c := range []struct{ label, command string }{
		{"a write to the tracking ref", "git update-ref refs/remotes/origin/main " + q},
		{"a remote renamed", "git remote rename " + q + " other"},
		{"a remote removed", "git remote remove " + q},
		{"a set-url to a local path", "git remote set-url origin " + t317Quote("/tmp/r"+t317H)},
		{"a set-url --delete", "git remote set-url --delete " + q + " x"},
		{"a shallow fetch from another remote", "git fetch --depth=1 " + t317Quote("r"+t317H)},
		{"GIT_SSH_COMMAND on a fetch", "GIT_SSH_COMMAND=" + q + " git fetch origin"},
		{"core.sshCommand written", "git config core.sshCommand " + q},
		{"branch.main.remote changed", "git config branch.main.remote " + t317Quote("o"+t317H)},
		{"main's upstream set", "git branch --set-upstream-to=" + q + " main"},
		{"a fetch refspec from another source", "git fetch origin " + t317Quote("s"+t317H) + ":refs/remotes/origin/main"},
		{"a URL rewritten", "git config " + t317Quote("url./tmp/u"+t317H+".insteadOf") + " https://github.com/"},
		{"a section changed", "git config --remove-section " + t317Quote("remote."+t317H)},
		{"set-head to a branch", "git remote set-head origin " + q},
	} {
		payload := map[string]any{"tool_name": "Bash", "cwd": root, "permission_mode": "default", "tool_input": map[string]any{"command": c.command}}
		r := support.Hook(t, env, "route-guard", payload)
		if r.Code != 2 {
			t.Errorf("%s: exit %d, want 2: %q", c.label, r.Code, r.Stderr)
		}
		t317Clean(t, c.label, r, true)
	}
	// origin/HEAD pointed at a branch whose name holds t317Ref, deleted:
	// the subject names it.
	support.Git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+t317Ref)
	payload := map[string]any{"tool_name": "Bash", "cwd": root, "permission_mode": "default", "tool_input": map[string]any{"command": "git update-ref -d refs/remotes/origin/" + t317Ref}}
	r := support.Hook(t, env, "route-guard", payload)
	if r.Code != 2 {
		t.Errorf("a default named with t317Ref deleted: exit %d: %q", r.Code, r.Stderr)
	}
	t317Clean(t, "a default named with t317Ref deleted", r, true)
	// A fetch mapping the configuration holds, from a branch named with t317H.
	support.Git(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	support.Git(t, root, "config", "--add", "remote.origin.fetch", "+refs/heads/"+t317H+":refs/remotes/origin/main")
	payload["tool_input"] = map[string]any{"command": "git fetch origin"}
	r = support.Hook(t, env, "route-guard", payload)
	if r.Code != 2 {
		t.Errorf("a configured mapping: exit %d: %q", r.Code, r.Stderr)
	}
	t317Clean(t, "a configured mapping", r, true)
}

// t318Shallow is a shallow clone, on a feature branch, of a repository
// whose main and feature share their base, with origin's refs gone and
// main's upstream remote named remote: its base cannot be named, and the
// fix names that remote. It returns the clone and the change's name.
func t318Shallow(t *testing.T, remote string) (string, string) {
	t.Helper()
	src := t318Gated(t)
	scratch := temp(t)
	bare := filepath.Join(scratch, "origin.git")
	support.Git(t, scratch, "clone", "-q", "--bare", src, bare)
	support.Git(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
	clone := filepath.Join(scratch, "ci")
	support.Git(t, scratch, "-c", "protocol.file.allow=always", "clone", "-q", "--depth=1", "--no-single-branch", "file://"+bare, clone)
	support.Git(t, clone, "checkout", "-q", "main")
	support.Git(t, clone, "checkout", "-q", "feat")
	support.Git(t, clone, "update-ref", "--no-deref", "-d", "refs/remotes/origin/HEAD")
	for _, r := range []string{"main", "feat"} {
		support.Git(t, clone, "update-ref", "-d", "refs/remotes/origin/"+r)
	}
	support.Git(t, clone, "config", "branch.main.remote", remote)
	return clone, "c1"
}

// TestT318TheShallowReasonHoldsNoRawControl: risk, status and deliver
// check in the shallow no-base state, main's remote named with t317H, give
// no raw control and no line to type for it (the remote named in words).
func TestT318TheShallowReasonHoldsNoRawControl(t *testing.T) {
	t.Parallel()
	clone, change := t318Shallow(t, t317H)
	env := support.Env("JHON_EXECUTIONS_REPORT=", "HOME="+temp(t))
	for _, c := range []struct {
		label  string
		args   []string
		asJSON bool
	}{
		{"risk", []string{"risk"}, false},
		{"risk --json", []string{"risk", "--json"}, true},
		{"status", []string{"status", change}, false},
		{"status --json", []string{"status", change, "--json"}, true},
		{"deliver check", []string{"deliver", "check", change}, false},
		{"deliver check --action merge", []string{"deliver", "check", change, "--action", "merge"}, false},
		{"executions run --affected --dry-run", []string{"executions", "run", change, "--affected", "--dry-run"}, false},
	} {
		r := support.Jhon(t, clone, env, c.args...)
		if !strings.Contains(r.Stdout+r.Stderr, "the change's base cannot be named") {
			t.Errorf("%s: the reason is not given: %q %q", c.label, r.Stdout, r.Stderr)
		}
		if strings.Contains(r.Stdout+r.Stderr, "git fetch --unshallow") {
			t.Errorf("%s: a line to type names a remote that cannot be typed safely: %q %q", c.label, r.Stdout, r.Stderr)
		}
		t317Clean(t, c.label, r, c.asJSON)
	}
}

// TestT318TheUnshallowLineRunsWhenPasted: with main's remote named with a
// space and a quote (a folder holding the repository, as git reads a
// remote that is not configured), the line risk names runs when pasted in
// each shell installed, and unshallows the clone.
func TestT318TheUnshallowLineRunsWhenPasted(t *testing.T) {
	t.Parallel()
	const remote = "o p'q"
	unshallow := regexp.MustCompile("`(git fetch --unshallow [^`]*)`")
	for _, shell := range []string{"sh", "bash", "zsh", "fish"} {
		if _, err := exec.LookPath(shell); err != nil {
			t.Logf("%s is not installed: skipped", shell)
			continue
		}
		clone, change := t318Shallow(t, remote)
		support.Git(t, filepath.Dir(clone), "clone", "-q", "--bare", filepath.Join(filepath.Dir(clone), "origin.git"), filepath.Join(clone, remote))
		env := support.Env("HOME=" + temp(t))
		r := support.Jhon(t, clone, env, "risk")
		m := unshallow.FindStringSubmatch(r.Stdout)
		if m == nil {
			t.Fatalf("%s: risk names no unshallow line: %q", shell, r.Stdout)
		}
		if want := "git fetch --unshallow 'o p'\"'\"'q'"; m[1] != want {
			t.Errorf("%s: the line %q, want %q", shell, m[1], want)
		}
		s := support.Jhon(t, clone, env, "status", change)
		if !strings.Contains(s.Stdout, "\ncommand     "+m[1]+"\n") {
			t.Errorf("%s: status's command: %q", shell, s.Stdout)
		}
		p := support.Run(t, support.Cmd{Args: []string{shell, "-c", m[1]}, Dir: clone, Env: support.Env("HOME=" + temp(t))})
		if p.Code != 0 {
			t.Errorf("%s: the pasted line failed: exit %d: %q", shell, p.Code, p.Stderr)
		}
		if got := strings.TrimSpace(support.Git(t, clone, "rev-parse", "--is-shallow-repository")); got != "false" {
			t.Errorf("%s: still shallow after the pasted line", shell)
		}
		if _, err := os.Stat(filepath.Join(clone, remote, "HEAD")); err != nil {
			t.Errorf("%s: the remote folder: %v", shell, err)
		}
	}
}
