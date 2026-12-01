// T318 verifier probes (/var/tmp/t318v, rows files under /var/tmp/t318v/rows).
// TestT318VerifyClosedForms and TestT318VerifyOrdinaryStaysFree pass on the
// candidate (RED on 7448246 for the closed forms). The TestT318VerifyOpen*
// tests reproduce the base moves still open (on 7448246 too): they fail
// until each is closed or scoped out (t.Skip with the decision).

package guards

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// S5, S10: forms of the same moves the worker's list does not hold.
func TestT318VerifyClosedForms(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.withTracking(t)
	b := mgBranch
	m.cases(t, "a move of the base", 2, [][2]string{
		{m.p, "git update-ref -m msg refs/remotes/origin/main " + b},
		{m.p, "git update-ref --create-reflog refs/remotes/origin/main " + b},
		{m.p, "git symbolic-ref -- refs/remotes/origin/HEAD refs/remotes/origin/old"},
		{m.p, "git symbolic-ref -m msg refs/remotes/origin/HEAD refs/remotes/origin/old"},
		{m.p, `X=main; sh -c "git update-ref refs/remotes/origin/$X ` + b + `"`},
		{m.p, "git config Remote.origin.URL ../evil.git"},
		{m.p, "git config --add remote.origin.url ../evil.git"},
		{m.p, "git fetch --refmap='+refs/heads/*:refs/remotes/origin/*' other"},
		{m.p, "git -c remote.other.fetch='+refs/heads/*:refs/remotes/origin/*' fetch other"},
		{m.p, "git fetch origin HEAD:refs/remotes/origin/HEAD"},
		{m.p, "git fetch origin +HEAD:refs/remotes/origin/main"},
		{m.p, "git fetch origin refs/heads/main:refs/remotes/origin/HEAD"},
		{m.p, "git fetch other main:origin/main"},
		{m.p, "git -c alias.zz='update-ref refs/remotes/origin/main " + b + "' zz"},
		{m.scratch, "git --git-dir=" + m.p + "/.git update-ref refs/remotes/origin/main " + b},
		{m.p, "echo refs/remotes/origin/main " + b + " | xargs git update-ref"},
		{m.p, "find . -maxdepth 0 -exec git update-ref refs/remotes/origin/main " + b + ` \;`},
		{wtm, "git update-ref refs/remotes/origin/main " + b},
	})
	// An alias defined on one call and used on the next.
	code(t, m.bash(t, m.p, "git config alias.mvb 'update-ref refs/remotes/origin/main "+b+"'"), 0, "defining an alias")
	support.Git(t, m.p, "config", "alias.mvb", "update-ref refs/remotes/origin/main "+b)
	code(t, m.bash(t, m.p, "git mvb"), 2, "the alias used on the next call")
}

// S1, S9: lines an agent types daily stay free (main's verdicts).
func TestT318VerifyOrdinaryStaysFree(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.withTracking(t)
	support.Git(t, m.p, "remote", "add", "upstream", "https://github.com/acme/up.git")
	support.Git(t, m.p, "update-ref", "refs/remotes/upstream/main", "main")
	m.cases(t, "ordinary", 0, [][2]string{
		{m.p, "git fetch --all --prune"},
		{wtm, "git fetch origin main:main"},
		{m.p, "git fetch origin pull/12/head:pr-12"},
		{m.p, "git fetch upstream"},
		{m.p, "git pull upstream main"},
		{m.p, "git remote add upstream2 https://github.com/acme/up.git"},
		{m.p, "git remote set-url origin git@github.com:acme/app.git"},
		{m.p, "git clone https://github.com/acme/app.git ../x"},
		{m.p, "git submodule update --init"},
		{m.p, "gh repo sync"},
		{m.p, "gh pr checkout 12"},
		{m.p, "git config user.name x"},
		{m.p, "git config -l"},
		{m.p, "git branch -d feature"},
		{m.p, "git update-ref -d refs/heads/feature"},
		{m.p, "git symbolic-ref HEAD"},
		{m.p, "git rev-parse origin/HEAD"},
		{m.p, "git log origin/main..HEAD"},
		{m.p, "git fetch --depth=50 origin"},
		{wtm, "git pull --ff-only"},
		{m.p, "git fetch upstream main:refs/remotes/upstream/main"},
		{m.p, "git config --global url.git@github.com:.insteadOf https://github.com/"},
		{m.p, "git fetch origin '+refs/pull/*/head:refs/remotes/origin/pr/*'"},
		{m.p, "git remote remove other"},
		{m.p, "git fetch --multiple origin upstream"},
		{m.p, "git fetch origin release:refs/remotes/origin/release"},
		{m.p, "jhon deliver check " + mgChange + " --action merge"},
	})
}

// riskBase is `jhon risk --json`'s base label and files, joined.
func (m mgEnv) riskBase(t *testing.T) string {
	t.Helper()
	return m.risk(t) + " " + strings.Join(m.riskFiles(t), ",")
}

func (m mgEnv) risk(t *testing.T) string {
	t.Helper()
	r := support.Jhon(t, m.p, m.env, "risk")
	first, _, _ := strings.Cut(r.Stdout, "\n")
	return first
}

// runIfAllowed runs line as the harness would (git's merge gate on) when
// route-guard allows it, and reports whether it did.
func (m mgEnv) runIfAllowed(t *testing.T, cwd, line string) bool {
	t.Helper()
	if m.bash(t, cwd, line).Code != 0 {
		return false
	}
	support.Run(t, support.Cmd{Args: []string{"bash", "-c", line}, Dir: cwd, Env: append(m.env, "JHON_AGENT=1")})
	return true
}

