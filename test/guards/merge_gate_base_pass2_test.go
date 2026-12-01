// T318, second pass: the base still moved through lines the guard allowed
// (the adversarial round, /var/tmp/t318v). Each test pins a rule: a shallow
// fetch from anything but a judged remote (B1), a change of the default
// branch's upstream (B2), what decides where a fetch comes from (B3), the
// local default branch renamed or deleted where it is the base (B4), a
// short source written into a judged ref (B7), and the words of a remote's
// rename (it is not undone by a fetch).

package guards

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// B7: an explicit refspec that writes a judged ref names its source in
// full: a short one is resolved by the remote as rev-parse does, a tag of
// that name first.
func TestT318ShortSourceIntoTrackingRef(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	m.cases(t, "a short source", 2, [][2]string{
		{m.p, "git fetch origin main:refs/remotes/origin/main"},
		{m.p, "git fetch origin +main:refs/remotes/origin/main"},
		{m.p, "git fetch origin heads/main:refs/remotes/origin/main"},
		{m.p, "git fetch origin main:remotes/origin/main"},
	})
	m.cases(t, "the branch named in full, or no destination", 0, [][2]string{
		{m.p, "git fetch origin refs/heads/main:refs/remotes/origin/main"},
		{m.p, "git fetch origin +refs/heads/main:refs/remotes/origin/main"},
		{m.p, "git fetch origin main"},
		{m.p, "git fetch origin '+refs/heads/*:refs/remotes/origin/*'"},
	})
	r := m.bash(t, m.p, "git fetch origin main:refs/remotes/origin/main")
	if !strings.Contains(r.Stderr, "`refs/heads/main:refs/remotes/origin/main` names the branch") {
		t.Errorf("the refusal names the full source: %q", r.Stderr)
	}
}

// B1 (the guard): a fetch that makes the repository shallow(er) from
// anything but a judged remote by its name is refused; --deepen and
// --unshallow only add history.
func TestT318ShallowFetchForms(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.withTracking(t)
	evil := filepath.Join(m.scratch, "evil.git")
	m.cases(t, "shallow from another source", 2, [][2]string{
		{m.p, "git fetch --depth=1 other"},
		{m.p, "git fetch --depth 1 other main"},
		{m.p, "git fetch --depth=1 " + evil + " main"},
		{m.p, "git fetch --depth=1 . " + mgBranch},
		{m.p, "git pull --depth=1 other main"},
		{m.p, "git fetch --update-shallow --depth=1 other"},
		{m.p, "git fetch --update-shallow other"},
		{m.p, "git fetch --shallow-since=2020-01-01 other"},
		{m.p, "git fetch --shallow-exclude=main other"},
		{m.p, "git fetch --all --depth=1"},
		{m.p, "git fetch --multiple --depth=1 origin other"},
		{m.p, "git fetch --depth=1 $REMOTE"},
	})
	r := m.bash(t, m.p, "git fetch --depth=1 other")
	if !strings.Contains(r.Stderr, "is the owner's to run") {
		t.Errorf("the refusal names whose line it is: %q", r.Stderr)
	}
	m.cases(t, "free", 0, [][2]string{
		{m.p, "git fetch --depth=50 origin"},
		{m.p, "git fetch --depth=1"},
		{wtm, "git pull --depth=1"},
		{m.p, "git fetch --deepen=10 other"},
		{m.p, "git fetch --unshallow other"},
		{m.p, "git fetch --unshallow origin"},
		{m.p, "git fetch other"},
	})
}

// B2: the line that changes which ref the default branch's upstream is,
// which the merge gate trusts, is refused unless it sets what is set.
func TestT318UpstreamForms(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.withTracking(t)
	m.cases(t, "another upstream", 2, [][2]string{
		{m.p, "git branch --set-upstream-to=other/main main"},
		{m.p, "git branch --set-upstream-to other/main main"},
		{m.p, "git branch -u other/main main"},
		{wtm, "git branch -u other/main"},
		{m.p, "git branch --unset-upstream main"},
		{m.p, "git config branch.main.remote other"},
		{m.p, "git config branch.main.merge refs/heads/" + mgBranch},
		{m.p, "git config --unset branch.main.remote"},
		{m.p, "git config --remove-section branch.main"},
		{wtm, "git -c branch.main.remote=other pull"},
		{wtm, "git -c branch.main.remote=other merge --ff-only other/main"},
		{m.p, "git checkout -B main --track other/main"},
		{m.p, "git switch -C main -t other/main"},
		{m.p, "git branch -f --track main origin/old"},
		{m.p, "git push -u other main"},
		{m.p, "git push --set-upstream other main:main"},
		{m.p, "git branch -u $UP main"},
	})
	m.cases(t, "what is set, or another branch", 0, [][2]string{
		{m.p, "git branch --set-upstream-to=origin/main main"},
		{m.p, "git config branch.main.remote origin"},
		{m.p, "git config branch.main.merge refs/heads/main"},
		{m.p, "git config branch.main.pushRemote other"},
		{m.p, "git config branch." + mgBranch + ".remote other"},
		{m.p, "git branch -u other/main " + mgBranch},
		{m.p, "git push -u origin " + mgBranch},
		{m.p, "git config --get branch.main.remote"},
	})
	// The gate trusts the upstream only as origin/main itself: an
	// upstream configured (by the owner) to merge another branch opens
	// nothing.
	support.Git(t, m.p, "config", "branch.main.merge", "refs/heads/"+mgBranch)
	support.Git(t, m.p, "update-ref", "refs/remotes/origin/main", mgBranch)
	code(t, m.bash(t, wtm, "git merge --ff-only origin/main"), 2, "an upstream that merges another branch is not trusted")
}

