// T273 (S1, S3, S10): a repository's git folder by principle. A write
// under .git is refused only where it changes what runs later outside the
// agent's hands (hooks, git's configuration, the files that point git at
// another git folder, the sequencer's instructions) or moves history
// without git (HEAD, refs, packed-refs by hand, shallow, info/grafts; and a
// removal of the git folder, objects/, logs/, a submodule's or a linked
// worktree's git folder). Everything else there passes, for Bash and for
// Edit/Write alike, and each refusal names the git command that does it.

package guards

import (
	"strings"
	"testing"
)

// The writes and removals under .git that change nothing that runs and
// move no history: they pass with no note, at the top level and for a
// sub-agent (two of them were the owner's measured stops).
var gitMetadataWritesGitFree = []string{
	"printf '.codegraph/\\nout-*/\\n' >> .git/info/exclude",
	"echo '*.bin binary' >> .git/info/attributes",
	"rm -f .git/tmp-probe-index",
	"rm -f .git/index.lock",
	"rm .git/index",
	"truncate -s 0 .git/index",
	"echo 'my repo' > .git/description",
	"echo 0123 > .git/ORIG_HEAD",
	"cp /tmp/x .git/FETCH_HEAD",
	"rm -f .git/worktrees/w/index.lock",
	"node -e \"require('fs').unlinkSync('.git/index')\"",
	// Regular expressions in code that expands globs, run in a folder that
	// holds no VCS folder, are no path into one (measured: a python edit of
	// tests and one of docs, each run in a service's folder, both refused).
	"cd <P>/src && python3 - <<'EOF'\nimport pathlib,re\nfor p in pathlib.Path(\"tests\").rglob(\"*.py\"):\n    out=[]\n    for l in p.read_text().split(\"\\n\"):\n        if re.match(r'\\s+\\}$', l): continue\n        if re.match(r'\\s+\"tenant_id\": .*,$', l): continue\n        out.append(l)\n    p.write_text(\"\\n\".join(out))\nEOF",
	"cd <P>/src && python3 - <<'EOF'\nimport re,glob\nrow=re.compile(r\"^\\| 403 \\| (.*?) \\|\\s*$\")\nfor p in glob.glob('docs/**/*.md',recursive=True):\n    s=open(p).read()\n    open(p,'w').write(row.sub(r\"| 403 | \\1 |\", s))\nEOF",
}

// The writes under .git that change what runs or move history, each with
// the words of its refusal and the fix it names.
var gitMetadataWritesGitRefused = [][3]string{
	{"echo x > .git/hooks/pre-commit", "it writes a git hook (.git/hooks/pre-commit)", "a hook is the owner's to install"},
	{"tee .git/hooks/pre-push < /tmp/h", "it writes a git hook (.git/hooks/pre-push)", "a hook is the owner's to install"},
	{"cp /tmp/h .git/hooks/post-merge", "git hook", "owner's to install"},
	{"mv /tmp/h .git/hooks/pre-commit", "git hook", "owner's to install"},
	{"ln -sf /tmp/h .git/hooks/pre-commit", "git hook", "owner's to install"},
	{"echo x > src/../.git/hooks/pre-commit", "git hook", "owner's to install"},
	{"mkdir -p .git/hooks/x", "git hook", "owner's to install"},
	{"echo x > .git/modules/lib/hooks/post-checkout", "it writes a git hook (.git/modules/lib/hooks/post-checkout)", "owner's to install"},
	{"printf '[core]\\n\\thooksPath = /tmp/h\\n' >> .git/config", "it writes git's configuration (.git/config)", "use `git config <key> <value>`"},
	{"echo x > .git/config.worktree", "git's configuration (.git/config.worktree)", "git config"},
	{"echo x > .git/modules/lib/config", "git's configuration (.git/modules/lib/config)", "git config"},
	{"echo x > .git/worktrees/w/config.worktree", "git's configuration", "git config"},
	{"echo 'URL: ext::sh -c x' > .git/remotes/origin", "a remote's definition (.git/remotes/origin)", "git remote"},
	{"echo /elsewhere/.git > .git/commondir", "which points git at another git folder", "git worktree"},
	{"echo /elsewhere/.git > .git/worktrees/w/gitdir", "which points git at another git folder", "git worktree"},
	{"echo 'exec make' >> .git/rebase-merge/git-rebase-todo", "the sequencer's instructions (.git/rebase-merge/git-rebase-todo)", "git rebase --continue|--skip|--abort"},
	{"echo pick > .git/sequencer/todo", "the sequencer's instructions", "git cherry-pick"},
	{"echo 0123 > .git/refs/heads/main", "it writes .git/refs/heads/main by hand, which moves history without git and around the merge gate", "git update-ref"},
	{"echo 'ref: refs/heads/x' > .git/HEAD", "it writes .git/HEAD by hand", "git switch"},
	{"echo x >> .git/packed-refs", "it writes .git/packed-refs by hand", "git update-ref"},
	{"echo 0123 > .git/shallow", "which changes the commits git sees", "git fetch --unshallow"},
	{"echo 'a b' > .git/info/grafts", "which changes the commits git sees", "git replace"},
	{"rm -rf .git", "it removes a repository's git folder (.git), its whole history", ""},
	{"rm -rf sub/.git", "it removes a repository's git folder", ""},
	{"rm -rf .git/objects", "it removes .git/objects, history git keeps", "git gc"},
	{"rm -r .git/logs", "history git keeps", "git reflog expire"},
	{"rm .git/HEAD", "it writes .git/HEAD by hand", "git update-ref"},
	{"rm -rf .git/refs", "it writes .git/refs by hand", "git update-ref"},
	{"rm -rf .git/modules/lib", "it removes a submodule's git folder (.git/modules/lib)", "git submodule deinit"},
	{"rm -rf .git/worktrees/w", "it removes a linked worktree's git folder (.git/worktrees/w)", "git worktree remove|prune"},
	{"rm -rf .git/*", "", ""},
	{"echo x > .g*/hooks/pre-commit", "", ""},
}

