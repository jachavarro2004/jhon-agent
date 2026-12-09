// T336 end to end with real pytest and pytest-testmon: two worktrees of one
// repository whose environments differ by one harmless pure-Python package
// share one pytest-testmon record and each narrows after the other ran; a
// third worktree with the first one's packages narrows at once (L338's
// reproduction: on main every run of the other worktree ran every test
// again). Skipped, with the reason logged, without uv or when uv cannot run
// pytest and pytest-testmon from its cache offline: it never reaches the
// network.
package executions

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// harmlessWheel writes in dir a wheel of a pure-Python package nothing
// imports, `harmless 1.0.0`, which uv installs from the file, offline.
func harmlessWheel(t *testing.T, dir string) string {
	return wheelOf(t, dir, "harmless", "1.0.0")
}

// wheelOf writes in dir a wheel of a pure-Python package nothing imports,
// name at version, which uv installs from the file, offline.
func wheelOf(t *testing.T, dir, name, version string) string {
	t.Helper()
	info := name + "-" + version + ".dist-info"
	path := filepath.Join(dir, name+"-"+version+"-py3-none-any.whl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	files := [][2]string{
		{name + "/__init__.py", "VALUE = 1\n"},
		{info + "/METADATA", "Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\n"},
		{info + "/WHEEL", "Wheel-Version: 1.0\nGenerator: jhon-test\nRoot-Is-Purelib: true\nTag: py3-none-any\n"},
	}
	record := ""
	for _, file := range files {
		sum := sha256.Sum256([]byte(file[1]))
		record += fmt.Sprintf("%s,sha256=%s,%d\n", file[0], base64.RawURLEncoding.EncodeToString(sum[:]), len(file[1]))
	}
	files = append(files, [2]string{info + "/RECORD", record + info + "/RECORD,,\n"})
	for _, file := range files {
		fw, err := w.Create(file[0])
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte(file[1]))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return path
}

// testmonEnvLine is pytest-testmon's header line, with the environment's name.
var testmonEnvLine = regexp.MustCompile(`(?m)^testmon: .*environment: (\S+)$`)

