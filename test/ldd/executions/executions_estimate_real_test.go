// With real pytest and pytest-testmon: a run whose packages are new to the
// record (one package more, as a new uv.lock gives) holds no duration of its
// own environment, and its progress line estimates the tests left by the
// durations the previous packages' run recorded, and says so. Skipped
// without uv, or when uv cannot run pytest, pytest-testmon and a local wheel
// from its cache offline: it never reaches the network.
package executions

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestExecutionsANewEnvironmentIsEstimatedByThePreviousPackagesDurations(t *testing.T) {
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
	root := realLib(t, 30, 15, 0)
	scratch := lddtest.Temp(t)
	// run holds pytest in test 15, the 15 before it finished, and wants the
	// line said there.
	run := func(n int, estimate string) {
		t.Helper()
		f := func(name string) string { return filepath.Join(scratch, name+strconv.Itoa(n)) }
		endAtCleanup(t, f("reached"), f("end"))
		r := startJhon(t, root, support.Env(append(append([]string{}, env...), "JHON_EXECUTIONS_PROGRESS=0.2,0.2",
			"T299_BLOCK=1", "T299_REACHED="+f("reached"), "T299_RELEASE="+f("release"),
			"T299_END_REACHED="+f("end"), "T299_END_RELEASE="+f("end-release"))...), "executions", "run", "c1", "--affected", "base", "--json")
		waitFile(t, f("reached"), r)
		r.waitLines(t, "lib", `^\.\.\. lib: running \d+ s; 15 of 30 tests finished \(50%\), now in lib/tests/test_m01\.py; `+estimate+`$`, 1)
		touch(t, f("release"))
		waitFile(t, f("end"), r)
		touch(t, f("end-release"))
		lddtest.Equal(t, r.wait(t), 0, r.Stderr())
	}
	run(1, `about \d+ s left at this run's pace`)
	// One package more: an environment new to the record, every test runs.
	support.Write(t, root, map[string]string{"openspec/config.yaml": "test_command_override:\n  lib: uv run --no-project --with pytest --with " + wheel + " pytest\n"})
	support.Git(t, root, "commit", "-qam", "one package more")
	run(2, `about \d+ (s|min) left by the durations recorded with the previous packages`)
}
