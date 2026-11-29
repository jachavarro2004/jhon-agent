// T272 (S5): the merge on the host is the merge gate's too. With delivery
// discipline a note at the commit and the PR, `gh pr merge` and `gh api`
// PUT repos/<owner>/<repo>/pulls/<n>/merge, which move the default branch
// on GitHub where git's own gate never sees it, run in a gated root only
// for the commit they name (--match-head-commit, the API's sha) when a
// ready `jhon deliver check <change> --action merge` covers it, or the
// default branch already holds it; a push to a remote's default branch
// follows the same rule, and so do the API's merges onto it and writes of
// its ref (L72); a GraphQL mutation that merges or moves a ref is refused.
// With no commit named the refusal gives the commands in order,
// paste-ready. A repository with no layout, a folder in
// no repository, and a gh given a repository outside the working set get
// today's verdict.

package guards

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// withOrigin gives m a bare origin holding main and the branch, as a
// pushed change has; origin/main is main's upstream.
func (m mgEnv) withOrigin(t *testing.T) mgEnv {
	t.Helper()
	bare := filepath.Join(m.scratch, "origin.git")
	support.Git(t, m.scratch, "init", "-q", "--bare", bare)
	support.Git(t, m.p, "remote", "add", "origin", bare)
	support.Git(t, m.p, "push", "-q", "origin", "main", mgBranch)
	support.Git(t, m.p, "branch", "-q", "--set-upstream-to=origin/main", "main")
	return m
}

func TestMergeGateHostMergeNamesACheckedCommit(t *testing.T) {
	t.Parallel()
	m := readyMG(t)
	head := m.rev(t, "HEAD")
	// No commit named, from the change's worktree: the two commands, the
	// real change, pull request and HEAD filled in.
	res := m.bash(t, m.p, "gh pr merge 12 --squash --delete-branch")
	code(t, res, 2, "gh pr merge with no commit named")
	equalStr(t, res.Stderr, "route-guard: `gh pr merge 12 --squash --delete-branch` merges a pull request into the default branch main on its host, and names no commit a ready merge check covers (`--match-head-commit <sha>`; the API's `sha` field): the merge gate holds the commit it merges to that check. Run, in order:\n"+
		"1. `jhon deliver check "+mgChange+" --action merge` on its own line, and fix what it reports\n"+
		"2. `gh pr merge 12 --squash --delete-branch --match-head-commit "+head+"`\n("+head[:12]+" is this worktree's HEAD on "+mgBranch+": push it first if the pull request's head is not it.)\n", "the refusal")
	// The full form with a ready check costs no stop.
	for _, c := range []string{
		"gh pr merge 12 --squash --delete-branch --match-head-commit " + head,
		"gh pr merge 12 --match-head-commit=" + head + " --rebase",
		"gh pr merge --auto --match-head-commit " + head,
		"gh api -X PUT repos/{owner}/{repo}/pulls/12/merge -f sha=" + head,
	} {
		res := m.bash(t, m.p, c)
		code(t, res, 0, c)
		if res.Stdout != "" {
			t.Errorf("%s: a checked merge runs silently: %q", c, res.Stdout)
		}
	}
	// A commit the default branch already holds delivers nothing new.
	code(t, m.bash(t, m.p, "gh pr merge 12 --match-head-commit "+m.rev(t, "main")), 0, "a commit main holds")
	// --disable-auto merges nothing.
	code(t, m.bash(t, m.p, "gh pr merge 12 --disable-auto"), 0, "gh pr merge --disable-auto")
	// The API form with no sha is refused with its own form.
	res = m.bash(t, m.p, "gh api -X PUT repos/{owner}/{repo}/pulls/12/merge")
	code(t, res, 2, "gh api merge with no sha")
	matches(t, res.Stderr, regexp.QuoteMeta("2. `gh api -X PUT repos/{owner}/{repo}/pulls/12/merge -f sha="+head+"`"), "the API form")
}

