package discover

// T316, third look: the invariant of ProjectsAtCommit by generation. For
// every generated base (files, folders, links to files, folders, outside,
// dangling or themselves, submodules; depths 0-4; names discovery reads,
// counts or walks and near misses), the runnable projects of the tree it
// writes equal those of a real clone + checkout of the commit, or the base
// is unread. Fixed seed: the same bases every run.

import (
	"fmt"
	"math/rand/v2"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

var generatedFolders = []string{"src", "lib", "test", "tests", "Tests", "__tests__", "__tests__x", "spec", "e2e", "src/test/java", "pkg", "pkgs/a", "web", "a", "docs", "node_modules/.bin", "vendor", "openspec", "openspec/changes/v", "shared"}

var generatedFiles = map[string][]string{
	"package.json": {
		`{"name": "x"}`,
		`{"name": "x", "scripts": {"test": "vitest"}}`,
		`{"name": "x", "scripts": {"test": "echo \"Error: no test specified\" && exit 1"}}`,
		`{"name": "x", "scripts": {"lint": "eslint ."}}`,
		`{"name": "x", "workspaces": ["pkgs/*", "web"]}`,
		`{"name": "x", "workspaces": {"packages": ["a", "shared"]}}`,
		`{"name": "x", "devDependencies": {"nx": "1"}}`,
	},
	"pnpm-workspace.yaml": {"packages:\n  - 'pkgs/*'\n  - web\n", "packages:\n  - a\n"},
	"go.mod":              {"module example.com/x\n"},
	"go.work":             {"go 1.22\nuse ./a\n"},
	"Cargo.toml":          {"[package]\nname = \"x\"\n", "[workspace]\nmembers = [\"a\", \"pkgs/*\"]\n"},
	"pyproject.toml": {
		"[project]\nname = \"x\"\n",
		"[project]\nname = \"x\"\n[tool.pytest.ini_options]\n",
		"[project]\nname = \"x\"\n[tool.ruff]\n",
		"[project]\nname = \"x\"\n[tool.uv.workspace]\nmembers = [\"a\", \"pkgs/*\"]\n",
	},
	"setup.cfg":        {"[tool:pytest]\n", "[metadata]\n"},
	"pytest.ini":       {"[pytest]\n"},
	"tox.ini":          {"[pytest]\n", "[tox]\n"},
	"conftest.py":      {"\n"},
	"jest.config.js":   {"module.exports = {}\n"},
	"vitest.config.ts": {"export default {}\n"},
	"tests.py":         {"\n"},
	"test_x.py":        {"\n"},
	"x_test.go":        {"package x\n"},
	"x.test.ts":        {"\n"},
	"a.spec.js":        {"\n"},
	"main.go":          {"package main\n"},
	"app.py":           {"\n"},
	"lib.rs":           {"\n"},
	"README.md":        {"# x\n"},
	"latest":           {"v2\n"},
	"data.json":        {"{}\n"},
	"Makefile":         {"test:\n\ttrue\n"},
	"uv.lock":          {"version = 1\n"},
	"poetry.lock":      {"\n"},
	"ruff.toml":        {"\n"},
	"nx.json":          {"{}\n"},
	"config.yaml":      {"schema: spec-driven\n", "schema: spec-driven\ntest_command_override:\n  .: \"make test\"\n  web: \"true\"\n  a: \"true\"\n"},
	"tasks.md":         {"- [x] done\n"},
}

// generatedLinkNames are names a link takes: read or counted, and near misses.
var generatedLinkNames = []string{"latest", "lib", "src", "test", "tests", "Tests", "__tests__", "__tests__x", "spec", "e2e", "data", "current", "x_test.go", "test_x.py", "a.test.ts", "a.spec.js", "tests.py", "conftest.py", "package.json", "go.mod", "go.work", "jest.config.js", "README.md", ".bashrc", "init.lua", "prettier", "shared"}

func TestVGeneratedBasesReadAsTheirCheckoutOrAreUnread(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	r := rand.New(rand.NewPCG(316, 2026))
	t.Setenv("TMPDIR", t.TempDir())
	fileNames := make([]string, 0, len(generatedFiles))
	for n := range generatedFiles {
		fileNames = append(fileNames, n)
	}
	sort.Strings(fileNames)
	const n = 320
	read, unread, emptyRead, linkRead, nonEmptyWant := 0, 0, 0, 0, 0
	reasons := map[string]int{}
	for i := range n {
		files := map[string]string{}
		links := map[string]string{}
		var subs []string
		taken := func(p string) bool {
			for _, m := range []map[string]string{files, links} {
				for q := range m {
					if q == p || strings.HasPrefix(q, p+"/") || strings.HasPrefix(p, q+"/") {
						return true
					}
				}
			}
			for _, q := range subs {
				if q == p || strings.HasPrefix(q, p+"/") || strings.HasPrefix(p, q+"/") {
					return true
				}
			}
			return false
		}
		dirOf := func() string {
			d := ""
			for range r.IntN(5) {
				d = path.Join(d, generatedFolders[r.IntN(len(generatedFolders))])
			}
			if strings.Count(d, "/") > 4 {
				d = strings.Join(strings.Split(d, "/")[:4], "/")
			}
			return d
		}
		for range 2 + r.IntN(8) {
			name := fileNames[r.IntN(len(fileNames))]
			p := path.Join(dirOf(), name)
			if r.IntN(3) == 0 {
				p = name
			}
			if !taken(p) {
				vs := generatedFiles[name]
				files[p] = vs[r.IntN(len(vs))] + "\n"
			}
		}
		for range r.IntN(4) {
			p := path.Join(dirOf(), generatedLinkNames[r.IntN(len(generatedLinkNames))])
			if taken(p) {
				continue
			}
			var target string
			switch k := r.IntN(7); {
			case k <= 1 && len(files) > 0:
				fs := slices.Sorted(func(yield func(string) bool) {
					for f := range files {
						if !yield(f) {
							return
						}
					}
				})
				f := fs[r.IntN(len(fs))]
				if k == 1 {
					f = path.Dir(f)
				}
				rel, _ := filepath.Rel(path.Dir(p), f)
				target = rel
			case k == 2:
				target = "../../../outside"
			case k == 3:
				target = "/tmp"
			case k == 4:
				target = "nope"
			case k == 5:
				target = path.Base(p)
			default:
				target = "."
			}
			links[p] = target
		}
		for range r.IntN(2) {
			p := path.Join(dirOf(), generatedLinkNames[r.IntN(len(generatedLinkNames))])
			if !taken(p) {
				subs = append(subs, p)
			}
		}
		desc := fmt.Sprintf("base %d: files %v links %v submodules %v", i, files, links, subs)
		root, commit := committedRepo(t, files, links)
		if len(subs) > 0 {
			head := gitOut(t, root, "rev-parse", "HEAD")
			for _, s := range subs {
				gitIn(t, root, "update-index", "--add", "--cacheinfo", "160000,"+head+","+s)
			}
			gitIn(t, root, "commit", "-qm", "sub")
			commit = gitOut(t, root, "rev-parse", "HEAD")
		}
		want := checkoutRunnable(t, root, commit)
		if len(want) > 0 {
			nonEmptyWant++
		}
		got, err := ProjectsAtCommit(root, commit)
		if err != nil {
			unread++
			reason := err.Error()
			if i := strings.Index(reason, ": "); i >= 0 {
				reason = reason[i+2:]
			}
			if j := strings.Index(reason, "\""); j >= 0 {
				reason = reason[:j]
			}
			reasons[reason]++
			continue
		}
		read++
		if len(links) > 0 {
			linkRead++
		}
		g := Runnable(got)
		if len(g) == 0 {
			emptyRead++
		}
		if !reflect.DeepEqual(g, want) {
			t.Errorf("%s\n  the tree reads runnable %v, a checkout %v", desc, g, want)
		}
	}
	t.Logf("%d bases: %d read (%d with links, %d none runnable), %d unread; checkout non-empty %d; unread reasons %v", n, read, linkRead, emptyRead, unread, nonEmptyWant, reasons)
	if read < n/3 || linkRead < 20 || unread == 0 || emptyRead == 0 {
		t.Errorf("the generation proves too little: %d read, %d with links, %d none, %d unread", read, linkRead, emptyRead, unread)
	}
}
