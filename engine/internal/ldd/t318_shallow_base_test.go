package ldd

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// T318 B1: where a default branch's ref exists and git finds no merge base
// of it and HEAD (a shallow repository, histories that share no commit),
// the change's base is not HEAD and the change is not empty: risk says it
// cannot name the base and why, delivery refuses with what clears it, and
// ChangeBase names none. A repository its owner cloned shallow (a CI
// checkout) gets the refusal that names the fix, not a verdict.
func TestT318ShallowCloneNamesTheFix(t *testing.T) {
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
func TestT318UnrelatedHistoryReadsAsBefore(t *testing.T) {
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
