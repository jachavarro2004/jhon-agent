// T344 (odd/tasks/phase2-guards.md L383-L385): a docker line that names a
// context or a remote host after a `cd` the guard cannot follow asks
// `deploy` for the session's own project, as the same line with no cd
// does: the owner's live grant and his mode answer it. A docker daemon is
// not a repository; the folder the line stands in does not decide whose
// engine it is. Everything else a lost cd touches keeps the unknown root
// (H2), and the refusal of an ask no grant can cover names what works
// instead of a grant (H3).

package guards

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// lostCd is the owner's script's start: a folder mktemp makes, which the
// guard cannot resolve, and a cd into it.
const lostCd = "d=$(mktemp -d)\ncd \"$d\"\n"

// engineAsks are the docker lines whose context or host raises the
// `deploy` ask (judgeDocker: --context, -c, DOCKER_CONTEXT, -H, --host,
// DOCKER_HOST; podman and compose read the same way), each with the what
// the ask names.
var engineAsks = []struct{ line, what string }{
	{"docker --context rootless run --rm img true", "docker on the context rootless"},
	{"docker --context=rootless run --detach --name pg postgres:16-alpine", "docker on the context rootless"},
	{"docker -c rootless run --rm img true", "docker on the context rootless"},
	{"DOCKER_CONTEXT=rootless docker run --rm img true", "docker on the context rootless"},
	{"export DOCKER_CONTEXT=rootless\ndocker run --rm img true", "docker on the context rootless"},
	{"docker -H tcp://example.invalid:2376 run --rm img true", "docker on the host tcp://example.invalid:2376"},
	{"docker --host=tcp://example.invalid:2376 run --rm img true", "docker on the host tcp://example.invalid:2376"},
	{"DOCKER_HOST=ssh://u@example.invalid docker run --rm img true", "docker on the host ssh://u@example.invalid"},
	{"podman -c x run --rm img true", "podman on the context x"},
	{"docker --context rootless compose up -d", "docker on the context rootless"},
	{"DOCKER_CONTEXT=rootless docker-compose up -d", "docker-compose on the context rootless"},
	{"DOCKER_HOST=ssh://u@example.invalid podman-compose up -d", "podman-compose on the host ssh://u@example.invalid"},
}

// t344Repo is a main checkout under /var/tmp (not scratch to the guard),
// a linked worktree of it and a worktree made from inside that worktree,
// nested in it, as the owner's sub-agent's was.
func dockerWorkingDirectoryRepo(t *testing.T) (repo, wt, nested string) {
	t.Helper()
	base := varTemp(t, "jhon-t344-")
	repo = support.GitRepo(t, mkdir(t, filepath.Join(base, "repo")))
	wt = filepath.Join(base, "repo-worktrees", "feature")
	support.Git(t, repo, "worktree", "add", "-q", wt, "-b", "feature")
	nested = filepath.Join(wt, ".worktrees", "sub")
	support.Git(t, wt, "worktree", "add", "-q", nested, "-b", "sub")
	return repo, wt, nested
}

// H1: the owner's line, from the main checkout and from a worktree of a
// worktree: normal asks (top level) or refuses (sub-agent) `deploy`;
// super-yolo passes it for both callers, the note naming it; a live deploy
// grant with mode normal passes it.
func TestModeDockerContextAfterALostCdTakesTheSessionMode(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	repo, _, nested := dockerWorkingDirectoryRepo(t)
	for _, cwd := range []string{repo, nested} {
		for _, c := range engineAsks {
			command := lostCd + c.line
			label := cwd + ": " + c.line
			o := sgOpts{cwd: cwd}
			s.setMode(t, repo, "normal")
			s.askedOrRefused(t, command, "deploy", o, "normal: "+label)
			s.setMode(t, repo, "super-yolo")
			for _, caller := range []sgOpts{{cwd: cwd, top: true}, o} {
				r := s.bash(t, command, caller)
				code(t, r, 0, "super-yolo: "+label)
				equalStr(t, modeNote(t, r.Stdout), "note (not a refusal; the call ran): allowed by the owner's super-yolo mode: deploy: "+c.what, "super-yolo: "+label)
			}
			s.setMode(t, repo, "normal")
			s.grant(t, "deploy", repo, 30, nil)
			r := s.bash(t, command, o)
			code(t, r, 0, "a live deploy grant, sub-agent: "+label)
			equalStr(t, r.Stdout, "", "a live deploy grant, sub-agent: "+label)
			r = s.bash(t, command, sgOpts{cwd: cwd, top: true})
			code(t, r, 0, "a live deploy grant, top level: "+label)
			noDecision(t, r.Stdout, "a live deploy grant, top level: "+label)
			s.clearGrants(t)
		}
	}
	for _, l := range strings.Split(modeLog(t, s.state), "\n") {
		equalStr(t, l, "super-yolo deploy "+repo, "the modes' log names the session's project")
	}
}

