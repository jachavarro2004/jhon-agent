package ldd

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
)

// unreadTree stands for discover.ProjectsAtCommit when git could not read
// the commit's tree, until the test ends.
func unreadTree(t *testing.T) {
	read := projectsAtCommit
	t.Cleanup(func() { projectsAtCommit = read })
	projectsAtCommit = func(string, string) (discover.ResolvedProjects, error) {
		return discover.ResolvedProjects{}, errors.New(`the tree of 0123456789ab: git could not read the folder "" in it`)
	}
}

// A sparse checkout's full run decides from HEAD's committed inventory: a
// git read that fails is incomplete evidence, never an ordinary checkout nor
// a tree with no project. The sparse setting's read is given as git answers
// it, so each outcome is the one under test.
func TestSparseHidesTellsAFailedReadFromAnAbsentOne(t *testing.T) {
	root := deliverRepo(t)
	write(t, filepath.Join(root, "a", "go.mod"), "module example.com/a\n")
	deliverCommit(t, root)
	sparse := root + "\x00config\x00--bool\x00core.sparseCheckout"
	for name, c := range map[string]struct {
		reads gitReads
		want  string
	}{
		"sparse setting unset":         {gitReads{sparse: {code: 1}}, `^$`},
		"sparse setting false":         {gitReads{sparse: {out: "false\n"}}, `^$`},
		"sparse setting unread":        {gitReads{sparse: {code: -1}}, `^git could not say whether this checkout is sparse \(core\.sparseCheckout\)`},
		"a project the checkout hides": {gitReads{sparse: {out: "true\n"}}, `^this checkout is sparse, and HEAD's committed tree has a with tests`},
	} {
		t.Run(name, func(t *testing.T) {
			if got := c.reads.sparseHides(root); !regexp.MustCompile(c.want).MatchString(got) {
				t.Errorf("got %q, want %s", got, c.want)
			}
		})
	}
	t.Run("HEAD's tree unread", func(t *testing.T) {
		unreadTree(t)
		want := regexp.MustCompile(`^this checkout is sparse, and HEAD's committed tree was not read \(the tree of 0123456789ab: git could not read the folder`)
		if got := (gitReads{sparse: {out: "true\n"}}).sparseHides(root); !want.MatchString(got) {
			t.Errorf("got %q", got)
		}
	})
}

// The change's base is read by the same reader: a base it could not read is
// recorded as unread, and said so, never taken as a base with no project.
func TestNoTestableAtRecordsABaseItCouldNotRead(t *testing.T) {
	root := deliverRepo(t)
	gitT(t, root, "checkout", "-q", "-b", "feat")
	write(t, filepath.Join(root, "notes.md"), "notes\n")
	deliverCommit(t, root)
	if n := NoTestableAt(root, nil); n.Base == "" || n.BaseUnread != "" {
		t.Fatalf("a base read: %+v", n)
	}
	unreadTree(t)
	n := NoTestableAt(root, nil)
	if n.Base != "" || !strings.Contains(n.BaseUnread, "git could not read the folder") {
		t.Fatalf("a base not read: %+v", n)
	}
	if said := NoTestableSaid(root, n); !strings.Contains(said, "the change's base was not read the same way") {
		t.Errorf("said: %q", said)
	}
}
