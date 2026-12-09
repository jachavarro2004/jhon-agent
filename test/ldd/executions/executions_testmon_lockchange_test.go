package executions

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

func seedNative17(t *testing.T, cache string, env []string, root string, options ...string) (string, string) {
	t.Helper()
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	if err := os.MkdirAll(filepath.Dir(data), 0755); err != nil {
		t.Fatal(err)
	}
	args := []string{"run", "--with", "pytest-testmon==2.4.2", "--no-project", "--with", "pytest", "pytest"}
	probe := exec.Command("uv", append(args, "--version")...)
	probe.Dir, probe.Env = filepath.Join(root, "lib"), env
	if out, err := probe.CombinedOutput(); err != nil {
		t.Skipf("pytest-testmon 2.4.2 unavailable offline: %v: %s", err, out)
	}
	seed := exec.Command("uv", append(append(args, "--testmon-noselect", "--rootdir="+root), options...)...)
	seed.Dir, seed.Env = probe.Dir, append(env, "TESTMON_DATAFILE="+data)
	out, err := seed.CombinedOutput()
	if err != nil {
		t.Fatalf("native seed: %v: %s", err, out)
	}
	return data, string(out)
}

func TestNative17ReusesHistoryAfterIrrelevantLockChange(t *testing.T) {
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := siblingRepo(t) // fixed testCommand uses --no-project; it never installs from uv.lock
	const lock = "version = 1\nrevision = 3\nrequires-python = \">=3.10\"\n"
	support.Write(t, root, map[string]string{"lib/uv.lock": lock})
	data, out := seedNative17(t, cache, env, root, "-o", "environment_expression="+lddtest.EnvExpression)
	total := pytestSelected(t, out)
	source := testmonEnvLine.FindStringSubmatch(out)
	if source == nil || total != 2 || !strings.Contains(out, "2 passed") {
		t.Fatalf("expected two tests in one named native environment: %s", out)
	}
	// A bare pytest seed has no Jhon memory stamp. Let A's public run create
	// that memory; confirm B sees A as its sibling before changing the lock.
	warm := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, warm.Code, 0, warm.Out())
	wt := filepath.Join(lddtest.Temp(t), "wt")
	support.Git(t, root, "worktree", "add", "-q", "-b", "other", wt, "feat")
	support.Write(t, wt, map[string]string{"lib/uv.lock": lock, "lib/b.py": "def b():\n    return 1 + 1\n"})
	plan := func() string {
		t.Helper()
		r := support.Jhon(t, wt, env, "executions", "run", "c1", "--affected", "base", "--dry-run")
		lddtest.Equal(t, r.Code, 0, r.Out())
		return r.Stdout
	}
	lddtest.Match(t, plan(), regexp.QuoteMeta(source[1]), "same-stamp control must name A's remembered environment")
	support.Write(t, wt, map[string]string{"lib/uv.lock": lock + "# comment only\n"})
	dry := plan()
	lddtest.Match(t, dry, `no matching checkout stamp; shared history contains `+regexp.QuoteMeta(source[1]))
	lddtest.Match(t, dry, `if the installed environment matches`)
	lddtest.NoMatch(t, dry, `its packages differ from the ones the record knew`)

	start := time.Now()
	r := support.Jhon(t, wt, append(env, "PYTEST_ADDOPTS=-rA"), "executions", "run", "c1", "--affected", "base", "--force")
	elapsed := time.Since(start)
	t.Logf("second checkout: exit=%d, elapsed=%s\n%s", r.Code, elapsed, r.Out())
	lddtest.Equal(t, r.Code, 0, r.Out())
	n := pytestSelected(t, r.Stdout)
	t.Logf("source=first checkout %s, environment=%s, selected/total=%d/%d, elapsed=%s", data, source[1], n, total, elapsed)
	lddtest.Match(t, r.Stdout, `pytest-testmon==2\.4\.2`)
	lddtest.Match(t, r.Stdout, `(?m)^testmon: .*environment: `+regexp.QuoteMeta(source[1])+`$`)
	lddtest.Equal(t, n, 1, "actual selection after the lock comment")
	lddtest.Match(t, r.Stdout, `(?m)^PASSED (lib/)?tests/test_b\.py::test_b$`)
	lddtest.Match(t, r.Stdout, `1 passed in `)
	lddtest.NoMatch(t, r.Stdout, `(?m)^tests/test_a\.py |new DB`)
	lddtest.NoMatch(t, r.Out(), `original kept|record .*not kept`, "post-run publication, distinct from selection")
}