// unreadableHeld is the ask main gives for a docker line inside a
// multi-line script whose arguments hold a command it would ask (T228).
func unreadableHeld(held string) string {
	return "unreadable: the command cannot be read safely (docker is not a program the guard knows never runs its arguments, and they hold `" + held +
		"`, which it would ask); Bash runs a POSIX shell (zsh or bash), never fish: no `(cmd)` substitution or `string`. Approve this request only if you intend the operation; no grant covers it."
}

// H2: after the same lost cd, a repository-bound act keeps the unknown
// root: no grant and no mode of the session's project answers it, and the
// ask names it as main does; a refusal stays one.
func TestLostCdKeepsRepositoryAsksUnknown(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	s.setMode(t, s.p, "super-yolo")
	for _, cls := range []string{"push", "destroy", "deploy"} {
		s.grant(t, cls, s.p, 30, nil)
	}
	for _, c := range []struct{ line, ask string }{
		{"git push origin main", "push: git push"},
		{"git branch -D x", "destroy: git branch -D (the directory it runs in cannot be told)"},
		{"git reset --hard", "destroy: git reset --hard (it discards uncommitted work)"},
		{"terraform apply", "deploy: terraform apply"},
		{"kubectl apply -f x", "deploy: kubectl apply"},
		{"docker rm -f c", unreadableHeld("rm -f c") + "; destroy: docker rm -f (it kills a running container and deletes it with the state it holds)"},
		{"docker volume rm v", unreadableHeld("rm v") + "; destroy: docker volume rm (it deletes volumes and their data)"},
		{"docker system prune", "destroy: docker system prune (it deletes containers, images, and volumes)"},
		{"docker run --rm img sh -c 'git push'", unreadableHeld("sh -c git push") + "; push: git push"},
		// A docker line with a context whose inner command or own act is
		// repository-bound: the context passes by the mode, the rest stays open.
		{"docker --context rootless run --rm img sh -c 'git push'", unreadableHeld("sh -c git push") + "; push: git push"},
		{"docker --context rootless rm -f c", unreadableHeld("rm -f c") + "; destroy: docker rm -f (it kills a running container and deletes it with the state it holds)"},
	} {
		command := lostCd + c.line
		r := s.bash(t, command, top())
		code(t, r, 0, c.line+" (top level)")
		equalStr(t, askedWhy(t, r.Stdout, c.line), c.ask, c.line+" (top level)")
		r = s.bash(t, command, sgOpts{})
		code(t, r, 2, c.line+" (sub-agent)")
		noDecision(t, r.Stdout, c.line+" (sub-agent)")
	}
	// A removal it cannot resolve is refused in every mode, as on main.
	const rmRefusal = "safety-guard: refused: rm -r build: its target cannot be resolved. This is destructive or irreversible, and never granted to an agent. " +
		"Stop. Describe the intended effect without copying the command or its arguments. If the effect is intended, the owner reviews and runs the operation in their own terminal.\n"
	for _, o := range []sgOpts{top(), {}} {
		wantRefused(t, s.bash(t, lostCd+"rm -rf build", o), rmRefusal, "rm -rf build")
	}
	equalStr(t, modeLog(t, s.state), "", "the modes' log")
}

// H2: a docker context ask raised while standing in ANOTHER project's
// resolved folder stays that project's, as on main: a cd into another
// project lends it nothing of the session's (L157, L183).
func TestDockerContextInAnotherProjectStaysItsOwn(t *testing.T) {
	t.Parallel()
	s := varSG(t, "jhon-t344-other-")
	s.grant(t, "deploy", s.p, 30, nil)
	for _, line := range []string{
		"cd <OTHER> && docker --context rootless run --rm img true",
		"cd <OTHER>\nd=$(mktemp -d)\ndocker --context rootless run --rm img true",
	} {
		s.askedOrRefused(t, s.expand(line), "deploy", sgOpts{}, "a super-yolo session with a grant, another project: "+line)
	}
	equalStr(t, modeLog(t, s.state), "", "the modes' log")
	s.grant(t, "deploy", s.other, 30, nil)
	s.code(t, s.expand("cd <OTHER> && docker --context rootless run --rm img true"), sgOpts{}, 0, "the other project's own grant")
	s.clearGrants(t)
	s.setMode(t, s.other, "super-yolo")
	s.allowedBy(t, s.expand("cd <OTHER> && docker --context rootless run --rm img true"), "super-yolo", sgOpts{}, "both super-yolo")
}

