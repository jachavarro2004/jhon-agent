package execution

import (
	"maps"
	"path/filepath"
	"reflect"
	"testing"
)

// services is a repository of three Python projects, svc_a, svc_b and
// svc_c, each with its own src package, its own tests package with a
// same-named helper (tests/integration/_helper.py) and same-named test
// modules that import it by the project-relative module path, as pytest's
// rootdir import finds it; extra adds files ("" leaves one out). Committed
// and tagged base.
func services(t *testing.T, extra map[string]string) string {
	t.Helper()
	files := map[string]string{}
	for _, s := range []string{"svc_a", "svc_b", "svc_c"} {
		maps.Copy(files, map[string]string{
			s + "/pyproject.toml":                          "[project]\nname = \"" + s + "\"\n",
			s + "/src/" + s + "/__init__.py":               "",
			s + "/src/" + s + "/core.py":                   "VALUE = 1\n",
			s + "/tests/__init__.py":                       "",
			s + "/tests/integration/__init__.py":           "",
			s + "/tests/integration/_helper.py":            "def x():\n    return 1\n",
			s + "/tests/integration/test_props.py":         "from tests.integration._helper import x\n\n\ndef seed():\n    return x()\n\n\ndef test_props():\n    assert seed()\n",
			s + "/tests/integration/test_flow.py":          "from tests.integration._helper import x\nfrom tests.integration.test_props import seed\n\n\ndef test_flow():\n    assert x() == seed()\n",
			s + "/tests/unit/test_core.py":                 "from " + s + ".core import VALUE\n\n\ndef test_value():\n    assert VALUE\n",
			s + "/tests/unit/__init__.py":                  "",
			s + "/tests/integration/migration/conftest.py": "",
		})
	}
	files["README.md"] = "# services\n"
	for f, src := range extra {
		if src == "" {
			delete(files, f)
		} else {
			files[f] = src
		}
	}
	root := tempDir(t)
	for f, src := range files {
		write(t, filepath.Join(root, f), src)
	}
	gitT(t, root, "init", "-q")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "base")
	gitT(t, root, "tag", "base")
	return root
}

var svcs = []string{"svc_a", "svc_b", "svc_c"}

// T291 (L70): a module path a test imports resolves inside the test's own
// project first. Each service imports its own tests/integration/_helper.py
// and its own test_props.py as `tests.integration.…`, so a change to svc_a's
// helper, its same-named test module and a source file selects svc_a only.
func TestSelectAffectedResolvesAnImportInItsOwnProject(t *testing.T) {
	root := services(t, nil)
	write(t, filepath.Join(root, "svc_a/tests/integration/_helper.py"), "def x():\n    return 2\n")
	write(t, filepath.Join(root, "svc_a/tests/integration/test_props.py"), "from tests.integration._helper import x\n\n\ndef seed():\n    return x() + 1\n\n\ndef test_props():\n    assert seed()\n")
	write(t, filepath.Join(root, "svc_a/src/svc_a/core.py"), "VALUE = 2\n")
	s, msg, err := SelectAffected(root, "base", svcs, svcs, nil)
	want := Selection{Affected, []Selected{{"svc_a", "changed: svc_a/src/svc_a/core.py, svc_a/tests/integration/_helper.py, svc_a/tests/integration/test_props.py"}}, []string{}}
	if msg != "" || err != nil || !reflect.DeepEqual(s, want) {
		t.Errorf("a change inside svc_a selects:\n %+v, %q, %v\nwant\n %+v", s, msg, err, want)
	}
}

// T291: an import whose top-level package is a regular package of the
// test's own project (its tests/__init__.py) can only reach that project's
// files, so another project's same-named module is not its input even when
// its own module of that name is missing. With no package of its own of
// that name (a namespace folder), the import may reach the other project's,
// and still selects it.
func TestSelectAffectedTakesAnImportUnderItsOwnPackageAsItsOwn(t *testing.T) {
	root := services(t, map[string]string{
		"svc_b/tests/integration/_helper.py":  "",
		"svc_c/tests/integration/_helper.py":  "",
		"svc_c/tests/__init__.py":             "",
		"svc_c/tests/integration/__init__.py": "",
		"svc_c/tests/unit/__init__.py":        "",
	})
	write(t, filepath.Join(root, "svc_a/tests/integration/_helper.py"), "def x():\n    return 2\n")
	s, msg, err := SelectAffected(root, "base", svcs, svcs, nil)
	want := []Selected{{"svc_a", "changed: svc_a/tests/integration/_helper.py"}, {"svc_c", "changed: svc_a/tests/integration/_helper.py"}}
	if msg != "" || err != nil || s.Scope != Affected || !reflect.DeepEqual(s.Selected, want) {
		t.Errorf("an import under svc_b's own tests package: %+v, %q, %v; want %+v", s, msg, err, want)
	}
}