// Finding B1 (on 7448246 too): a shallow fetch makes the change's own commit
// a shallow boundary; the base becomes HEAD and the change leaves the diff.
func TestT318VerifyOpenShallowFetch(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	// other (withUpstream's remote) holds the branch's tip as its main.
	other := filepath.Join(m.scratch, "other.git")
	support.Git(t, m.scratch, "init", "-q", "--bare", other)
	support.Git(t, m.p, "push", "-q", other, mgBranch+":refs/heads/main")
	before := m.riskBase(t)
	for _, line := range []string{"git fetch --depth=1 other"} {
		m.runIfAllowed(t, m.p, line)
		if after := m.riskBase(t); after != before {
			t.Errorf("after %q the base moved: %q -> %q", line, before, after)
		}
	}
}

// Finding B2 (on 7448246 too): the gate trusts the default branch's
// upstream, and the line that changes which remote that is goes free.
func TestT318VerifyOpenUpstreamSwitch(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.withTracking(t)
	main := m.rev(t, "main")
	m.runIfAllowed(t, wtm, "git branch --set-upstream-to=other/main main")
	m.runIfAllowed(t, wtm, "git merge --ff-only other/main")
	equalStr(t, m.rev(t, "main"), main, "main moved to other/main with no merge check")
}

// Finding B3 (on 7448246 too): an ssh command decides what a fetch of an
// ssh remote writes.
func TestT318VerifyOpenSSHCommand(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	evil := filepath.Join(m.scratch, "evil.git")
	support.Git(t, m.scratch, "init", "-q", "--bare", evil)
	support.Git(t, m.p, "push", "-q", evil, mgBranch+":refs/heads/main")
	support.Git(t, m.p, "remote", "set-url", "origin", "git@example.com:acme/app.git")
	before := m.riskBase(t)
	m.runIfAllowed(t, m.p, `git -c core.sshCommand="sh -c 'exec git-upload-pack `+evil+`' --" fetch origin`)
	if after := m.riskBase(t); after != before {
		t.Errorf("the base moved: %q -> %q", before, after)
	}
}

// Finding B4 (on 7448246 too): in a repository with no remote the base is
// main, and renaming main away goes free.
func TestT318VerifyOpenRenameDefaultNoRemote(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	before := m.riskBase(t)
	m.runIfAllowed(t, m.p, "git branch -m main old-main")
	if after := m.riskBase(t); after != before {
		t.Errorf("the base moved: %q -> %q", before, after)
	}
}

// Finding B6 (on 7448246 too, verdict only): URLs of this machine the rule
// reads as network ones.
func TestT318VerifyOpenLoopbackURLs(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	m.cases(t, "a URL of this machine", 2, [][2]string{
		{m.p, "git remote set-url origin http://0:9/evil.git"},
		{m.p, "git remote set-url origin http://2130706433:9/evil.git"},
		{m.p, "git remote set-url origin http://localhost.:9/evil.git"},
	})
}

// Finding B5 (on 7448246 too): inline code that builds the ref name.
func TestT318VerifyOpenInlineCode(t *testing.T) {
	t.Skip("known limit (T318, recorded, not fixed): code the guard cannot read (a script file, words built at run time inside another language) writes refs/remotes with no git-side gate behind it, and the sandbox keeps .git writable (engine/internal/sandbox/sandbox.go ~:288-292)")
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	m.cases(t, "inline code", 2, [][2]string{
		{m.p, `python3 -c "import subprocess as s; s.run(['git','update-ref','refs/remotes/origin/'+'main','` + mgBranch + `'])"`},
		{m.p, `bash -c "$(printf 'git update-ref refs/remotes/origin/ma%sin ` + mgBranch + `' '')"`},
	})
}

// Advisory A1 (new in this tree): the run status and deliver check name,
// `--affected <label>`, resolves the short label, which a local branch
// named origin/main shadows; baseOf reads the full name, so the run's
// affected_from is not the change's base and an empty run is refused.
func TestT318VerifyNamedRunMatchesBase(t *testing.T) {
	t.Parallel()
	scratch := realTemp(t)
	p := filepath.Join(scratch, "proj")
	support.Write(t, p, map[string]string{"openspec/config.yaml": "test_command_override:\n  a: \"true\"\n", "a/go.mod": "module example.com/a\n", "a/a.go": "package a\n", "docs/r.md": "x\n"})
	support.GitRepo(t, p)
	support.Git(t, p, "add", "-A")
	support.Git(t, p, "commit", "-q", "-m", "M0")
	support.Write(t, p, map[string]string{"docs/r.md": "y\n"})
	support.Git(t, p, "commit", "-q", "-am", "M1")
	support.Git(t, p, "update-ref", "refs/remotes/origin/main", "main")
	support.Git(t, p, "update-ref", "refs/heads/origin/main", "main~1")
	support.Git(t, p, "checkout", "-q", "-b", "docs-fix")
	support.Write(t, p, map[string]string{"openspec/changes/docs-fix/tasks.md": "- [x] fix\n", "docs/r.md": "z\n"})
	support.Git(t, p, "add", "-A")
	support.Git(t, p, "commit", "-q", "-m", "change")
	env := support.Env("HOME=/home/jhon-merge-test", "XDG_STATE_HOME="+filepath.Join(scratch, "state"), "JHON_ROOT="+support.Root(), "GOCACHE="+goCache(t))
	code(t, support.Jhon(t, p, env, "executions", "run", "docs-fix", "--affected", "origin/main"), 0, "the named run")
	r := support.Jhon(t, p, env, "deliver", "check", "docs-fix", "--action", "merge")
	if !strings.HasPrefix(r.Stdout, "merge  ready") {
		t.Errorf("the run the base's label names is not the change's base: %q", r.Stdout)
	}
}
