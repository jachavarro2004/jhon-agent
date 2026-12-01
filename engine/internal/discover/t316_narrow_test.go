package discover

// T316, the third look's A1 (a) and A3: a link discovery can never see
// leaves the base read (one under a folder discovery never enters, by its
// own skip list; `config.yaml` and `changes` anywhere but the layout's own
// paths; a folder named like a layout anywhere but the root), the base
// still reading as its checkout; and an unread reason is said in Jhon's
// words, never as a bare OS error.

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestT316ALinkDiscoveryNeverSeesLeavesTheBaseRead(t *testing.T) {
	for name, c := range map[string]struct {
		files, links map[string]string
		unread       bool
	}{
		"a manifest under node_modules":  {map[string]string{"package.json": `{"name": "x"}` + "\n"}, map[string]string{"node_modules/x/package.json": "../../../elsewhere"}, false},
		"a test folder under vendor":     {map[string]string{"go.mod": "module x\n", "x.go": "package x\n"}, map[string]string{"vendor/y/tests": ".."}, false},
		"a test file under build":        {map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n"}, map[string]string{"build/test_x.py": "../x.py"}, false},
		"config.yaml in docs":            {map[string]string{"docs/a.md": "x\n"}, map[string]string{"docs/config.yaml": "../a.md"}, false},
		"changes in docs":                {map[string]string{"docs/a.md": "x\n"}, map[string]string{"docs/changes": "."}, false},
		"a layout name in docs":          {map[string]string{"docs/a.md": "x\n"}, map[string]string{"docs/openspec": "."}, false},
		"a note inside openspec":         {map[string]string{"openspec/config.yaml": "schema: spec-driven\n"}, map[string]string{"openspec/notes.md": "config.yaml"}, false},
		"the layout's config":            {map[string]string{"docs/a.md": "x\n"}, map[string]string{"openspec/config.yaml": "../docs/a.md"}, true},
		"the layout's changes":           {map[string]string{"docs/a.md": "x\n"}, map[string]string{"openspec/changes": "../docs"}, true},
		"the layout folder":              {map[string]string{"docs/a.md": "x\n"}, map[string]string{"ldd": "docs"}, true},
		"a manifest outside a skip list": {map[string]string{"package.json": `{"name": "x"}` + "\n"}, map[string]string{"node_modulesx/package.json": "../elsewhere"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			root, commit := committedRepo(t, c.files, c.links)
			t.Setenv("TMPDIR", t.TempDir())
			want, cerr := checkoutOf(t, root, commit)
			r, err := ProjectsAtCommit(root, commit)
			switch {
			case cerr != nil && err == nil:
				t.Errorf("read, where a checkout cannot be discovered (%v)", cerr)
			case c.unread && err == nil:
				t.Errorf("read: %v", Runnable(r))
			case !c.unread && err != nil:
				t.Errorf("unread: %v", err)
			case err == nil && !reflect.DeepEqual(Runnable(r), want):
				t.Errorf("reads runnable %v, a checkout %v", Runnable(r), want)
			}
			var link *LinkError
			if c.unread && (!errors.As(err, &link) || link.Path == "") {
				t.Errorf("not a link's refusal: %v", err)
			}
		})
	}
}

// The generator again, with the shapes the narrowing reads: links under
// discovery's skip list, `config.yaml`, `changes` and layout names at and
// off the layout's own paths, a dotfiles-style tree. Every base reads as
// its checkout or is unread.
func TestT316NarrowedLinksStillReadAsTheCheckout(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	folders := []string{"", "node_modules", "node_modules/x", "vendor", "build", "docs", "openspec", "ldd", "openspec/changes", ".local/bin", "a", "tests", "x/changes", "src"}
	linkNames := []string{"config.yaml", "changes", "openspec", "ldd", "package.json", "go.mod", "tests", "__tests__", "backup.py", "x_test.go", "README.md", "latest"}
	files := map[string][]string{
		"package.json":         {`{"name": "x"}`, `{"name": "x", "scripts": {"test": "true"}}`},
		"go.mod":               {"module x\n"},
		"pyproject.toml":       {"[project]\nname = \"x\"\n"},
		"x.py":                 {"\n"},
		"test_x.py":            {"\n"},
		"a.md":                 {"x\n"},
		"openspec/config.yaml": {"schema: spec-driven\n", "test_command_override:\n  .: \"true\"\n"},
	}
	fileNames := slices.Sorted(func(yield func(string) bool) {
		for n := range files {
			if !yield(n) {
				return
			}
		}
	})
	r := rand.New(rand.NewPCG(3163, 2026))
	t.Setenv("TMPDIR", t.TempDir())
	read, unread := 0, 0
	for i := range 120 {
		fs, ls := map[string]string{}, map[string]string{}
		taken := func(p string) bool {
			for _, m := range []map[string]string{fs, ls} {
				for q := range m {
					if q == p || strings.HasPrefix(q, p+"/") || strings.HasPrefix(p, q+"/") {
						return true
					}
				}
			}
			return false
		}
		for range 1 + r.IntN(4) {
			n := fileNames[r.IntN(len(fileNames))]
			p := n
			if !strings.Contains(n, "/") && r.IntN(2) == 0 {
				p = path.Join(folders[r.IntN(len(folders))], n)
			}
			if !taken(p) {
				fs[p] = files[n][r.IntN(len(files[n]))]
			}
		}
		for range 1 + r.IntN(3) {
			p := path.Join(folders[r.IntN(len(folders))], linkNames[r.IntN(len(linkNames))])
			if !taken(p) {
				ls[p] = []string{"..", "../../outside", "nope", "."}[r.IntN(4)]
			}
		}
		root, commit := committedRepo(t, fs, ls)
		want, cerr := checkoutOf(t, root, commit)
		got, err := ProjectsAtCommit(root, commit)
		if err != nil {
			unread++
			continue
		}
		if cerr != nil {
			t.Errorf("base %d: files %v links %v: read, where a checkout cannot be discovered (%v)", i, fs, ls, cerr)
			continue
		}
		read++
		if g := Runnable(got); !reflect.DeepEqual(g, want) {
			t.Errorf("base %d: files %v links %v: reads runnable %v, a checkout %v", i, fs, ls, g, want)
		}
	}
	if read < 20 || unread < 10 {
		t.Errorf("the generation proves too little: %d read, %d unread", read, unread)
	}
	t.Logf("%d read, %d unread", read, unread)
}

// A3: a copy that went away is said so, the OS's words at most after it in
// parentheses; never a bare OS error.
func TestT316AnUnreadReasonIsInJhonsWords(t *testing.T) {
	for name, hook := range map[string]func(){
		"gone before discovery": func() { afterWrite = func(dir string) { os.RemoveAll(dir) } },
		"gone while written":    func() { onEntry = func(i int) { removeCopies() } },
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"go.mod": "module x\n"}
			for i := range 40 {
				files[fmt.Sprintf("d%02d/a_test.go", i)] = "package x\n"
			}
			root, commit := committedRepo(t, files, nil)
			t.Setenv("TMPDIR", t.TempDir())
			hook()
			t.Cleanup(func() { afterWrite, onEntry = nil, nil })
			_, err := ProjectsAtCommit(root, commit)
			if err == nil || !strings.HasPrefix(err.Error(), "the tree of "+commit[:12]+": its copy went away while it was read") {
				t.Errorf("err %v", err)
			}
		})
	}
}

// checkoutOf is Runnable of ProjectsFor on a real checkout of commit, or
// the error discovery gives there (a link where the LDD config is).
func checkoutOf(t *testing.T, root, commit string) ([]string, error) {
	t.Helper()
	co := path.Join(t.TempDir(), "co")
	gitIn(t, path.Dir(co), "clone", "-q", root, co)
	gitIn(t, co, "checkout", "-q", commit)
	r, err := ProjectsFor(co)
	return Runnable(r), err
}

// removeCopies removes the folders ProjectsAtCommit writes in TMPDIR.
func removeCopies() {
	es, _ := os.ReadDir(os.TempDir())
	for _, e := range es {
		if strings.HasPrefix(e.Name(), commitPrefix) {
			os.RemoveAll(path.Join(os.TempDir(), e.Name()))
		}
	}
}
