package ldd

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// T318: the base is read from the default branch's refs by their full
// names. A short name such as origin/main is ambiguous to git, which
// prefers $GIT_DIR/origin/main, refs/tags/origin/main and
// refs/heads/origin/main to refs/remotes/origin/main (and refs/tags/main to
// refs/heads/main), so an agent's `git tag origin/main <commit>` or
// `git branch origin/HEAD <commit>`, lines no gate judges, moved the base.
func TestBaseReadsTheDefaultRefsByFullName(t *testing.T) {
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

// T318 B1: where a default branch's ref exists and git finds no merge base
// of it and HEAD (a shallow repository, histories that share no commit),
// the change's base is not HEAD and the change is not empty: risk says it
// cannot name the base and why, delivery refuses with what clears it, and
// ChangeBase names none. A repository its owner cloned shallow (a CI
// checkout) gets the refusal that names the fix, not a verdict.
func TestShallowCloneNamesTheFix(t *testing.T) {
	src := deliverRepo(t)
	gitT(t, src, "checkout", "-q", "-b", "feat")
	write(t, filepath.Join(src, "a", "a.go"), "package a\n\nvar X = 1\n")
	deliverCommit(t, src)
	scratch, _ := filepath.EvalSymlinks(t.TempDir())
	bare := filepath.Join(scratch, "origin.git")
	gitT(t, scratch, "clone", "-q", "--bare", src, bare)
	gitT(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
	ci := filepath.Join(scratch, "ci")
	gitT(t, scratch, "clone", "-q", "--depth=1", "--no-single-branch", "file://"+bare, ci)
	gitT(t, ci, "checkout", "-q", "feat")
	if s := deliverGit(t, ci, "rev-parse", "--is-shallow-repository"); s != "true" {
		t.Fatalf("the clone is not shallow: %q", s)
	}
	const fix = "`git fetch --unshallow origin`"
	if _, label, ok := ChangeBase(ci); ok {
		t.Errorf("a base was named: %q", label)
	}
	r, err := RiskOf(ci, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Tier != High || len(r.Reasons) != 1 || !strings.Contains(r.Reasons[0].Why, "the change's base cannot be named: the repository is shallow") || !strings.Contains(r.Reasons[0].Why, fix) {
		t.Errorf("risk: %+v", r)
	}
	c := deliverRun(t, ci)
	if c.Ready || !deliverReason(c, regexp.QuoteMeta(fix)) {
		t.Errorf("delivery: ready %v, reasons %q", c.Ready, c.Reasons)
	}
	if why := BaseUnreadable(ci); !strings.Contains(why, fix) {
		t.Errorf("BaseUnreadable: %q", why)
	}
	if fixLine := BaseFix(ci); fixLine != "git fetch --unshallow origin" {
		t.Errorf("BaseFix: %q", fixLine)
	}
	// status: the reason is the first note, the fix the command, and the
	// next step is not apply (nor archive).
	name := deliverChange
	s, err := StatusOf(ci, &name)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Notes) == 0 || !strings.Contains(s.Notes[0], fix) || s.Command != "git fetch --unshallow origin" || s.Next == "apply" || s.Next == "archive" {
		t.Errorf("status: next %q, command %q, notes %q", s.Next, s.Command, s.Notes)
	}
	// Deepened, the base is read again.
	gitT(t, ci, "fetch", "-q", "--unshallow", "origin")
	if _, label, ok := ChangeBase(ci); !ok || label != "origin/HEAD" {
		t.Errorf("after --unshallow: %q, %v", label, ok)
	}
	if why := BaseUnreadable(ci); why != "" {
		t.Errorf("after --unshallow: %q", why)
	}
}

// T318 B1 (second look): in a repository that is not shallow, a history
// that shares no commit with the default branch (an orphan branch such as
// gh-pages) reads as it always did: a default ref with no merge base is
// skipped and the base is HEAD. No refusal, no new base.
func TestUnrelatedHistoryReadsAsBefore(t *testing.T) {
	root := deliverRepo(t)
	gitT(t, root, "checkout", "-q", "--orphan", "other")
	write(t, filepath.Join(root, "a", "a.go"), "package a\n\nvar Y = 2\n")
	deliverCommit(t, root)
	if _, label, ok := ChangeBase(root); !ok || label != "HEAD" {
		t.Errorf("orphan: %q, %v", label, ok)
	}
	if why := BaseUnreadable(root); why != "" {
		t.Errorf("orphan: BaseUnreadable %q", why)
	}
	if r, _ := RiskOf(root, nil); r.Base != "HEAD" || r.Tier != Passive {
		t.Errorf("orphan: risk %+v", r)
	}
	gitT(t, root, "checkout", "-q", "main")
	if _, label, ok := ChangeBase(root); !ok || label != "HEAD" {
		t.Errorf("on main: %q, %v", label, ok)
	}
}

// T318 second look (verifier, /var/tmp/t318v/r2 state s16, v16b, v16c): a
// default ref that shares no commit with HEAD must not hide the base an
// earlier default ref names. On 4b88d43 baseOf skipped such a ref; the
// candidate returns "cannot be named" at the first one, so a repository
// whose host keeps an unrelated master beside main (or a local unrelated
// master) reads every new branch with no commit of its own, and the default
// branch itself, as "base none", with a fix that does not apply.
func TestVerifyUnrelatedLaterDefaultRefKeepsTheBase(t *testing.T) {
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