func TestMergeGateHostMergeWithoutACheck(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	head := m.rev(t, "HEAD")
	res := m.bash(t, m.p, "gh pr merge 12 --rebase --match-head-commit "+head)
	code(t, res, 2, "a named commit no check covers")
	equalStr(t, res.Stderr, "route-guard: `gh pr merge 12 --rebase --match-head-commit "+head+"` merges a pull request into the default branch main on its host, and no ready merge check of "+head[:12]+" is on record (the merge gate holds the commit it merges to a ready merge check). Run, in order:\n"+
		"1. `jhon deliver check "+mgChange+" --action merge` in the worktree of "+mgBranch+", on its own line, and fix what it reports\n"+
		"2. `gh pr merge 12 --rebase --match-head-commit "+head+"`\n", "the refusal")
	// From the default branch the guard cannot read the PR's head: three steps.
	wtm := m.mainWorktree(t)
	res = m.bash(t, wtm, "gh pr merge 12 --squash")
	code(t, res, 2, "gh pr merge from the default branch")
	equalStr(t, res.Stderr, "route-guard: `gh pr merge 12 --squash` merges a pull request into the default branch main on its host, and names no commit a ready merge check covers (`--match-head-commit <sha>`; the API's `sha` field): the merge gate holds the commit it merges to that check. From the default branch the guard cannot read the pull request's head. Run, in order:\n"+
		"1. `gh pr view 12 --json headRefName,headRefOid`\n"+
		"2. `jhon deliver check <change> --action merge` in that branch's worktree (<change> is the branch's name, a slash a dash), on its own line, and fix what it reports\n"+
		"3. `gh pr merge 12 --squash --match-head-commit <headRefOid>`\n", "the refusal from main")
	code(t, m.bash(t, m.p, "gh pr merge 12 --match-head-commit $SHA"), 2, "a commit not written out")
	code(t, m.bash(t, m.p, "gh pr merge 12 --match-head-commit 0123456789abcdef0123456789abcdef01234567"), 2, "a commit not in the repository")
}

// Under `delivery: change` a merge without rebase and with no commit named
// gets one refusal that names both fixes.
func TestMergeGateHostMergeOneRefusalForBoth(t *testing.T) {
	t.Parallel()
	m := newMG(t)
	support.Write(t, m.p, map[string]string{"openspec/config.yaml": "delivery: change\ntest_command_override:\n  a: \"true\"\n"})
	m.commit(t, "delivery: change")
	head := m.rev(t, "HEAD")
	res := m.bash(t, m.p, "gh pr merge 12 --squash -d")
	code(t, res, 2, "no rebase and no commit")
	matches(t, res.Stderr, regexp.QuoteMeta("delivery: change merges with rebase, so each slice stays its own commit. Run, in order:"), "the method's fix")
	matches(t, res.Stderr, regexp.QuoteMeta("2. `gh pr merge 12 -d --rebase --match-head-commit "+head+"`"), "both fixes in one command")
	if strings.Count(res.Stderr, "route-guard:") != 1 {
		t.Errorf("one refusal: %q", res.Stderr)
	}
}

func TestMergeGateHostPushToTheRemoteDefault(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t).withOrigin(t)
	head := m.rev(t, "HEAD")
	moves := []string{"git push origin " + mgBranch + ":main", "git push origin HEAD:main", "git push origin " + head + ":refs/heads/main",
		// A forced refspec and the force options move it the same way (L72).
		"git push origin +refs/heads/" + mgBranch + ":refs/heads/main", "git push origin +HEAD:main",
		"git push --force origin HEAD:main", "git push -f origin HEAD:main", "git push --force-with-lease origin HEAD:main"}
	for _, c := range moves {
		res := m.bash(t, m.p, c)
		code(t, res, 2, c)
		matches(t, res.Stderr, "^route-guard: `"+regexp.QuoteMeta(c)+"` moves the default branch main to "+head[:12]+", and no ready merge check of that commit is on record", c)
		// The refusal names the change, not a placeholder (L72).
		matches(t, res.Stderr, regexp.QuoteMeta("run `jhon deliver check "+mgChange+" --action merge` on its own line"), c+": the change")
	}
	for _, c := range []string{"git push origin main", "git push origin " + mgBranch, "git push -u origin HEAD", "git push origin main:main", "git push"} {
		code(t, m.bash(t, m.p, c), 0, c)
	}
	m.check(t, 0)
	// Checked: each form as the plain one.
	for _, c := range moves {
		code(t, m.bash(t, m.p, c), 0, "a push of a checked commit: "+c)
	}
}

