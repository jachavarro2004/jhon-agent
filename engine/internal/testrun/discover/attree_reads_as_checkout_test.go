package discover

// T316, the second look's B1: the invariant ProjectsAtCommit keeps. For
// every base, discovery over the tree it writes gives the same runnable
// projects as discovery over a real checkout of that commit (made by git,
// without submodule contents), or the base is unread: never "none" where
// the checkout says unknown or testable.

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// checkoutBases are the real files a case's link or submodule is put among.
var checkoutBases = []map[string]string{
	{"package.json": `{"name": "x"}` + "\n", "docs/a.md": "x\n"},
	{"pyproject.toml": "[project]\nname = \"x\"\n"},
	{"docs/index.md": "# Docs\n", "openspec/config.yaml": "schema: spec-driven\n"},
	{"web/package.json": `{"name": "web"}` + "\n", "svc/go.mod": "module example.com/svc\n", "svc/main.go": "package main\n"},
}

// checkoutDepths are the folders a case's entry goes under: the root, a plain
// folder, a test folder, a project's folder two deep.
var checkoutDepths = []string{"", "sub/", "tests/", "web/deep/"}

func TestACommitsTreeReadsAsItsCheckoutOrIsUnread(t *testing.T) {
	names := slices.Clone(namesRead)
	names = append(names, "tests", "__tests__", "a_test.go", "test_a.py", "a_test.py", "conftest.py", "a.test.js", "a.spec.ts", "x.py", "x.go", "x.rs", "x.js", "x.tsx", "README.md", "data")
	read, unread, cases := 0, 0, 0
	for i, name := range names {
		for k, kind := range []string{"link", "submodule"} {
			base := checkoutBases[(i+k)%len(checkoutBases)]
			entry := checkoutDepths[(i+2*k)%len(checkoutDepths)] + name
			if _, clash := base[entry]; clash || slices.ContainsFunc(keys(base), func(f string) bool { return strings.HasPrefix(f, entry+"/") }) {
				entry = "x/" + entry
			}
			cases++
			t.Run(kind+" "+entry, func(t *testing.T) {
				t.Setenv("TMPDIR", t.TempDir())
				var root, commit string
				if kind == "link" {
					root, commit = committedRepo(t, base, map[string]string{entry: "../../elsewhere"})
				} else {
					root = realTree(t, base)
					repoAt(t, root)
					gitIn(t, root, "update-index", "--add", "--cacheinfo", "160000,"+gitOut(t, root, "rev-parse", "HEAD")+","+entry)
					gitIn(t, root, "commit", "-qm", "sub")
					commit = gitOut(t, root, "rev-parse", "HEAD")
				}
				want := checkoutRunnable(t, root, commit)
				r, err := ProjectsAtCommit(root, commit)
				if err != nil {
					unread++
					if kind == "submodule" {
						t.Errorf("a submodule makes no tree unread: %v", err)
					}
					if !strings.Contains(err.Error(), "never followed") {
						t.Errorf("unread for another reason: %v", err)
					}
					return
				}
				read++
				if got := Runnable(r); !reflect.DeepEqual(got, want) {
					t.Errorf("reads runnable %v, a checkout %v", got, want)
				}
			})
		}
	}
	if cases < 20 || read == 0 || unread == 0 {
		t.Errorf("%d cases, %d read and %d unread: the table proves nothing", cases, read, unread)
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// A3 of the second look: a stale folder of another user's is left as it
// is (ownership read from the folder; tests stand in for another user).
func TestAStaleFolderOfAnotherUserIsLeft(t *testing.T) {
	root, commit := committedRepo(t, map[string]string{"docs/a.md": "x\n"}, nil)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	theirs := tmp + "/" + commitPrefix + "theirs"
	if err := os.MkdirAll(theirs, 0o755); err != nil {
		t.Fatal(err)
	}
	hour := time.Now().Add(-time.Hour)
	if err := os.Chtimes(theirs, hour, hour); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Lstat(theirs); !ownedByMe(st) {
		t.Fatal("ownedByMe does not read this user's folder as its")
	}
	owned = func(fi os.FileInfo) bool { return fi.Name() != commitPrefix+"theirs" && ownedByMe(fi) }
	t.Cleanup(func() { owned = ownedByMe })
	if _, err := ProjectsAtCommit(root, commit); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(theirs); err != nil {
		t.Errorf("another user's folder was removed: %v", err)
	}
}

// A2 of the second look: SIGHUP removes the folder as SIGTERM does.
func TestSIGHUPRemovesTheFolder(t *testing.T) {
	if os.Getenv("JHON_T316_CHILD") != "" {
		return
	}
	killedChild(t, syscall.SIGHUP)
}

// T316 second look (verifier probes): a commit's tree must read as a
// checkout of it would (a folder holding only a link or a submodule is
// still a folder; a submodule at a name discovery reads is a folder of
// that name), and a folder gone before discovery ends, by a signal the
// process had ignored or by a second run's stale removal, never reads as
// "no project".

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

func TestV2AFolderHoldingOnlyALinkIsStillAFolder(t *testing.T) {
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

func TestV2ASubmoduleIsAFolderOfItsName(t *testing.T) {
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
func TestV2AFolderGoneBeforeDiscoveryIsUnread(t *testing.T) {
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
func TestV2AnIgnoredSIGINTLeavesTheBaseRead(t *testing.T) {
	if os.Getenv("JHON_T316V2_CHILD") != "" {
		return
	}
	root, _ := committedRepo(t, map[string]string{"go.mod": "module x\n", "a_test.go": "package x\n"}, nil)
	c := exec.Command("/bin/sh", "-c", `trap "" INT; exec "$0" -test.run='^TestV2Child$'`, os.Args[0])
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

func TestV2Child(t *testing.T) {
	root := os.Getenv("JHON_T316V2_CHILD")
	if root == "" {
		t.Skip("run by TestV2AnIgnoredSIGINTLeavesTheBaseRead")
	}
	afterWrite = func(dir string) {
		os.Stdout.WriteString("DIR " + dir + "\n")
		time.Sleep(2 * time.Second)
	}
	r, err := ProjectsAtCommit(root, gitOut(t, root, "rev-parse", "HEAD"))
	fmt.Printf("RESULT err=%v runnable=%v\n", err, Runnable(r))
}
