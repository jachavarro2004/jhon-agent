package execution

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// T336: every pytest-testmon command Jhon builds names its environment by
// its packages and Python, after its rootdir and before what follows it
// (--no-cov, the modules it is narrowed to); with that option taken away it
// is the command it was before.
const environmentOption = ` -o 'environment_expression=(lambda c, v: __import__("hashlib").sha256((getattr(c, "drop_patch_version", str)(getattr(c, "get_system_packages", str)()) + " python %d.%d.%d" % tuple(v[:3])).encode()).hexdigest()[:12])(__import__("testmon.common").common, __import__("sys").version_info)'`

func TestEveryTestmonCommandNamesItsEnvironment(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "/cache")
	data := TestmonPath("/repo", "svc")
	narrowed, _ := Precise("uv run --extra dev pytest", "/repo", "svc", false)
	cov, _ := Precise("uv run --extra dev pytest", "/repo", "svc", true)
	first, _ := Collect("uv run --extra dev pytest", "/repo", "svc", false)
	prefix := "mkdir -p '/cache/jhon/testmon' && TESTMON_DATAFILE='"
	for _, c := range []struct{ name, got, before string }{
		{"narrowed run", narrowed, prefix + data + "' uv run --with 'pytest-testmon==2.4.1' --extra dev pytest --testmon --rootdir='/repo'"},
		{"with pytest-cov", cov, prefix + data + "' uv run --with 'pytest-testmon==2.4.1' --extra dev pytest --testmon --rootdir='/repo' --no-cov"},
		{"first run", first, prefix + BuildFile(data) + "' uv run --with 'pytest-testmon==2.4.1' --extra dev pytest --testmon-noselect --rootdir='/repo'"},
		{"run narrowed to modules (a unit's, a wide run's)", TestmonModulesCommand(narrowed, []string{"tests/test_a.py"}), prefix + data + "' uv run --with 'pytest-testmon==2.4.1' --extra dev pytest --testmon --rootdir='/repo' 'tests/test_a.py'"},
		{"both parts", BothCommand("uv run --extra dev pytest 'tests/test_b.py'", narrowed), BothCommand("uv run --extra dev pytest 'tests/test_b.py'", prefix+data+"' uv run --with 'pytest-testmon==2.4.1' --extra dev pytest --testmon --rootdir='/repo'")},
		{"private copy", (&Private{data: data, file: data + ".1-2.run"}).Command(narrowed), prefix + data + ".1-2.run' uv run --with 'pytest-testmon==2.4.1' --extra dev pytest --testmon --rootdir='/repo'"},
	} {
		if n := strings.Count(c.got, environmentOption); n != 1 {
			t.Errorf("%s: %q names its environment %d times, want once", c.name, c.got, n)
			continue
		}
		if !strings.Contains(c.got, "--rootdir='/repo'"+environmentOption) {
			t.Errorf("%s: the option is not right after the rootdir: %q", c.name, c.got)
		}
		if without := strings.Replace(c.got, environmentOption, "", 1); without != c.before {
			t.Errorf("%s: without the option\n%q\nwant\n%q", c.name, without, c.before)
		}
	}
}

// The name pytest-testmon evaluates is what Jhon computes from a stored
// environment (envNameOf, the adoption of `default`): the SHA-256 of pytest-testmon's own package
// string, patch versions dropped, and " python <version>"; a pytest-testmon
// without those functions still gets a name, of the Python alone, and the
// evaluation never fails.
func TestTheEnvironmentNameIsTheStoredPackagesName(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 evaluates the expression")
	}
	command, _ := Precise("uv run pytest", "/repo", "svc", false)
	m := regexp.MustCompile(`-o 'environment_expression=([^']*)'`).FindStringSubmatch(command)
	if m == nil {
		t.Fatalf("no environment expression in %q", command)
	}
	for _, c := range []struct{ name, common, packages string }{
		{"pytest-testmon 2.4.1", "import re\ndef get_system_packages(ignore=None):\n    return 'coverage 7.18.0, pytest 9.2.1'\ndef drop_patch_version(s):\n    return re.sub(r'\\b([\\w_-]+\\s\\d+\\.\\d+)\\.\\w+\\b', r'\\1', s)\n", "coverage 7.18, pytest 9.2"},
		{"without the functions", "", ""},
	} {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "testmon"), 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, "testmon", "__init__.py"), nil, 0o644)
		os.WriteFile(filepath.Join(dir, "testmon", "common.py"), []byte(c.common), 0o644)
		// What pytest-testmon 2.4.1's eval_environment does, and the name of
		// what it stores (packages, "M.m.p").
		script := `import hashlib, sys
sys.path.insert(0, sys.argv[1])
got = str(eval(sys.argv[2], {"os": __import__("os"), "sys": sys}))
stored = sys.argv[3] + " python " + "%d.%d.%d" % sys.version_info[:3]
print(got, hashlib.sha256(stored.encode()).hexdigest()[:12])`
		out, err := exec.Command("python3", "-I", "-c", script, dir, m[1], c.packages).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", c.name, err, out)
		}
		f := strings.Fields(string(out))
		if len(f) != 2 || f[0] != f[1] || !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(f[0]) {
			t.Errorf("%s: the expression gives %q, the stored packages' name is %q", c.name, f[0], f[1])
		}
	}
}