// unknownRootRefusal is the refusal of a grantable ask whose repository
// the guard cannot tell: it names what works, never a grant.
func unknownRootRefusal(what, cls string) string {
	return "safety-guard: " + what + ": " + cls + " needs the owner's authorization, and no grant or mode can give it here: " +
		"the guard cannot tell which repository the line acts on (a `cd`, `git -C` or GIT_DIR to a folder it cannot read, such as a variable or a command's output, " +
		"or to one in no repository; or a command run inside a container). Run it in the project's own folder, writing that folder's path literally " +
		"(a command of a container: run it itself, outside the container); the project's grants and mode then apply.\n"
}

// H3: a sub-agent's push after a lost cd is refused without naming a
// grant; the fix it names (the folder's path written literally) is then
// judged for that project and its grant passes it.
func TestUnknownRootRefusalNamesWhatWorks(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	s.grant(t, "push", s.p, 30, nil)
	r := s.bash(t, `cd "$d" && git push origin main`, sgOpts{})
	wantRefused(t, r, unknownRootRefusal("git push", "push"), "a lost cd")
	if strings.Contains(r.Stderr, "jhon grant") {
		t.Errorf("the refusal names a grant: %q", r.Stderr)
	}
	s.code(t, "cd "+s.p+" && git push origin main", sgOpts{}, 0, "the fix applied: the folder's path literally")
	s.clearGrants(t)
	r = s.bash(t, "cd "+s.p+" && git push origin main", sgOpts{})
	code(t, r, 2, "the fix applied, no grant")
	matches(t, r.Stderr, regexp.QuoteMeta("push needs the owner's authorization. Ask the owner; they grant it by running `! jhon grant push [--for 30m]`"), "the fix applied, no grant")
	// Two pushes of one line, one in the project and one lost: each says its own.
	r = s.bash(t, "git push origin main && cd \"$d\" && git push origin x", sgOpts{})
	code(t, r, 2, "a known and a lost push")
	matches(t, r.Stderr, `^safety-guard: git push: push needs the owner's authorization\. Ask the owner; they grant it by running .* git push: push needs the owner's authorization, and no grant or mode can give it here: `, "a known and a lost push")
}

func TestDockerContextOutsideProjectNamesAUsableGrant(t *testing.T) {
	s := newSG(t)
	cmd := engineAsks[0].line
	outside := sgOpts{cwd: s.scratch}
	const hint = "safety-guard: docker on the context rootless: deploy needs the owner's authorization. This session is outside a Git project. Start the session in the intended repository. To grant deploy there, the owner runs `jhon grant deploy --for 30m` in that repository from their own terminal.\n"
	wantRefused(t, s.preTool(t, cmd, outside), hint, "outside any repository")
	wantRefused(t, s.preTool(t, lostCd+cmd, outside), hint, "a temporary working directory still uses the session's project")
	const previous = "safety-guard: docker on the context rootless: deploy needs the owner's authorization. Ask the owner; they grant it by running `! jhon grant deploy [--for 30m]` in this project, or in pi, which has no `!`, from /jhon:grants in the shell.\n"
	wantRefused(t, s.preTool(t, cmd, sgOpts{}), previous, "in a repository")
	wantRefused(t, s.preTool(t, cmd, sgOpts{cwd: filepath.Join(s.scratch, "missing")}), previous, "unconfirmed working directory")
	wantRefused(t, s.preTool(t, "cd "+s.p+" && "+cmd, outside), previous, "known target repository")
	r := support.Jhon(t, s.p, s.env, "grant", "deploy", "--for", "30m")
	code(t, r, 0, "the advised command in the intended repository")
	r = s.preTool(t, cmd, sgOpts{})
	code(t, r, 0, "the grant covers the intended repository")
	noDecision(t, r.Stdout, cmd)
	wantRefused(t, s.preTool(t, cmd, outside), hint, "the grant does not cover the original session")
}