// B3: the ssh program, which can serve any repository as origin, is
// refused on a line that fetches the judged remote and as a write of the
// configuration, with the way out that works: the owner sets it once,
// then a plain fetch is free. A proxy only carries the fetch to the
// remote's own URL (second look, B2): free in every form, as https_proxy
// and ALL_PROXY always were.
func TestT318SourceForms(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	m.cases(t, "another source", 2, [][2]string{
		{m.p, "GIT_SSH_COMMAND='ssh -i k' git fetch origin"},
		{m.p, "GIT_SSH=/bin/true git fetch"},
		{m.p, "export GIT_SSH_COMMAND=x; git fetch origin"},
		{m.p, "env GIT_SSH_COMMAND=x git pull origin main"},
		{m.p, "GIT_SSH_COMMAND=x git remote update"},
		{m.p, "git -c core.sshCommand=x fetch origin"},
		{m.p, "git config core.sshCommand x"},
	})
	r := m.bash(t, m.p, "git -c core.sshCommand=x fetch origin")
	equalStr(t, r.Stderr, "route-guard: `git -c core.sshCommand=x fetch origin` sets core.sshCommand, the program that serves an ssh remote: it can serve any repository as origin, "+
		"and origin's remote-tracking refs are what Jhon reads a change's base from. The owner sets it once, in their own terminal (`git config core.sshCommand '<command>'`) "+
		"or as a Host entry in their ssh config; after that a plain `git fetch origin` is free.\n", "the ssh refusal's way out")
	m.cases(t, "free", 0, [][2]string{
		{m.p, "GIT_PROXY_COMMAND=/bin/true git fetch origin"},
		{m.p, "git -c core.gitProxy=x fetch"},
		{m.p, "git -c http.proxy=http://proxy:3128 fetch origin"},
		{m.p, "git -c http.https://github.com/.proxy=http://proxy:3128 fetch origin"},
		{m.p, "git config core.gitProxy x"},
		{m.p, "git config remote.origin.proxy http://proxy:3128"},
		{m.p, "git config http.proxy http://proxy:3128"},
		{m.p, "ALL_PROXY=socks5://proxy:1080 git fetch origin"},
		{m.p, "GIT_SSH_COMMAND=x git fetch other"},
		{m.p, "GIT_ASKPASS=/bin/true git fetch origin"},
		{m.p, "git config --unset core.sshCommand"},
		{m.p, "git config --get core.sshCommand"},
		{m.p, "git -c core.sshCommand=x push origin " + mgBranch},
	})
}

// B4 (second look): one default name for another that does not exist yet
// (main to master) leaves the base where it was: risk reads the same
// before and after, and the line is free.
func TestT318DefaultRenamedToADefaultName(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	before := m.riskBase(t)
	if !m.runIfAllowed(t, m.p, "git branch -m main master") {
		t.Fatalf("`git branch -m main master` refused: %q", m.bash(t, m.p, "git branch -m main master").Stderr)
	}
	after := m.riskBase(t)
	equalStr(t, strings.Replace(after, "(base master)", "(base main)", 1), before, "the base, by its new name")
	// master now exists: renaming another branch onto it moves it, judged as before.
	code(t, m.bash(t, m.p, "git branch -M "+mgBranch+" master"), 2, "onto an existing default")
}

// B4: with no remote-tracking ref of the default branch, the local one is
// the base: renaming or deleting it is the owner's; with one, the base is
// read from it and the local name may go.
func TestT318DefaultRenamedOrDeleted(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.mainWorktree(t)
	m.cases(t, "the base", 2, [][2]string{
		{m.p, "git branch -m main old-main"},
		{m.p, "git branch -M main trunk"},
		{m.p, "git branch --move main trunk"},
		{wtm, "git branch -m old-main"},
		{m.p, "git branch -D main"},
		{m.p, "git branch -d main"},
		{m.p, "git branch --delete --force main"},
		{m.p, "git update-ref -d refs/heads/main"},
	})
	r := m.bash(t, m.p, "git branch -m main old-main")
	if !strings.Contains(r.Stderr, "Renaming or deleting it is the owner's to run.") {
		t.Errorf("the refusal says whose line it is: %q", r.Stderr)
	}
	m.cases(t, "another branch", 0, [][2]string{
		{m.p, "git branch -m " + mgBranch + " renamed"},
		{m.p, "git branch -c main copy"},
		{m.p, "git branch -D feature"},
	})
	t2 := newMG(t).tested(t)
	t2.withTracking(t)
	t2.cases(t, "with origin's refs", 0, [][2]string{
		{t2.p, "git branch -m main old-main"},
		{t2.p, "git branch -D main"},
	})
}

// The rename's way out is not a fetch: its own words.
func TestT318RemoteRenameWords(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	r := m.bash(t, m.p, "git remote rename origin upstream")
	code(t, r, 2, "the rename")
	equalStr(t, r.Stderr, "route-guard: `git remote rename origin upstream` renames origin, whose remote-tracking refs (origin/HEAD, the default branch's) are what Jhon reads a change's base from: "+
		"under another name, or gone, they are no longer read, and whatever is named origin next decides the base. Renaming or removing it is the owner's to run; "+
		"to reach the same repository by another name as well, add it: `git remote add <name> <url>`.\n", "the rename's words")
}
