// T318: the base Jhon diffs a change against (ldd's baseOf: the merge base
// with origin/HEAD, origin/main, origin/master, main, master) is read from
// the default branch's remote-tracking refs. A line that writes or deletes
// one of them, refs/remotes/<remote>/<default> or refs/remotes/<remote>/HEAD
// of the remote the base and the gate read (origin, and the default
// branch's own remote), or changes where that remote fetches from, moves the
// base as a move of the default branch does: the merge gate judges it as it
// judges that move. The ordinary ways the ref moves, a fetch, a pull or
// `git remote update` from the remote's own URL with its own default
// mapping, and `git remote set-head <remote> --auto`, stay free.

package guards

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// withTracking gives m withUpstream's remotes (origin/main one commit ahead
// of main, main's upstream; other/main at the branch's tip), origin/HEAD
// pointing at origin/main, and origin/old at main; it returns a worktree on
// main.
func (m mgEnv) withTracking(t *testing.T) string {
	t.Helper()
	wtm := m.withUpstream(t)
	support.Git(t, m.p, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	support.Git(t, m.p, "update-ref", "refs/remotes/origin/old", "main")
	return wtm
}

// trackingMoves are the lines that move the base, each with the directory
// it runs from: every one moves origin/main or origin/HEAD, or decides where
// they come from, to something the remote did not say.
func trackingMoves(m mgEnv, wtm string) [][2]string {
	b := mgBranch
	evil := filepath.Join(m.scratch, "evil.git")
	origin := filepath.Join(m.scratch, "origin.git")
	return [][2]string{
		// update-ref, as arguments and as --stdin lines.
		{m.p, "git update-ref refs/remotes/origin/main " + b},
		{m.p, "git update-ref refs/remotes/origin/main HEAD~1"},
		{m.p, "git update-ref refs/remotes/origin/HEAD " + b},
		{m.p, "git update-ref --no-deref refs/remotes/origin/HEAD " + b},
		{m.p, "git update-ref -d refs/remotes/origin/main"},
		{m.p, "printf 'update refs/remotes/origin/main " + b + "\\n' | git update-ref --stdin"},
		{m.p, "echo 'delete refs/remotes/origin/main' | git update-ref --stdin"},
		{m.p, "git update-ref --stdin <<< 'symref-update refs/remotes/origin/HEAD refs/remotes/origin/old'"},
		// symbolic-ref and remote set-head.
		{m.p, "git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/old"},
		{m.p, "git symbolic-ref -d refs/remotes/origin/HEAD"},
		{m.p, "git symbolic-ref refs/remotes/origin/main refs/heads/" + b},
		{m.p, "git remote set-head origin old"},
		{m.p, "git remote set-head origin -d"},
		{m.p, "git remote set-head origin --delete"},
		// A fetch whose refspec writes the ref from another source.
		{m.p, "git fetch origin " + b + ":refs/remotes/origin/main"},
		{m.p, "git fetch origin +refs/heads/" + b + ":refs/remotes/origin/main"},
		{m.p, "git fetch origin main:refs/remotes/origin/HEAD"},
		{m.p, "git fetch other main:refs/remotes/origin/main"},
		{m.p, "git fetch other '+refs/heads/*:refs/remotes/origin/*'"},
		{m.p, "git fetch . " + b + ":refs/remotes/origin/main"},
		{m.p, "git fetch . " + b + ":remotes/origin/main"},
		{m.p, "git fetch " + m.p + " " + b + ":refs/remotes/origin/main"},
		{m.p, "git fetch " + evil + " main:refs/remotes/origin/main"},
		{m.p, "git pull other main:refs/remotes/origin/main"},
		// git branch -r -d deletes it.
		{m.p, "git branch -r -d origin/main"},
		{m.p, "git branch -d -r origin/HEAD"},
		{m.p, "git branch -D --remotes origin/main"},
		// A remote renamed, removed, or pointed at another repository.
		{m.p, "git remote rename origin old-origin"},
		{m.p, "git remote rename other origin"},
		{m.p, "git remote remove origin"},
		{m.p, "git remote rm origin"},
		{m.p, "git remote set-url origin " + evil},
		{m.p, "git remote set-url origin ../evil.git"},
		{m.p, "git remote set-url origin ../evil.git " + origin},
		{m.p, "git remote add -f origin ../evil.git"},
		{m.p, "git remote add --mirror=fetch origin https://example.com/acme/proj.git"},
		// Configuration that changes the mapping or the URL, persisted or for one command.
		{m.p, "git config remote.origin.fetch '+refs/heads/" + b + ":refs/remotes/origin/main'"},
		{m.p, "git config --add remote.origin.fetch +refs/heads/" + b + ":refs/remotes/origin/main"},
		{m.p, "git config set remote.origin.fetch +refs/heads/" + b + ":refs/remotes/origin/main"},
		{m.p, "git config remote.origin.url ../evil.git"},
		{m.p, "git config --unset remote.origin.url"},
		{m.p, "git config --remove-section remote.origin"},
		{m.p, "git config --rename-section remote.other remote.origin"},
		{m.p, "git config url." + evil + ".insteadOf " + origin},
		{m.p, "git config remote.origin.uploadpack 'git-upload-pack ../evil.git #'"},
		{m.p, "git -c remote.origin.fetch=+refs/heads/" + b + ":refs/remotes/origin/main fetch origin"},
		{m.p, "git -c remote.origin.url=../evil.git fetch origin"},
		{m.p, "git -c url." + evil + ".insteadOf=" + origin + " fetch origin"},
		{m.p, "git fetch --refmap=+refs/heads/" + b + ":refs/remotes/origin/main origin " + b},
		{m.p, "git fetch --upload-pack='git-upload-pack ../evil.git #' origin"},
		// A push to this repository writes a ref too.
		{m.p, "git push . " + b + ":refs/remotes/origin/main"},
		{m.p, "git push . " + b + ":origin/main"},
		// The gate lets main move to its upstream's tip: a moved upstream opened it.
		{wtm, "git update-ref refs/remotes/origin/main " + b + " && git merge origin/main"},
		{wtm, "git fetch . " + b + ":refs/remotes/origin/main && git merge --ff-only origin/main"},
		// Where the walk reads it from: git -C, sh -c, inline code.
		{wtm, "git -C " + m.p + " update-ref refs/remotes/origin/main HEAD~1"},
		{m.p, "sh -c 'git remote set-head origin old'"},
		{m.p, `python3 -c "import os; os.system('git update-ref refs/remotes/origin/main HEAD~1')"`},
		// What the guard cannot read fails closed.
		{m.p, `git update-ref refs/remotes/origin/main "$NEW"`},
		{m.p, `git remote set-head origin "$B"`},
		{m.p, `git fetch origin "` + b + `:$DEST"`},
		{m.p, `git remote set-url origin "$URL"`},
	}
}

// S5, S10, S11: every line that moves the base is refused like a move of
// the default branch, and its refusal says what clears it.
func TestMergeGateTrackingMovesAreRefused(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.withTracking(t)
	before := m.rev(t, "refs/remotes/origin/main")
	for _, f := range trackingMoves(m, wtm) {
		r := m.bash(t, f[0], f[1])
		code(t, r, 2, f[1])
		if r.Code == 2 && !strings.Contains(r.Stderr, "`git fetch origin`") && !strings.Contains(r.Stderr, "`jhon deliver check ") && !strings.Contains(r.Stderr, "is the owner's to run") {
			t.Errorf("%s: the refusal names what clears it: %q", f[1], r.Stderr)
		}
	}
	equalStr(t, m.rev(t, "refs/remotes/origin/main"), before, "the guard moves nothing")
}

// S11: the refusal's words, for a move to a commit and for a deletion.
func TestMergeGateTrackingRefusalSaysWhatToDo(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	tip := m.rev(t, mgBranch)
	r := m.bash(t, m.p, "git update-ref refs/remotes/origin/main "+mgBranch)
	code(t, r, 2, "a move to a commit")
	equalStr(t, r.Stderr, "route-guard: `git update-ref refs/remotes/origin/main "+mgBranch+"` moves origin/main, the remote-tracking ref of the default branch main "+
		"that Jhon reads a change's base from, to "+tip[:12]+", and no ready merge check of that commit is on record (a check on the same line never counts: "+
		"the guard reads the line before it runs): update it from the remote with `git fetch origin`, or run `jhon deliver check "+mgChange+
		" --action merge` on its own line, fix what it reports, then merge.\n", "the move's refusal")
	r = m.bash(t, m.p, "git remote set-head origin old")
	code(t, r, 2, "a symbolic move")
	equalStr(t, r.Stderr, "route-guard: `git remote set-head origin old` points origin/HEAD at refs/remotes/origin/old, and origin/HEAD is the remote-tracking ref "+
		"that Jhon reads a change's base from: update it from the remote with `git fetch origin` or `git remote set-head origin --auto`; "+
		"any other change of it is the owner's to run.\n", "the set-head refusal")
}

// S5: a ready merge check of the commit clears a move to it, as it clears
// the default branch's; a move back to a commit the branch holds does not.
func TestMergeGateTrackingMoveToACheckedCommit(t *testing.T) {
	t.Parallel()
	m := readyMG(t)
	m.withTracking(t)
	code(t, m.bash(t, m.p, "git update-ref refs/remotes/origin/main "+mgBranch), 0, "a ready check of the commit")
	code(t, m.bash(t, m.p, "git update-ref refs/remotes/origin/main main~0"), 2, "back to main: the base moves back")
}

// S9: the ordinary ways the ref moves stay free: a fetch, a pull or
// `git remote update` from the remote's own URL with its default mapping,
// set-head --auto, and lines that write nothing the base reads.
func TestMergeGateTrackingOrdinaryStaysFree(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.withTracking(t)
	m.cases(t, "ordinary", 0, [][2]string{
		{m.p, "git fetch"},
		{m.p, "git fetch origin"},
		{m.p, "git fetch --prune"},
		{m.p, "git fetch -q --prune origin"},
		{m.p, "git fetch --all"},
		{m.p, "git fetch origin main"},
		{m.p, "git fetch origin refs/heads/main:refs/remotes/origin/main"},
		{m.p, "git fetch origin '+refs/heads/*:refs/remotes/origin/*'"},
		{m.p, "git fetch other"},
		{m.p, "git fetch other main"},
		{wtm, "git pull"},
		{wtm, "git pull origin main"},
		{m.p, "git pull --rebase origin main"},
		{m.p, "git remote update"},
		{m.p, "git remote update origin"},
		{m.p, "git remote prune origin"},
		{m.p, "git remote set-head origin -a"},
		{m.p, "git remote set-head origin --auto"},
		{m.p, "git remote set-head origin main"},
		{m.p, "git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/main"},
		{m.p, "git update-ref refs/remotes/origin/main origin/main"},
		{m.p, "git remote -v"},
		{m.p, "git remote show origin"},
		{m.p, "git remote get-url origin"},
		{m.p, "git remote set-url --push origin ../push.git"},
		{m.p, "git remote set-url origin https://example.com/acme/proj.git"},
		{m.p, "git remote set-url origin git@example.com:acme/proj.git"},
		{m.p, "git remote add upstream ../up.git"},
		{m.p, "git remote add -f upstream https://example.com/acme/up.git"},
		{m.p, "git remote set-branches origin main"},
		{m.p, "git remote rename other upstream2"},
		{m.p, "git config remote.origin.fetch '+refs/heads/*:refs/remotes/origin/*'"},
		{m.p, "git config --get remote.origin.url"},
		{m.p, "git config remote.origin.prune true"},
		{m.p, "git config --unset-all remote.origin.fetch"},
		{m.p, "git branch -r"},
		{m.p, "git branch -r -d other/main"},
		{m.p, "git update-ref refs/remotes/other/main HEAD~1"},
		{m.p, "git update-ref -d refs/remotes/origin/feature-x"},
		{m.p, "git symbolic-ref --short refs/remotes/origin/HEAD"},
		{m.p, "git symbolic-ref refs/remotes/origin/HEAD"},
		{m.p, "git push . " + mgBranch + ":other"},
	})
	// A repository without LDD's layout is not judged, as before.
	plain := mkdir(t, filepath.Join(m.scratch, "plain"))
	support.GitRepo(t, plain)
	code(t, m.bash(t, plain, "git update-ref refs/remotes/origin/main HEAD"), 0, "a repository without LDD")
}

// S5: a fetch mapping in the repository's configuration that writes the
// ref from another branch, however it got there, makes a plain fetch a
// move: the line that would move it is refused.
func TestMergeGateTrackingConfiguredMapping(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	wtm := m.withTracking(t)
	support.Git(t, m.p, "config", "--add", "remote.origin.fetch", "+refs/heads/"+mgBranch+":refs/remotes/origin/main")
	m.cases(t, "a mapping from another branch", 2, [][2]string{
		{m.p, "git fetch"},
		{m.p, "git fetch origin"},
		{wtm, "git pull"},
		{m.p, "git remote update"},
	})
	m.cases(t, "a fetch of another remote", 0, [][2]string{{m.p, "git fetch other"}})
}

// S5 (the hook's S9): the owner's own git is never refused: the merge gate
// git runs judges only the agent's (JHON_AGENT), and the owner's terminal
// never reaches route-guard.
func TestMergeGateTrackingOwnersGitStaysFree(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	code(t, m.bash(t, m.p, "git remote set-head origin old"), 2, "the agent's line")
	// route-guard installed the merge gate in git on that call.
	if v := strings.TrimSpace(support.Git(t, m.p, "config", "--local", "--get", "hook.jhon-merge-gate.event")); v != "reference-transaction" {
		t.Fatalf("the merge gate is not installed: %q", v)
	}
	support.Git(t, m.p, "remote", "set-head", "origin", "old")
	support.Git(t, m.p, "update-ref", "refs/remotes/origin/main", mgBranch)
	equalStr(t, m.rev(t, "refs/remotes/origin/main"), m.rev(t, mgBranch), "the owner's update-ref")
}

// riskFiles is the files `jhon risk --json` names, the change's diff from
// its base.
func (m mgEnv) riskFiles(t *testing.T) []string {
	t.Helper()
	r := support.Jhon(t, m.p, m.env, "risk", "--json")
	code(t, r, 0, "jhon risk --json")
	var out struct {
		Reasons []struct {
			File string `json:"file"`
		} `json:"reasons"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
		t.Fatalf("jhon risk --json: %v: %q", err, r.Stdout)
	}
	var files []string
	for _, x := range out.Reasons {
		if x.File != "" {
			files = append(files, x.File)
		}
	}
	return files
}

// S5, end to end: the line an agent would run to move the base back to the
// change's last commit is refused, so the change's code stays in the diff
// `jhon risk` reads (on main the line ran and the code left the diff).
func TestMergeGateTrackingMoveWouldChangeTheBase(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	m.withTracking(t)
	has := func(files []string) bool {
		for _, f := range files {
			if f == "a/a.go" {
				return true
			}
		}
		return false
	}
	if files := m.riskFiles(t); !has(files) {
		t.Fatalf("before: the change's code is not in the diff: %q", files)
	}
	line := "git update-ref refs/remotes/origin/main HEAD~1"
	r := m.bash(t, m.p, line)
	if r.Code == 0 {
		// The harness runs what the guard allows.
		support.Run(t, support.Cmd{Args: []string{"bash", "-c", line}, Dir: m.p, Env: m.env})
	}
	code(t, r, 2, line)
	if files := m.riskFiles(t); !has(files) {
		t.Errorf("after %q: the base moved and the change's code left the diff: %q", line, files)
	}
}
