package discover

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// gitOut is git's stdout in dir, as gitIn runs it.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// T316: ProjectsAtCommit discovers a commit's tree as a checkout of it
// would be, whatever the working tree holds now: the projects, their
// commands (the commit's LDD config included), a link, a submodule as an
// empty folder; git's attributes change nothing it sees. Runnable counts a
// project with a test command, a code check, or unknown testability.
func TestT316ProjectsAtCommitIsTheCommitsDiscovery(t *testing.T) {
	root := realTree(t, map[string]string{
		"web/package.json":     `{"name": "web", "scripts": {"test": "vitest"}}` + "\n",
		"py/pyproject.toml":    "[project]\nname = \"py\"\n",
		"py/app.py":            "X = 1\n",
		"opt/pyproject.toml":   "[project]\nname = \"opt\"\n",
		"opt/app.py":           "X = 1\n",
		"docs/package.json":    `{"name": "docs"}` + "\n",
		".gitattributes":       "* export-ignore\n",
		"openspec/config.yaml": "test_command_override:\n  opt: \"true\"\n",
	})
	if err := os.Symlink("web/package.json", filepath.Join(root, "link.json")); err != nil {
		t.Fatal(err)
	}
	repoAt(t, root)
	commit := gitOut(t, root, "rev-parse", "HEAD")
	// The working tree drops all of it afterwards.
	for _, p := range []string{"web", "py", "opt", "docs", "openspec", "link.json"} {
		if err := os.RemoveAll(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	if got := Runnable(mustProjects(t, root, "")); len(got) != 0 {
		t.Fatalf("the working tree: %v", got)
	}
	r := mustProjects(t, root, commit)
	if got, want := Runnable(r), []string{"opt", "py", "web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("runnable at the commit: %v, want %v", got, want)
	}
	if p := byResolved(r, "opt"); p.Command == nil || *p.Command != "true" {
		t.Errorf("opt's override from the commit's config: %+v", p)
	}
	if p := byResolved(r, "docs"); p.Testability != Exempt() {
		t.Errorf("docs: %+v", p)
	}
}

// A project in a subfolder of the repository is discovered from that
// folder at the commit; one the commit does not hold has no project.
func TestT316ProjectsAtCommitOfASubfolder(t *testing.T) {
	top := realTree(t, map[string]string{"svc/go.mod": "module example.com/svc\n", "svc/a/a_test.go": "package a\n", "other/go.mod": "module example.com/o\n"})
	repoAt(t, top)
	commit := gitOut(t, top, "rev-parse", "HEAD")
	if got := Runnable(mustProjects(t, filepath.Join(top, "svc"), commit)); !reflect.DeepEqual(got, []string{"."}) {
		t.Errorf("svc at the commit: %v", got)
	}
	if err := os.MkdirAll(filepath.Join(top, "new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := mustProjects(t, filepath.Join(top, "new"), commit); len(r.Projects) != 0 {
		t.Errorf("a folder the commit does not hold: %+v", r.Projects)
	}
	if _, err := ProjectsAtCommit(top, "0123456789abcdef0123456789abcdef01234567"); err == nil || !strings.Contains(err.Error(), "is not a commit of this repository") {
		t.Errorf("a commit the repository does not hold: %v", err)
	}
}

func mustProjects(t *testing.T, root, commit string) ResolvedProjects {
	t.Helper()
	if commit == "" {
		r, err := ProjectsFor(root)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r, err := ProjectsAtCommit(root, commit)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func byResolved(r ResolvedProjects, path string) ResolvedProject {
	for _, p := range r.Projects {
		if p.Path == path {
			return p
		}
	}
	return ResolvedProject{}
}
