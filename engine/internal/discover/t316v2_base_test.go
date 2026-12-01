package discover

// T316 second look (verifier probes): a commit's tree must read as a
// checkout of it would (a folder holding only a link or a submodule is
// still a folder; a submodule at a name discovery reads is a folder of
// that name), and a folder gone before discovery ends, by a signal the
// process had ignored or by a second run's stale removal, never reads as
// "no project".

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// checkoutRunnable is Runnable of ProjectsFor on a real checkout of commit.
func checkoutRunnable(t *testing.T, root, commit string) []string {
	t.Helper()
	co := filepath.Join(t.TempDir(), "co")
	gitIn(t, filepath.Dir(co), "clone", "-q", root, co)
	gitIn(t, co, "checkout", "-q", commit)
	r, err := ProjectsFor(co)
	if err != nil {
		t.Fatal(err)
	}
	return Runnable(r)
}

// atCommitMatchesCheckout: ProjectsAtCommit's Runnable equals a checkout's, or the tree is unread.
func atCommitMatchesCheckout(t *testing.T, root, commit string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	want := checkoutRunnable(t, root, commit)
	r, err := ProjectsAtCommit(root, commit)
	if err != nil {
		return // unread: refused, never "none"
	}
	if got := Runnable(r); !reflect.DeepEqual(got, want) {
		t.Errorf("the commit's tree reads runnable %v, a checkout of it %v", got, want)
	}
}

func TestT316V2AFolderHoldingOnlyALinkIsStillAFolder(t *testing.T) {
	for name, c := range map[string]struct{ files, links map[string]string }{
		"node __tests__/ holding a link": {map[string]string{"package.json": `{"name": "x"}` + "\n"}, map[string]string{"__tests__/fixtures": "../../shared"}},
		"python tests/ holding a link":   {map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n"}, map[string]string{"tests/data": "../docs"}},
	} {
		t.Run(name, func(t *testing.T) {
			root, commit := committedRepo(t, c.files, c.links)
			atCommitMatchesCheckout(t, root, commit)
		})
	}
}

func TestT316V2ASubmoduleIsAFolderOfItsName(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		sub   string
	}{
		"__tests__ of an exempt package": {map[string]string{"package.json": `{"name": "x"}` + "\n"}, "__tests__"},
		"tests/fixtures of a pyproject":  {map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n"}, "tests/fixtures"},
		"go.mod":                         {map[string]string{"docs/a.md": "x\n"}, "go.mod"},
	} {
		t.Run(name, func(t *testing.T) {
			root := realTree(t, c.files)
			repoAt(t, root)
			gitIn(t, root, "update-index", "--add", "--cacheinfo", "160000,"+gitOut(t, root, "rev-parse", "HEAD")+","+c.sub)
			gitIn(t, root, "commit", "-qm", "sub")
			atCommitMatchesCheckout(t, root, gitOut(t, root, "rev-parse", "HEAD"))
		})
	}
}

// A folder removed after it was written (a second run's removeStale after
// staleAfter, a handler's removal) is never discovered as an empty tree.
func TestT316V2AFolderGoneBeforeDiscoveryIsUnread(t *testing.T) {
	root, commit := committedRepo(t, map[string]string{"go.mod": "module x\n", "a_test.go": "package x\n"}, nil)
	t.Setenv("TMPDIR", t.TempDir())
	afterWrite = func(dir string) { _ = os.RemoveAll(dir) }
	t.Cleanup(func() { afterWrite = nil })
	r, err := ProjectsAtCommit(root, commit)
	if err == nil && len(Runnable(r)) == 0 {
		t.Errorf("a base with go.mod and tests reads as no project once its folder is gone: %+v", r)
	}
}

// A run started with SIGINT ignored (a background job of a script) that
// receives SIGINT: the signal is not to end it, so its base must still be
// read, or be unread; never "no project".
func TestT316V2AnIgnoredSIGINTLeavesTheBaseRead(t *testing.T) {
	if os.Getenv("JHON_T316V2_CHILD") != "" {
		return
	}
	root, _ := committedRepo(t, map[string]string{"go.mod": "module x\n", "a_test.go": "package x\n"}, nil)
	c := exec.Command("/bin/sh", "-c", `trap "" INT; exec "$0" -test.run='^TestT316V2Child$'`, os.Args[0])
	c.Env = append(os.Environ(), "JHON_T316V2_CHILD="+root, "TMPDIR="+t.TempDir())
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	s := bufio.NewScanner(out)
	result := ""
	for s.Scan() {
		if strings.HasPrefix(s.Text(), "DIR ") {
			_ = c.Process.Signal(syscall.SIGINT)
		}
		if r, ok := strings.CutPrefix(s.Text(), "RESULT "); ok {
			result = r
		}
	}
	_ = c.Wait()
	if result == "err=<nil> runnable=[]" {
		t.Errorf("SIGINT, ignored at start, removed the folder and the run went on to read the base as no project: %s", result)
	}
}

func TestT316V2Child(t *testing.T) {
	root := os.Getenv("JHON_T316V2_CHILD")
	if root == "" {
		t.Skip("run by TestT316V2AnIgnoredSIGINTLeavesTheBaseRead")
	}
	afterWrite = func(dir string) {
		os.Stdout.WriteString("DIR " + dir + "\n")
		time.Sleep(2 * time.Second)
	}
	r, err := ProjectsAtCommit(root, gitOut(t, root, "rev-parse", "HEAD"))
	fmt.Printf("RESULT err=%v runnable=%v\n", err, Runnable(r))
}
