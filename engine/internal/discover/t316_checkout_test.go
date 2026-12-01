package discover

// T316, the second look's B1: the invariant ProjectsAtCommit keeps. For
// every base, discovery over the tree it writes gives the same runnable
// projects as discovery over a real checkout of that commit (made by git,
// without submodule contents), or the base is unread: never "none" where
// the checkout says unknown or testable.

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// t316Bases are the real files a case's link or submodule is put among.
var t316Bases = []map[string]string{
	{"package.json": `{"name": "x"}` + "\n", "docs/a.md": "x\n"},
	{"pyproject.toml": "[project]\nname = \"x\"\n"},
	{"docs/index.md": "# Docs\n", "openspec/config.yaml": "schema: spec-driven\n"},
	{"web/package.json": `{"name": "web"}` + "\n", "svc/go.mod": "module example.com/svc\n", "svc/main.go": "package main\n"},
}

// t316Depths are the folders a case's entry goes under: the root, a plain
// folder, a test folder, a project's folder two deep.
var t316Depths = []string{"", "sub/", "tests/", "web/deep/"}

func TestT316ACommitsTreeReadsAsItsCheckoutOrIsUnread(t *testing.T) {
	names := slices.Clone(namesRead)
	names = append(names, "tests", "__tests__", "a_test.go", "test_a.py", "a_test.py", "conftest.py", "a.test.js", "a.spec.ts", "x.py", "x.go", "x.rs", "x.js", "x.tsx", "README.md", "data")
	read, unread, cases := 0, 0, 0
	for i, name := range names {
		for k, kind := range []string{"link", "submodule"} {
			base := t316Bases[(i+k)%len(t316Bases)]
			entry := t316Depths[(i+2*k)%len(t316Depths)] + name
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
func TestT316AStaleFolderOfAnotherUserIsLeft(t *testing.T) {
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
func TestT316SIGHUPRemovesTheFolder(t *testing.T) {
	if os.Getenv("JHON_T316_CHILD") != "" {
		return
	}
	killedChild(t, syscall.SIGHUP)
}