// The other moves on the host (L72 H1-H4): a full-URL endpoint is the
// endpoint; a POST of a merge whose base is the default branch and a PATCH
// or POST of the default branch's ref name a checked commit or are refused
// like the PUT; a GraphQL mutation that merges a pull request, enables its
// auto-merge or updates a ref names no commit the guard can check, so it is
// refused with the safe form, as is a query the line does not hold.
func TestMergeGateHostOtherMoves(t *testing.T) {
	t.Parallel()
	m := newMG(t).tested(t)
	support.Git(t, m.p, "remote", "add", "origin", "https://github.com/o/r.git")
	head := m.rev(t, "HEAD")
	mutation := func(name string) string {
		return "gh api graphql -f query='mutation($id: ID!) { " + name + "(input: {pullRequestId: $id}) { clientMutationId } }' -f id=PR_kw1"
	}
	refused := []string{
		"gh api -X PUT https://api.github.com/repos/o/r/pulls/12/merge",
		"gh api -X PUT https://ghe.example.com/api/v3/repos/o/r/pulls/12/merge -f merge_method=rebase",
		mutation("mergePullRequest"),
		mutation("enablePullRequestAutoMerge"),
		"gh api -X POST repos/{owner}/{repo}/merges -f base=main -f head=" + mgBranch,
		"gh api -X PATCH repos/{owner}/{repo}/git/refs/heads/main -f sha=" + head,
		"gh api -X POST repos/{owner}/{repo}/git/refs -f ref=refs/heads/main -f sha=" + head,
	}
	graphql := []string{
		mutation("mergePullRequest"),
		mutation("enablePullRequestAutoMerge"),
		"gh api graphql -f query='mutation { updateRef(input: {refId: \"R\", oid: \"" + head + "\"}) { clientMutationId } }'",
		"gh api graphql -F query=@merge.graphql",
		"gh api graphql --input query.json",
	}
	for _, c := range append(refused, graphql[2:]...) {
		res := m.bash(t, m.p, c)
		code(t, res, 2, c)
		matches(t, res.Stderr, "^route-guard: `", c+": a refusal")
	}
	for _, c := range graphql {
		matches(t, m.bash(t, m.p, c).Stderr, regexp.QuoteMeta("`gh pr merge <n> --match-head-commit <sha>`"), c+": the safe form")
	}
	res := m.bash(t, m.p, "gh api -X POST repos/{owner}/{repo}/merges -f base=main -f head="+mgBranch)
	equalStr(t, res.Stderr, "route-guard: `gh api -X POST repos/{owner}/{repo}/merges -f base=main -f head="+mgBranch+"` merges into the default branch main on its host, and no ready merge check of "+head[:12]+" is on record (the merge gate holds the commit it merges to a ready merge check). Run, in order:\n"+
		"1. `jhon deliver check "+mgChange+" --action merge` in the worktree of "+mgBranch+", on its own line, and fix what it reports\n"+
		"2. `gh api -X POST repos/{owner}/{repo}/merges -f base=main -f head="+mgBranch+"`\n", "the merges refusal")
	res = m.bash(t, m.p, "gh api -X PATCH repos/{owner}/{repo}/git/refs/heads/main")
	code(t, res, 2, "a ref update with no commit")
	matches(t, res.Stderr, regexp.QuoteMeta("2. `gh api -X PATCH repos/{owner}/{repo}/git/refs/heads/main -f sha="+head+"`"), "the ref update's form")

	// What moves nothing of the default branch passes untouched.
	quiet := []string{
		"gh api graphql -f query='query { repository(owner: \"o\", name: \"r\") { pullRequest(number: 12) { headRefOid } } }'",
		"gh api repos/{owner}/{repo}/pulls/12",
		"gh api -X POST repos/{owner}/{repo}/merges -f base=" + mgBranch + " -f head=main",
		"gh api -X PATCH repos/{owner}/{repo}/git/refs/heads/" + mgBranch + " -f sha=" + head,
	}
	for _, c := range quiet {
		res := m.bash(t, m.p, c)
		code(t, res, 0, c)
		if res.Stdout != "" || res.Stderr != "" {
			t.Errorf("%s passes untouched: %q %q", c, res.Stdout, res.Stderr)
		}
	}

	// A ready check: the forms that name the commit run; GraphQL stays refused.
	m.check(t, 0)
	for _, c := range []string{
		"gh api -X PUT https://api.github.com/repos/o/r/pulls/12/merge -f sha=" + head,
		"gh api -X POST repos/{owner}/{repo}/merges -f base=main -f head=" + mgBranch,
		"gh api -X POST repos/{owner}/{repo}/merges -f base=main -f head=" + head,
		"gh api -X PATCH repos/{owner}/{repo}/git/refs/heads/main -f sha=" + head,
		"gh api -X POST repos/{owner}/{repo}/git/refs -f ref=refs/heads/main -f sha=" + head,
	} {
		code(t, m.bash(t, m.p, c), 0, "checked: "+c)
	}
	for _, c := range graphql {
		code(t, m.bash(t, m.p, c), 2, "checked, still refused: "+c)
	}
}

