package ldd

import (
	"path/filepath"
	"testing"
)

// T318: the base is read from the default branch's refs by their full
// names. A short name such as origin/main is ambiguous to git, which
// prefers $GIT_DIR/origin/main, refs/tags/origin/main and
// refs/heads/origin/main to refs/remotes/origin/main (and refs/tags/main to
// refs/heads/main), so an agent's `git tag origin/main <commit>` or
// `git branch origin/HEAD <commit>`, lines no gate judges, moved the base.
func TestT318BaseReadsTheDefaultRefsByFullName(t *testing.T) {
	for _, c := range []struct {
		name   string
		remote bool
		shadow []string
	}{
		{"a tag named origin/HEAD", true, []string{"tag", "origin/HEAD", "HEAD~1"}},
		{"a branch named origin/HEAD", true, []string{"branch", "origin/HEAD", "HEAD~1"}},
		{"a ref outside refs/ named origin/HEAD", true, []string{"update-ref", "origin/HEAD", "HEAD~1"}},
		{"a tag named origin/main with no remote", false, []string{"tag", "origin/main", "HEAD~1"}},
		{"a tag named main with no remote", false, []string{"tag", "main", "HEAD~1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := deliverRepo(t)
			gitT(t, root, "checkout", "-q", "-b", "feat")
			write(t, filepath.Join(root, "a", "a.go"), "package a\n\nvar X = 1\n")
			deliverCommit(t, root)
			write(t, filepath.Join(root, "a", "b.go"), "package a\n\nvar Y = 1\n")
			deliverCommit(t, root)
			if c.remote {
				gitT(t, root, "update-ref", "refs/remotes/origin/main", "main")
				gitT(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			}
			want, wantLabel, ok := ChangeBase(root)
			if !ok || want != deliverGit(t, root, "rev-parse", "main") {
				t.Fatalf("before: base %q (%s), ok %v", want, wantLabel, ok)
			}
			gitT(t, root, c.shadow...)
			got, label, ok := ChangeBase(root)
			if !ok || got != want || label != wantLabel {
				t.Errorf("after `git %v`: base %q (%s), want %q (%s)", c.shadow, got, label, want, wantLabel)
			}
		})
	}
}
