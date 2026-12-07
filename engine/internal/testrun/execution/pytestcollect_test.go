package execution

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// T291 verify B3 (L75): the test modules pytest collects in a project by its
// own configuration, in each file pytest reads it from; a configuration
// that changes collection otherwise, or cannot be read, is not read at all.
func TestPytestCollectedFollowsTheProjectsConfiguration(t *testing.T) {
	tree := map[string]string{
		"lib/test_top.py":               "",
		"lib/tests/test_a.py":           "",
		"lib/tests/check_c.py":          "",
		"lib/e2e/test_e.py":             "",
		"lib/skipme/test_s.py":          "",
		"lib/build/test_b.py":           "",
		"lib/.hidden/test_h.py":         "",
		"lib/env/pyvenv.cfg":            "",
		"lib/env/test_v.py":             "",
		"lib/inner/tests/test_i.py":     "",
		"lib/tests/__pycache__/x.py":    "",
		"lib/tests/helper.py":           "",
		"lib/tests/integration_test.py": "",
	}
	defaults := []string{".hidden/test_h.py", "build/test_b.py", "e2e/test_e.py", "inner/tests/test_i.py", "skipme/test_s.py", "test_top.py", "tests/integration_test.py", "tests/test_a.py"}
	defaults = slices.DeleteFunc(defaults, func(m string) bool { return m == ".hidden/test_h.py" || m == "build/test_b.py" })
	for _, c := range []struct {
		name  string
		files map[string]string
		skip  []string
		want  []string // nil: not read
	}{
		{"pytest's defaults", nil, nil, defaults},
		{"a nested project with tests of its own", nil, []string{"lib/inner"}, slices.DeleteFunc(slices.Clone(defaults), func(m string) bool { return m == "inner/tests/test_i.py" })},
		{"pytest.ini testpaths", map[string]string{"lib/pytest.ini": "[pytest]\ntestpaths = tests\n"}, nil, []string{"tests/integration_test.py", "tests/test_a.py"}},
		{"an empty pytest.ini", map[string]string{"lib/pytest.ini": "", "lib/tox.ini": "[pytest]\ntestpaths = tests\n"}, nil, defaults},
		{"pyproject addopts --ignore and --ignore-glob", map[string]string{"lib/pyproject.toml": "[project]\nname = \"lib\"\n[tool.pytest.ini_options]\naddopts = \"-v --tb=short --ignore=e2e --ignore-glob skipme/*\"\n"}, nil,
			[]string{"inner/tests/test_i.py", "test_top.py", "tests/integration_test.py", "tests/test_a.py"}},
		{"pyproject lists", map[string]string{"lib/pyproject.toml": "[tool.pytest.ini_options]\ntestpaths = [\"tests\", \"e2e\"]\naddopts = [\"--ignore=e2e\"]\n"}, nil, []string{"tests/integration_test.py", "tests/test_a.py"}},
		{"setup.cfg norecursedirs replaces pytest's", map[string]string{"lib/setup.cfg": "[metadata]\nname = lib\n[tool:pytest]\nnorecursedirs =\n    e2e\n    skip*\n"}, nil,
			[]string{".hidden/test_h.py", "build/test_b.py", "inner/tests/test_i.py", "test_top.py", "tests/integration_test.py", "tests/test_a.py"}},
		{"tox.ini python_files", map[string]string{"lib/tox.ini": "[tox]\nenvlist = py\n[pytest]\npython_files = check_*.py\n"}, nil, []string{"tests/check_c.py"}},
		{"the nearest folder's configuration", map[string]string{"pytest.ini": "[pytest]\ntestpaths = lib/e2e\n", "lib/pyproject.toml": "[project]\nname = \"lib\"\n"}, nil, []string{"e2e/test_e.py"}},
		{"a configuration above the project", map[string]string{"setup.cfg": "[tool:pytest]\naddopts = --ignore=e2e\n"}, nil, slices.DeleteFunc(slices.Clone(defaults), func(m string) bool { return m == "e2e/test_e.py" })},
		{"-m in addopts", map[string]string{"lib/pytest.ini": "[pytest]\naddopts = -m 'not slow'\n"}, nil, nil},
		{"-k in PYTEST_ADDOPTS", map[string]string{"lib/pytest.ini": "[pytest]\n", "env:PYTEST_ADDOPTS": "-kfast"}, nil, nil},
		{"an argument in addopts", map[string]string{"lib/pytest.ini": "[pytest]\naddopts = tests\n"}, nil, nil},
		{"[tool.pytest] in TOML mode", map[string]string{"lib/pyproject.toml": "[tool.pytest]\ntestpaths = [\"tests\"]\n"}, nil, nil},
		{"pytest.toml", map[string]string{"lib/pytest.toml": "[pytest]\n"}, nil, nil},
		{"a [pytest] section in setup.cfg", map[string]string{"lib/setup.cfg": "[pytest]\ntestpaths = tests\n"}, nil, nil},
		{"an ini file that does not parse", map[string]string{"lib/pytest.ini": "[pytest]\nnot a line\n"}, nil, nil},
		{"a conftest that ignores files", map[string]string{"lib/tests/conftest.py": "collect_ignore = ['test_a.py']\n"}, nil, nil},
		{"a conftest above the project", map[string]string{"conftest.py": "def pytest_ignore_collect(collection_path):\n    return None\n"}, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := tempDir(t)
			for f, src := range tree {
				write(t, filepath.Join(root, f), src)
			}
			for f, src := range c.files {
				if env, ok := strings.CutPrefix(f, "env:"); ok {
					t.Setenv(env, src)
					continue
				}
				write(t, filepath.Join(root, f), src)
			}
			skip := map[string]bool{}
			for _, s := range c.skip {
				skip[filepath.Join(root, s)] = true
			}
			var got []string
			dir := filepath.Join(root, "lib")
			ok := pytestCollected(root, dir, skip, func(abs string) {
				rel, _ := filepath.Rel(dir, abs)
				got = append(got, filepath.ToSlash(rel))
			})
			slices.Sort(got)
			if c.want == nil {
				if ok || got != nil {
					t.Errorf("read: %v, %q; want not read", ok, got)
				}
				return
			}
			if !ok || !reflect.DeepEqual(got, c.want) {
				t.Errorf("collected %v, %q; want %q", ok, got, c.want)
			}
		})
	}
}