// T291: a relative path a test names resolves inside the test's own
// project first: svc_b's own svc_a/settings.py (and svc_a/web/view.ts,
// named without its extension) is what its test names, not svc_a's file of
// that repository-relative path. A path after a `/` points out of the
// project (`../svc_a/settings.py`) and still selects.
func TestSelectAffectedResolvesARelativePathInItsOwnProject(t *testing.T) {
	root := services(t, map[string]string{
		"svc_a/settings.py":            "A = 1\n",
		"svc_a/web/view.ts":            "export const v = 1\n",
		"svc_b/svc_a/settings.py":      "A = 1\n",
		"svc_b/svc_a/web/view.ts":      "export const v = 1\n",
		"svc_b/tests/test_settings.py": "CONF = 'svc_a/settings.py'\n",
		"svc_b/tests/view.test.ts":     "import { v } from 'svc_a/web/view'\n",
		"svc_c/tests/test_settings.py": "CONF = ROOT / '../svc_a/settings.py'\n",
	})
	write(t, filepath.Join(root, "svc_a/settings.py"), "A = 2\n")
	write(t, filepath.Join(root, "svc_a/web/view.ts"), "export const v = 2\n")
	s, msg, err := SelectAffected(root, "base", svcs, svcs, nil)
	want := []Selected{{"svc_a", "changed: svc_a/settings.py, svc_a/web/view.ts"}, {"svc_c", "changed: svc_a/settings.py"}}
	if msg != "" || err != nil || s.Scope != Affected || !reflect.DeepEqual(s.Selected, want) {
		t.Errorf("paths svc_b holds itself: %+v, %q, %v; want %+v", s, msg, err, want)
	}
}

// T291 (L70: the root project was selected by every service's own tests):
// a test module belongs to the deepest project that holds it, so the root
// project `.` reads only the test modules outside every other project, for
// a source file and for a document alike; its own test module still reads.
func TestSelectAffectedReadsOnlyAProjectsOwnTestModules(t *testing.T) {
	all := []string{".", "svc_a", "svc_b", "svc_c"}
	root := services(t, map[string]string{
		"docs/guide.md":             "# guide\n",
		"svc_b/tests/test_infra.py": "CORE = 'svc_a/src/svc_a/core.py'\n",
		"svc_c/tests/test_docs.py":  "DOC = 'guide.md'\n",
	})
	write(t, filepath.Join(root, "svc_a/src/svc_a/core.py"), "VALUE = 2\n")
	write(t, filepath.Join(root, "docs/guide.md"), "# guide, changed\n")
	s, msg, err := SelectAffected(root, "base", all, all, nil)
	want := []Selected{{"svc_a", "changed: svc_a/src/svc_a/core.py"}, {"svc_b", "changed: svc_a/src/svc_a/core.py"}, {"svc_c", "changed: docs/guide.md"}}
	if msg != "" || err != nil || s.Scope != Affected || !reflect.DeepEqual(s.Selected, want) {
		t.Errorf("the root project and its nested services: %+v, %q, %v; want %+v", s, msg, err, want)
	}
	if got := ProseReaders(root, ".", []string{"docs/guide.md"}, all, all); len(got) != 0 {
		t.Errorf("the root's readers of docs/guide.md = %q, want none (svc_c's test is svc_c's)", got)
	}

	// The root's own test module, committed: a new file outside every
	// project would select every project.
	write(t, filepath.Join(root, "tests/test_root.py"), "CORE = 'svc_a/src/svc_a/core.py'\nDOC = 'guide.md'\n")
	gitT(t, root, "add", "tests/test_root.py")
	gitT(t, root, "commit", "-qm", "the root's own test")
	gitT(t, root, "tag", "-f", "base")
	s, _, _ = SelectAffected(root, "base", all, all, nil)
	want = append([]Selected{{".", "changed: docs/guide.md, svc_a/src/svc_a/core.py"}}, want...)
	if !reflect.DeepEqual(s.Selected, want) {
		t.Errorf("the root's own test module: %+v; want %+v", s.Selected, want)
	}
}

