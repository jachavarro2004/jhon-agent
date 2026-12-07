// T345 D1: the owner's two failed `jhon sync` preflights (PR #142, #143),
// each as his sync ran it. The preflight runs the engine's tests from his
// terminal, with Go's temporary folder under /var/tmp (release.goWork):
// the interactive-shell tests once stopped themselves on a terminal, and
// the always-folder test once refused /var/tmp when the home was under it.
// Each test here runs those engine tests in that environment.
package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// goTestIn runs `go test -count=1 -run <run> <pkg>` in this tree with the
// overrides, as argv wraps it: its exit code and output.
func goTestIn(t *testing.T, argv func([]string) []string, run, pkg string, overrides ...string) (int, string) {
	t.Helper()
	args := argv([]string{"go", "test", "-count=1", "-timeout", "100s", "-v", "-run", run, pkg})
	// Go's caches stay this run's own, whatever HOME the test gives.
	caches, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE", "GOPATH").Output()
	must(t, err)
	c := strings.Fields(string(caches))
	env := support.Env(append([]string{"GOCACHE=" + c[0], "GOMODCACHE=" + c[1], "GOPATH=" + c[2]}, overrides...)...)
	r := support.Run(t, support.Cmd{Args: args, Dir: support.Root(), Env: env})
	return r.Code, r.Out()
}

// #142: from a terminal, the interactive bash and zsh of the typed tests
// run (they once waited 60 s each, stopped, and failed the preflight).
func TestPreflightsInteractiveShellsRunFromATerminal(t *testing.T) {
	t.Parallel()
	script, err := exec.LookPath("script")
	if runtime.GOOS != "linux" || err != nil {
		t.Skip("SKIPPED: this test needs Linux's script(1) (util-linux) to give the tests a terminal; it is not installed here")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("SKIPPED: no bash, whose interactive run this test is about")
	}
	inTerminal := func(args []string) []string {
		return []string{script, "-q", "-e", "-c", strings.Join(args, " "), "/dev/null"}
	}
	code, out := goTestIn(t, inTerminal, "'^TestInteractive'", "./engine/internal/foundation/typed")
	if code != 0 || !strings.Contains(out, "--- PASS: TestInteractiveHistoryExpansion") || !strings.Contains(out, "--- PASS: TestInteractiveEveryWord") {
		t.Errorf("the interactive-shell tests on a terminal: exit %d\n%s", code, out)
	}
	if strings.Contains(out, "SKIPPED SHELL: bash") {
		t.Errorf("bash was skipped:\n%s", out)
	}
}

// #143: with TMPDIR, GOTMPDIR and HOME under /var/tmp, as sync's preflight
// runs, the always-folder test holds.
func TestPreflightsAlwaysFolderTestHoldsUnderVarTmp(t *testing.T) {
	t.Parallel()
	if fi, err := os.Stat("/var/tmp"); err != nil || !fi.IsDir() {
		t.Skip("SKIPPED: no /var/tmp on this machine")
	}
	work, err := os.MkdirTemp("/var/tmp", "jhon-t345-")
	must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	home := filepath.Join(work, "home")
	must(t, os.MkdirAll(home, 0o700))
	same := func(args []string) []string { return args }
	code, out := goTestIn(t, same, "^TestAlwaysFolderHoldsTheHardLine$", "./engine/internal/safety/grant",
		"TMPDIR="+work, "GOTMPDIR="+work, "HOME="+home, "XDG_STATE_HOME="+filepath.Join(work, "state"))
	if code != 0 || !strings.Contains(out, "--- PASS: TestAlwaysFolderHoldsTheHardLine") {
		t.Errorf("the always-folder test under /var/tmp: exit %d\n%s", code, out)
	}
}
