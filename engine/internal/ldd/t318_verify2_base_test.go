package ldd

import (
	"path/filepath"
	"strings"
	"testing"
)

// T318 second look (verifier, /var/tmp/t318v/r2 state s16, v16b, v16c): a
// default ref that shares no commit with HEAD must not hide the base an
// earlier default ref names. On 4b88d43 baseOf skipped such a ref; the
// candidate returns "cannot be named" at the first one, so a repository
// whose host keeps an unrelated master beside main (or a local unrelated
// master) reads every new branch with no commit of its own, and the default
// branch itself, as "base none", with a fix that does not apply.
func TestT318VerifyUnrelatedLaterDefaultRefKeepsTheBase(t *testing.T) {
	for _, remote := range []bool{false, true} {
		root := deliverRepo(t)
		gitT(t, root, "checkout", "-q", "--orphan", "old")
		write(t, filepath.Join(root, "a", "a.go"), "package a\n\nvar Old = 1\n")
		deliverCommit(t, root)
		old := deliverGit(t, root, "rev-parse", "HEAD")
		gitT(t, root, "checkout", "-q", "-f", "main")
		if remote {
			gitT(t, root, "update-ref", "refs/remotes/origin/main", "main")
			gitT(t, root, "update-ref", "refs/remotes/origin/master", old)
			gitT(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		} else {
			gitT(t, root, "update-ref", "refs/heads/master", old)
		}
		for _, branch := range []string{"", "feat"} {
			if branch != "" {
				gitT(t, root, "checkout", "-q", "-b", branch)
			}
			write(t, filepath.Join(root, "a", "a.go"), "package a\n\nvar X = 1\n")
			if _, label, ok := ChangeBase(root); !ok {
				t.Errorf("remote %v, branch %q: no base (label %q); 4b88d43 read HEAD", remote, branch, label)
			}
			if why := BaseUnreadable(root); why != "" {
				t.Errorf("remote %v, branch %q: BaseUnreadable %q", remote, branch, why)
			}
			r, err := RiskOf(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			named := false
			for _, x := range r.Reasons {
				named = named || x.File == "a/a.go"
			}
			if !named || strings.Contains(r.Base, "none") || r.Base == "" {
				t.Errorf("remote %v, branch %q: risk %+v", remote, branch, r)
			}
		}
	}
}