func TestExecutionsTwoEnvironmentsShareOneRecordWithRealTestmon(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	wheel := harmlessWheel(t, lddtest.Temp(t))
	probe := exec.Command("uv", "run", "--with", "pytest-testmon", "--no-project", "--with", "pytest", "--with", wheel, "pytest", "--version")
	probe.Dir, probe.Env = lddtest.Temp(t), env
	if b, err := probe.CombinedOutput(); err != nil {
		t.Skipf("uv cannot install a local wheel offline: %s", strings.TrimSpace(string(b)))
	}
	t.Log("runs the real pytest-testmon through uv, offline")
	root := lddtest.Tree(t, map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/a.py":                     "def a():\n    return 1\n",
		"lib/b.py":                     "def b():\n    return 2\n",
		"lib/tests/conftest.py":        realConftest,
		"lib/tests/test_a.py":          "from a import a\n\n\ndef test_a():\n    assert a() == 1\n",
		"lib/tests/test_b.py":          "from b import b\n\n\ndef test_b():\n    assert b() == 2\n",
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "tag", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"lib/a.py": "def a():\n    return 1  # feat\n"})
	support.Git(t, root, "commit", "-qam", "feat changes a")
	// B: the same change, its environment one package more.
	b := filepath.Join(lddtest.Temp(t), "b")
	support.Git(t, root, "worktree", "add", "-q", "-b", "featb", b, "feat")
	support.Write(t, b, map[string]string{"openspec/config.yaml": "test_command_override:\n  lib: uv run --no-project --with pytest --with " + wheel + " pytest\n"})
	support.Git(t, b, "commit", "-qam", "b's environment has one package more")

	// step runs `jhon executions run c1 --affected base --force` in dir and
	// is how many tests pytest selected and the environment pytest-testmon
	// named.
	step := func(name, dir string) (int, string) {
		t.Helper()
		r := support.Jhon(t, dir, env, "executions", "run", "c1", "--affected", "base", "--force")
		lddtest.Equal(t, r.Code, 0, name, r.Out())
		n := pytestSelected(t, r.Stdout)
		m := testmonEnvLine.FindStringSubmatch(r.Stdout)
		if m == nil {
			t.Fatalf("%s: pytest-testmon named no environment:\n%s", name, r.Stdout)
		}
		t.Logf("%s: %d selected, environment %s", name, n, m[1])
		return n, m[1]
	}
	n, a := step("A all", root)
	lddtest.Equal(t, n, 2, "A's first run runs every test")
	n, _ = step("A none", root)
	lddtest.Equal(t, n, 0, "A narrows")
	n, bEnv := step("B all once", b)
	lddtest.Equal(t, n, 2, "B's environment is new to the record: every test once")
	if bEnv == a {
		t.Errorf("A and B have one environment name, %s, though B has one package more", a)
	}
	n, _ = step("B none", b)
	lddtest.Equal(t, n, 0, "B narrows")
	n, _ = step("A none again", root)
	lddtest.Equal(t, n, 0, "A narrows after B ran: B's run threw none of A's tests away")
	support.Write(t, root, map[string]string{"lib/b.py": "def b():\n    return 1 + 1\n"})
	support.Git(t, root, "commit", "-qam", "edit b")
	r := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, pytestSelected(t, r.Stdout), 1, "an edit in A selects only its tests")
	lddtest.Match(t, r.Stdout, `(?m)^tests/test_b\.py \.`)
	lddtest.NoMatch(t, r.Stdout, `tests/test_a\.py`)
	// C: A's packages, a worktree new to the record.
	c := filepath.Join(lddtest.Temp(t), "c")
	support.Git(t, root, "worktree", "add", "-q", "-b", "featc", c, "feat")
	n, cEnv := step("C at once", c)
	lddtest.Equal(t, cEnv, a, "C's environment is A's")
	lddtest.Equal(t, n, 0, "C narrows from A's tests at once")
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(" ".join(sorted(r[0] for r in c.execute("select environment_name from environment"))))`, lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	lddtest.Equal(t, strings.TrimSpace(string(out)), strings.Join(lddtest.SortedCopy([]string{a, bEnv}), " "), "the record holds both environments")
}

// E7 with real pytest-testmon: a record a run before T336 built (its
// environment `default`) is kept as its packages' environment: the next run
// with those packages narrows from it, says so once, and the record holds
// the one environment under its packages' name.
func TestExecutionsAdoptsARealRecordFromBeforeEnvironments(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := realLib(t, 4, -1, 0)
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	if err := os.MkdirAll(filepath.Dir(data), 0o755); err != nil {
		t.Fatal(err)
	}
	// What a run before T336 left: no environment named.
	before := exec.Command("uv", "run", "--with", "pytest-testmon==2.4.1", "--no-project", "--with", "pytest", "pytest", "--testmon", "--rootdir="+root)
	before.Dir, before.Env = filepath.Join(root, "lib"), append(env, "TESTMON_DATAFILE="+data)
	if b, err := before.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	r := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, pytestSelected(t, r.Stdout), 0, "it narrows from the record it adopted")
	lddtest.Match(t, r.Stdout, "(?m)^\\.\\.\\. lib: its pytest-testmon record from before environments were named \\(`default`\\) is kept as the environment of the packages it recorded")
	m := testmonEnvLine.FindStringSubmatch(r.Stdout)
	if m == nil {
		t.Fatalf("pytest-testmon named no environment:\n%s", r.Stdout)
	}
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(" ".join(r[0] for r in c.execute("select environment_name from environment")))`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	lddtest.Equal(t, strings.TrimSpace(string(out)), m[1], "one environment, under its packages' name")
	r = support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.NoMatch(t, r.Stdout, `before environments were named`, "said once")
}
