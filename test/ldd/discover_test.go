// Conformance tests for `jhon init [dir] [--json]`. The discovery rules
// themselves are unit-tested in internal/testrun/discover.
//
// `jhon init` is a read-only diagnostic: it reports what discovery finds.
// The init step is the only writer of openspec/config.yaml, so every case here also
// proves the tree is byte-for-byte unchanged afterwards.
//
// Fixture trees are built in temporary directories rather than committed: a
// nested repository needs its own `.git`, which git refuses to track, and
// node_modules/ is ignored by this repository.
package ldd

import (
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// ── the bounded scan (no declared membership) ───────────────────────────────

var scanned = map[string]string{
	"package.json":                  `{"name":"root","scripts":{"test":"node --test"}}`,
	"A/pyproject.toml":              "[project]\nname = \"a\"\n\n[tool.pytest.ini_options]\naddopts = \"-q\"\n",
	"B/Cargo.toml":                  "[package]\nname = \"b\"\n",
	"x/y/go.mod":                    "module example.com/y\n",
	"x/y/z/go.mod":                  "module example.com/z\n",    // three levels down: beyond the bound
	"C/requirements.txt":            "requests\n",                // not a supported marker
	"D/pyproject.toml":              "[project]\nname = \"d\"\n", // Python with no explicit pytest config
	"node_modules/dep/package.json": "{}",
	"vendor/lib/go.mod":             "module v\n",
	"dist/package.json":             "{}",
	"build/package.json":            "{}",
	"out/package.json":              "{}",
	"target/Cargo.toml":             "[package]\n",
	".cache/package.json":           "{}",
	"__pycache__/pyproject.toml":    "",
	".venv/pyproject.toml":          "",
	"venv/pyproject.toml":           "",
	"nested/.git":                   "gitdir: /elsewhere\n", // a nested repository boundary
	"nested/package.json":           "{}",
	"E/sub/.git/HEAD":               "ref: refs/heads/main\n",
	"E/sub/package.json":            "{}",
}

// ── the CLI ─────────────────────────────────────────────────────────────────

func TestInitJSONWritesNothing(t *testing.T) {
	t.Parallel()
	root := lddtest.Tree(t, scanned)
	before := lddtest.Snapshot(t, root, true)
	r := lddtest.JhonPlain(t, root, "init", root, "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	out := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, out["root"], root)
	var paths []any
	for _, p := range out["projects"].([]any) {
		paths = append(paths, p.(map[string]any)["path"])
	}
	lddtest.Equal(t, paths, []any{".", "A", "B", "D", "x/y"})
	lddtest.Equal(t, out["openspec_config"].(map[string]any)["exists"], false)
	lddtest.Equal(t, lddtest.Snapshot(t, root, true), before)
}

func TestInitHumanReportWritesNothing(t *testing.T) {
	t.Parallel()
	root := lddtest.Tree(t, scanned)
	before := lddtest.Snapshot(t, root, true)
	r := lddtest.JhonPlain(t, root, "init")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Match(t, r.Stdout, `workspace\s+\S+`)
	lddtest.Match(t, r.Stdout, `(?m)^\s+x/y\s+Go\s+go test \./\.\.\.`)
	lddtest.Match(t, r.Stdout, `openspec/config\.yaml\s+absent`)
	lddtest.Equal(t, lddtest.Snapshot(t, root, true), before)
}

func TestInitRefusesDryRun(t *testing.T) {
	t.Parallel()
	root := lddtest.Tree(t, map[string]string{"package.json": "{}"})
	before := lddtest.Snapshot(t, root, true)
	r := lddtest.JhonPlain(t, root, "init", "--dry-run")
	lddtest.Equal(t, r.Code, 2, r.Stdout)
	lddtest.Match(t, r.Stderr, `usage: jhon init`)
	lddtest.Equal(t, lddtest.Snapshot(t, root, true), before)
}

func TestInitCoverage(t *testing.T) {
	t.Parallel()
	root := lddtest.Tree(t, makefileWorkspace())
	r := lddtest.JhonPlain(t, root, "init", root, "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Keys(t, lddtest.Field(t, []byte(r.Stdout), "coverage")), []string{"covered", "command", "reason"})
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["coverage"].(map[string]any)["covered"], "unknown")
}

// ── testability ─────────────────────────────────────────────────────────────

func pytestMember(name string) string {
	return "[project]\nname = \"" + name + "\"\ndependencies = [\"pytest\"]\n\n[tool.pytest.ini_options]\ntestpaths = [\"tests\"]\n"
}

var uvExemptRoot = map[string]string{
	"pyproject.toml":           "[project]\nname = \"root\"\n\n[tool.uv.workspace]\nmembers = [\"libs/*\"]\n",
	"uv.lock":                  "version = 1\n",
	"README.md":                "workspace\n",
	"scripts/deploy.sh":        "#!/bin/sh\necho deploy\n",
	"libs/a/pyproject.toml":    pytestMember("a"),
	"libs/a/src/a/__init__.py": "",
	"libs/a/tests/test_a.py":   "def test_a():\n    assert True\n",
	"libs/b/pyproject.toml":    pytestMember("b"),
	"libs/b/b.py":              "",
	"libs/b/tests/test_b.py":   "def test_b():\n    assert True\n",
	".venv/lib/site.py":        "",
	"node_modules/x/index.js":  "",
}

func TestTestabilityVocabulary(t *testing.T) {
	t.Parallel()
	lddtest.Match(t, support.Read(t, support.Path("prose", "contracts", "vocabulary.yaml")),
		`(?m)^testability_state: \[testable, structurally_exempt, unknown\]$`)
}

func TestInitTestability(t *testing.T) {
	t.Parallel()
	root := lddtest.Tree(t, uvExemptRoot)
	out := lddtest.Object(t, lddtest.JhonPlain(t, root, "init", root, "--json").Stdout)
	var got [][]any
	for _, p := range out["projects"].([]any) {
		m := p.(map[string]any)
		got = append(got, []any{m["path"], m["testability"]})
	}
	lddtest.Equal(t, got, [][]any{{".", "structurally_exempt"}, {"libs/a", "testable"}, {"libs/b", "testable"}})
	lddtest.Match(t, lddtest.JhonPlain(t, root, "init", root).Stdout, `testability\s+structurally_exempt`)
}