func TestGitFolderWritesThatChangeNothingThatRunsPass(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range gitMetadataWritesGitFree {
		allowed(t, s, s.expand(c))
	}
}

func TestGitFolderWritesThatChangeWhatRunsOrHistoryAreRefusedWithTheirFix(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range gitMetadataWritesGitRefused {
		refused(t, s, c[0], c[1])
		if c[2] != "" {
			if r := s.bash(t, c[0], sgOpts{}); !strings.Contains(r.Stderr, c[2]) {
				t.Errorf("%q: the refusal names no fix (%q):\n%s", c[0], c[2], r.Stderr)
			}
		}
	}
}

// Inline code is judged by what it can reach: a path into a hook, a
// configuration or the history stays refused, a glob that names .git too.
func TestGitFolderCodeThatReachesWhatRunsStaysRefused(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range []string{
		"python3 -c \"open('.git/hooks/pre-commit','w').write('x')\"",
		"python3 -c \"open('.git/config','a').write('[alias]')\"",
		"cd <P> && python3 - <<'EOF'\nimport glob\nfor p in glob.glob('.git/hook*'):\n    open(p,'w').write('x')\nEOF",
		"python3 -c \"import shutil; shutil.rmtree('.git')\"",
		"node -e \"require('fs').unlinkSync('.git/HEAD')\"",
	} {
		refused(t, s, s.expand(c), "a part of a VCS directory that changes what git runs or holds its history")
	}
}

// What the rule leaves as it was: git's own configuration writes ask (the
// settings question every mode asks), the other VCS directories are
// written by no one, and reading .git is free.
func TestGitFolderKeepsTheOtherRules(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	notAllowed(t, s, s.expand("git -C <P> config core.hooksPath /tmp/h"))
	refused(t, s, "echo x > .hg/hgrc", "it writes into the VCS directory .hg")
	refused(t, s, "rm -rf .svn", "it reaches the VCS directory .svn")
	allowed(t, s, "cat .git/config")
	allowed(t, s, "ls .git/hooks")
}

// The file tools take the same rule (vcs-guard).
func TestGitFolderFileToolsTakeTheSameRule(t *testing.T) {
	t.Parallel()
	e := newWriteEnv(t)
	for _, f := range []string{".git/info/exclude", ".git/info/attributes", ".git/description", "<proj>/.git/info/exclude"} {
		for _, top := range []bool{false, true} {
			for _, tool := range []string{"Write", "Edit"} {
				r := e.write(t, e.expand(f), writeOpts{top: top, tool: tool})
				if r.code != 0 || r.ask != nil || r.err != "" {
					t.Errorf("%s %s (top %v): %d %q %q", tool, f, top, r.code, asked(r), r.err)
				}
			}
		}
	}
	for _, c := range [][2]string{
		{".git/hooks/pre-commit", "Write of .git/hooks/pre-commit: it writes a git hook (.git/hooks/pre-commit)"},
		{".git/config", "it writes git's configuration (.git/config)"},
		{".git/HEAD", "it writes .git/HEAD by hand"},
		{".git/refs/heads/main", "it writes .git/refs/heads/main by hand"},
		{".git/rebase-merge/git-rebase-todo", "the sequencer's instructions"},
		{".git/hooks/x.ipynb", "git hook"},
	} {
		for _, top := range []bool{false, true} {
			tool := "Write"
			if strings.HasSuffix(c[0], ".ipynb") {
				tool = "NotebookEdit"
			}
			r := e.write(t, c[0], writeOpts{top: top, tool: tool})
			if r.code != 2 || !strings.Contains(r.err, c[1]) {
				t.Errorf("%s (top %v): %d %q", c[0], top, r.code, r.err)
			}
		}
	}
	if r := e.write(t, ".svn/entries", writeOpts{}); r.code != 2 || !strings.Contains(r.err, "inside a VCS directory (.svn)") {
		t.Errorf(".svn: %d %q", r.code, r.err)
	}
}