// PRESERVE (T291): every true cross-project selection holds in the same
// repository: a test that names another project's file by its whole path,
// an import that reaches another project's package, a dependency a manifest
// declares, and a changed document a test names.
func TestSelectAffectedKeepsTrueCrossProjectReaders(t *testing.T) {
	root := services(t, map[string]string{
		"svc_b/pyproject.toml":           "[project]\nname = \"svc_b\"\ndependencies = [\"svc-a\"]\n",
		"svc_c/tests/test_infra.py":      "CORE = 'svc_a/src/svc_a/core.py'\n",
		"svc_c/tests/unit/test_reach.py": "from svc_a.core import VALUE\n",
		"svc_b/tests/test_docs.py":       "DOC = 'guide.md'\n",
		"docs/guide.md":                  "# guide\n",
	})
	write(t, filepath.Join(root, "svc_a/src/svc_a/core.py"), "VALUE = 2\n")
	s, _, _ := SelectAffected(root, "base", svcs, svcs, nil)
	want := []Selected{{"svc_a", "changed: svc_a/src/svc_a/core.py"}, {"svc_b", "depends on svc_a"}, {"svc_c", "changed: svc_a/src/svc_a/core.py"}}
	if s.Scope != Full || !reflect.DeepEqual(s.Selected, want) {
		t.Errorf("whole path, import and dependency: %+v; want %+v", s, want)
	}
	// The import alone still reaches svc_a's package.
	only := services(t, map[string]string{"svc_c/tests/unit/test_reach.py": "from svc_a.core import VALUE\n"})
	write(t, filepath.Join(only, "svc_a/src/svc_a/core.py"), "VALUE = 2\n")
	if s, _, _ := SelectAffected(only, "base", svcs, svcs, nil); !reflect.DeepEqual(s.Selected, []Selected{{"svc_a", "changed: svc_a/src/svc_a/core.py"}, {"svc_c", "changed: svc_a/src/svc_a/core.py"}}) {
		t.Errorf("an import of svc_a's package from svc_c: %+v", s)
	}
	write(t, filepath.Join(root, "docs/guide.md"), "# guide, changed\n")
	gitT(t, root, "checkout", "-q", "--", "svc_a/src/svc_a/core.py")
	if s, _, _ := SelectAffected(root, "base", svcs, svcs, nil); !reflect.DeepEqual(s.Selected, []Selected{{"svc_b", "changed: docs/guide.md"}}) {
		t.Errorf("a changed document a test names: %+v", s)
	}
}

// T291 verify B1 (L75): a nested project with no test command of its own is
// no candidate, and its test modules stay the enclosing project's: the root
// project of a uv workspace whose testpaths name a member's tests is
// selected by a change its tests import.
func TestSelectAffectedKeepsAnUntestedNestedProjectsTestsForTheRoot(t *testing.T) {
	root := tempDir(t)
	for f, src := range map[string]string{
		"pyproject.toml":        "[tool.pytest.ini_options]\ntestpaths = [\"svc_a/tests\"]\n",
		"svc_a/pyproject.toml":  "[project]\nname = \"svc_a\"\n",
		"svc_a/app/__init__.py": "",
		"svc_a/app/x.py":        "X = 1\n",
		"svc_a/tests/test_a.py": "from app.x import X\n\n\ndef test_x():\n    assert X\n",
	} {
		write(t, filepath.Join(root, f), src)
	}
	gitT(t, root, "init", "-q")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "base")
	gitT(t, root, "tag", "base")
	write(t, filepath.Join(root, "svc_a/app/x.py"), "X = 2\n")
	s, msg, err := SelectAffected(root, "base", []string{".", "svc_a"}, []string{"."}, nil)
	if msg != "" || err != nil || !reflect.DeepEqual(s.Selected, []Selected{{".", "changed: svc_a/app/x.py"}}) {
		t.Errorf("the root's tests in an untested member: %+v, %q, %v", s, msg, err)
	}
}

// T291 verify B2 (L75): a top-level package of the reader's own project
// makes an import its own only when the reading test module is inside that
// package; otherwise an import whose exact module is not at home points
// across. svc_b has its own app/, but not app/models.py, which its test
// imports from svc_a.
func TestSelectAffectedReadsAnImportPastASameNamedPackage(t *testing.T) {
	root := services(t, map[string]string{
		"svc_a/app/__init__.py":        "# package\n",
		"svc_a/app/models.py":          "M = 1\n",
		"svc_b/app/__init__.py":        "# package\n",
		"svc_b/app/other.py":           "O = 1\n",
		"svc_b/tests/test_contract.py": "import sys; sys.path.insert(0, '../svc_a'); from app.models import M\n",
	})
	write(t, filepath.Join(root, "svc_a/app/models.py"), "M = 2\n")
	s, msg, err := SelectAffected(root, "base", svcs, svcs, nil)
	want := []Selected{{"svc_a", "changed: svc_a/app/models.py"}, {"svc_b", "changed: svc_a/app/models.py"}}
	if msg != "" || err != nil || !reflect.DeepEqual(s.Selected, want) {
		t.Errorf("an import past svc_b's own app package: %+v, %q, %v; want %+v", s, msg, err, want)
	}
}