// Condition 1: where mergeGate does not judge today, nothing changes.
func TestMergeGateHostMergeOutsideAGatedRoot(t *testing.T) {
	t.Parallel()
	forms := []string{"gh pr merge 12 --squash", "gh api -X PUT repos/{owner}/{repo}/pulls/12/merge", "git push origin feat:main"}
	call := func(env []string, cwd, c string) support.Result {
		return hook(t, env, "route-guard", nil, map[string]any{"tool_name": "Bash", "tool_input": cmd(c), "cwd": cwd, "permission_mode": "default"})
	}
	// A repository with no layout.
	plain := newRG(t, "")
	plain.p = filepath.Join(realTemp(t), "plain")
	support.Write(t, plain.p, map[string]string{"src/app.py": "X = 1\n"})
	support.GitRepo(t, plain.p)
	support.Git(t, plain.p, "add", "-A")
	support.Git(t, plain.p, "commit", "-q", "-m", "no layout")
	support.Git(t, plain.p, "branch", "-q", "feat")
	// A folder in no repository.
	folder := realTemp(t)
	for _, c := range forms {
		for label, cwd := range map[string]string{"no layout": plain.p, "no repository": folder} {
			res := call(plain.env, cwd, c)
			code(t, res, 0, label+": "+c)
			if res.Stdout != "" || res.Stderr != "" {
				t.Errorf("%s: %s gets today's verdict: %q %q", label, c, res.Stdout, res.Stderr)
			}
		}
	}
	// A gh given a repository outside the working set (T281).
	m := newMG(t)
	for _, c := range []string{"gh pr merge 12 --squash --repo acme/elsewhere", "gh api -X PUT repos/acme/elsewhere/pulls/12/merge"} {
		res := m.bash(t, m.p, c)
		code(t, res, 0, c)
		if res.Stdout != "" || res.Stderr != "" {
			t.Errorf("%s gets today's verdict: %q %q", c, res.Stdout, res.Stderr)
		}
	}
}
