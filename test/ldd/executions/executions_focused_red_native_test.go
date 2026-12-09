package executions

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// Use the same offline pytest runtime as the worktree selection proofs.
// The execution record and synthetic history belong only to this test.
func TestExecutionsFocusedRedNative(t *testing.T) {
	home := lddtest.Temp(t)
	env := append(realUv(t, home), "PYTEST_DISABLE_PLUGIN_AUTOLOAD=1", "PYTHONDONTWRITEBYTECODE=1", "PYTEST_ADDOPTS=", "PYTHONPATH=", "PYTHONNOUSERSITE=1")
	probe := exec.Command("uv", "run", "--no-project", "--with", "pytest", "pytest", "--version")
	probe.Dir, probe.Env = home, env
	if b, err := probe.CombinedOutput(); err != nil {
		t.Skipf("no installed offline pytest: %s (%v)", b, err)
	}
	root := lddtest.NodeWorkspace(t, map[string]string{
		"openspec/config.yaml": "test_command_override:\n  lib: uv run --no-project --with pytest pytest\n  app: true\n  tool: true\n  other: true\n",
		"lib/test_feature.py":  "def test_existing(): pass\n",
		".gitignore":           ".pytest_cache/\n__pycache__/\n",
	})
	run := func(args ...string) support.Result {
		return support.Jhon(t, root, env, append([]string{"executions", "run", "c1"}, args...)...)
	}
	lddtest.Equal(t, run().Code, 0, "ordinary passing record")
	original := support.Read(t, filepath.Join(root, lddtest.Record))
	db := lddtest.TestmonData(home, filepath.Join(root, ".git"), "lib")
	support.Write(t, filepath.Dir(db), map[string]string{filepath.Base(db): "unsupported synthetic history"})
	support.Write(t, root, map[string]string{
		"lib/conftest.py": `import os, pytest

def pytest_collection_modifyitems(config, items):
    if os.environ.get('RUN_OTHER') and not config.option.collectonly:
        items[:] = [pytest.Function.from_parent(items[0].parent, name='test_unrelated')]
`,
		"lib/test_feature.py": `import pytest

@pytest.mark.parametrize('value', [0, 1], ids=['zero tax', 'one'])
def test_tax(value):
    assert value == 1

def test_unrelated():
    assert False, 'unrelated case ran'
`,
	})
	node := "lib/test_feature.py::test_tax"
	for _, bad := range []string{node, node + "[missing]"} {
		r := run("--affected", "base", "--red-case", bad)
		lddtest.Equal(t, r.Code, 2, r.Out())
		lddtest.Match(t, r.Stderr, "no focused target")
	}
	// A collection hook changes what actually fails after identity validation.
	// The selected argument alone is not evidence of the failure's identity.
	other := support.Jhon(t, root, append(env, "RUN_OTHER=1"), "executions", "run", "c1", "--affected", "base", "--red-case", node+"[zero tax]")
	lddtest.Equal(t, other.Code, 1, other.Out())
	lddtest.Match(t, other.Stdout, "FAILED test_feature.py::test_unrelated")
	lddtest.Match(t, other.Stdout, "no RED evidence")
	lddtest.Equal(t, support.Read(t, filepath.Join(root, lddtest.Record)), original)
	r := run("--affected", "base", "--red-case", node+"[zero tax]", "--red-case", node+"[one]")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Match(t, r.Stdout, `FAILED test_feature.py::test_tax\[zero tax\]`)
	lddtest.Match(t, r.Stdout, "1 failed, 1 passed")
	lddtest.Match(t, r.Stdout, "focused RED recorded; not a closing run")
	lddtest.NoMatch(t, r.Stdout, "test_unrelated")
	lddtest.Equal(t, support.Read(t, db), "unsupported synthetic history")
	lddtest.Equal(t, support.Read(t, filepath.Join(root, lddtest.Record)), original)
}
