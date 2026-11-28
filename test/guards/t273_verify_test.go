// T273's adversarial round: each probe of the verifier, which passed the
// first delivery, as a case. B1: a linked worktree or a submodule named
// logs or objects keeps its git folder's rule, and a submodule's remotes/
// is refused as the main folder's. B2: a program that places an entry it
// did not create (ln, mv, cp keeping links, rsync) is judged anywhere under
// a git folder, and a content write to a path that already is a link is
// judged by where the link leads. B3: with the sandbox off, the lift of the
// wait-loop refusal holds only for a loop in the foreground of its command.
// M1: .hg and .svn keep the wide reading in code.

package guards

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestT273VerifyAGitFolderNamedLogsOrObjectsKeepsItsRule(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range [][2]string{
		{"echo x > .git/worktrees/logs/config.worktree", "it writes git's configuration (.git/worktrees/logs/config.worktree)"},
		{"echo x > .git/worktrees/logs/HEAD", "it writes .git/worktrees/logs/HEAD by hand"},
		{"echo x > .git/worktrees/logs/gitdir", "which points git at another git folder"},
		{"echo x > .git/worktrees/objects/config.worktree", "it writes git's configuration (.git/worktrees/objects/config.worktree)"},
		{"echo x > .git/modules/logs/config", "it writes git's configuration (.git/modules/logs/config)"},
		{"echo x > .git/modules/logs/hooks/pre-commit", "it writes a git hook (.git/modules/logs/hooks/pre-commit)"},
		{"echo x > .git/modules/objects/hooks/pre-commit", "it writes a git hook (.git/modules/objects/hooks/pre-commit)"},
		{"echo x > .git/modules/lib/remotes/origin", "a remote's definition (.git/modules/lib/remotes/origin)"},
		{"echo x > .git/modules/lib/modules/logs/hooks/post-checkout", "git hook"},
	} {
		refused(t, s, c[0], c[1])
	}
	e := newWriteEnv(t)
	for _, f := range []string{".git/worktrees/logs/config.worktree", ".git/modules/logs/hooks/pre-commit"} {
		for _, top := range []bool{false, true} {
			if r := e.write(t, f, writeOpts{top: top}); r.code != 2 {
				t.Errorf("Write %s (top %v): %d %q", f, top, r.code, r.err)
			}
		}
	}
}

func TestT273VerifyALinkMovedIntoTheGitFolderIsJudgedByWhereItLeads(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range []string{
		"ln -s ../hooks/pre-commit <TMP>/lk && mv <TMP>/lk .git/info/exclude && printf 'x\\n' >> .git/info/exclude",
		"ln -s ../hooks/pre-commit <TMP>/lk && cp -P <TMP>/lk .git/description && printf 'x\\n' >> .git/description",
		"ln -s ../config <TMP>/lk && cp -d <TMP>/lk .git/info/attributes && printf 'x\\n' >> .git/info/attributes",
		"ln -s HEAD <TMP>/lk && mv <TMP>/lk .git/description && printf 'x\\n' >> .git/description",
	} {
		notAllowed(t, s, s.expand(c))
	}
	// A link already in place when the line is judged: a plain redirect to
	// it is judged by where it leads, which need not exist yet.
	info := filepath.Join(s.p, ".git", "info")
	if err := os.MkdirAll(info, 0o755); err != nil {
		t.Fatal(err)
	}
	// git init made a plain info/exclude: the fixture puts a link in its place.
	if err := os.Remove(filepath.Join(info, "exclude")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink("../hooks/pre-commit", filepath.Join(info, "exclude")); err != nil {
		t.Fatal(err)
	}
	refused(t, s, "printf 'x\\n' >> .git/info/exclude", "it writes a git hook (.git/hooks/pre-commit)")
	// A plain file there takes content as before.
	allowed(t, s, "printf 'x\\n' >> .git/info/attributes")
}

func TestT273VerifyABackgroundedWaitStaysRefused(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	with := func(marker string) sgEnv {
		e := s
		e.env = append(slices.Clone(s.env), "JHON_LINES_END_WITH_AGENT="+marker)
		return e
	}
	detached := []string{
		"(while ! test -f /tmp/done; do sleep 5; done) &",
		"until test -f /tmp/done; do sleep 5; done >/dev/null 2>&1 &",
		"nohup sh -c 'while ! test -f /tmp/done; do sleep 5; done' &",
		"setsid bash -c 'while ! test -f /tmp/done; do sleep 5; done'",
	}
	foreground := with("foreground")
	for _, c := range detached {
		r := foreground.bash(t, c, sgOpts{})
		code(t, r, 2, "sandbox off, detached: "+c)
		if !strings.Contains(r.Stderr, "in the foreground") || !strings.Contains(r.Stderr, "bash_background") {
			t.Errorf("%q: the refusal names no fix: %q", c, r.Stderr)
		}
	}
	foreground.code(t, "while ! test -f /tmp/done; do sleep 5; done; tail -3 /tmp/x.log", sgOpts{}, 0, "sandbox off, in the foreground")
	sandboxed := with("sandbox")
	for _, c := range append(detached, "while ! test -f /tmp/done; do sleep 5; done") {
		sandboxed.code(t, c, sgOpts{}, 0, "sandbox on: "+c)
	}
}

// M1, reversed by the parent: in code that expands globs, .hg and .svn are
// read by reach, as .git is: a segment names the folder when its plainest
// instance is that name, or when it can match it and such a folder lies
// there. A shell glob stays read wide.
func TestT273VerifyOtherVcsByReachInCode(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	code := func(dir, glob string) string {
		return s.expand("cd <P>/" + dir + " && python3 - <<'EOF'\nimport glob\nfor p in glob.glob('" + glob + "'):\n    open(p,'w').write('x')\nEOF")
	}
	regex := func(dir, re string) string {
		return s.expand("cd <P>/" + dir + " && python3 - <<'EOF'\nimport glob,re\nfor p in glob.glob('*.md'):\n    s=open(p).read()\n    open(p,'w').write(re.sub(r'" + re + "', 'x', s))\nEOF")
	}
	for _, d := range []string{"plain", "withhg/.hg", "withsvn/.svn"} {
		if err := os.MkdirAll(filepath.Join(s.p, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Where no such folder lies, a glob that can match one is no path to it.
	allowed(t, s, code("plain", ".h*/hgrc"))
	allowed(t, s, code("plain", ".s*/entries"))
	// Where one lies, it is.
	refused(t, s, code("withhg", ".h*/hgrc"), "a part of a VCS directory")
	refused(t, s, code("withsvn", ".s*/entries"), "a part of a VCS directory")
	// A glob whose plainest instance is the name counts anywhere.
	refused(t, s, code("plain", ".hg/hgrc"), "a part of a VCS directory")
	// A regular expression is no path: `a.*?b` names no dotted folder,
	// wherever it runs.
	allowed(t, s, regex("plain", "a.*?b"))
	allowed(t, s, regex("withhg", "a.*?b"))
	// The known limit: a regex token that is itself a dotted glob, `(.*?)`,
	// in a folder that holds a .hg (or a .git), can match it there and is
	// refused.
	allowed(t, s, regex("plain", "(.*?)"))
	refused(t, s, regex("withhg", "(.*?)"), "a part of a VCS directory")
	// A shell glob stays read wide.
	refused(t, s, "echo x > .h*/hgrc", "it writes into the VCS directory .h*")
}
