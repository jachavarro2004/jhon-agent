package discover

import (
	"strings"
	"testing"
)

// A commit's tree is read from the project's folder in it: git's plain
// answer that the commit holds no such folder is no project, and any other
// failure to read it is a tree not read, never no project. The answers are
// given as git gives them; a folder the commit really does not hold is
// TestProjectsAtCommitOfASubfolder's.
func TestProjectsAtCommitTellsAnAbsentFolderFromAnUnreadOne(t *testing.T) {
	top := realTree(t, map[string]string{"svc/go.mod": "module example.com/svc\n", "svc/a/a_test.go": "package a\n"})
	repoAt(t, top)
	commit := gitOut(t, top, "rev-parse", "HEAD")
	read := subtreeRead
	t.Cleanup(func() { subtreeRead = read })
	for name, code := range map[string]int{"no such folder": 1, "git failed": -1} {
		t.Run(name, func(t *testing.T) {
			subtreeRead = func(string, string) (string, int) { return "", code }
			r, err := ProjectsAtCommit(top, commit)
			switch {
			case code == 1 && (err != nil || len(r.Projects) != 0):
				t.Errorf("an absent folder: %+v, %v", r.Projects, err)
			case code != 1 && (err == nil || !strings.Contains(err.Error(), "git could not read the folder")):
				t.Errorf("a failed read: %+v, %v", r.Projects, err)
			}
		})
	}
	subtreeRead = read
	if got := Runnable(mustProjects(t, top, commit)); len(got) != 1 {
		t.Errorf("the folder read as git gives it: %v", got)
	}
}
