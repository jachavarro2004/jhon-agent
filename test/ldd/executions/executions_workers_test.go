// A cut run with pytest-xdist workers: pytest-testmon writes a worker's
// tests only every 250 of them or at the session's end, so a first run cut
// by a stop or its deadline keeps none of the tests that finished. The run
// says so, why, and what to do, where a serial run says what it kept.
//
// No pytest runs here: the fake uv (lddtest.FakeUvScript) says what pytest-xdist
// says and writes no record, as a cut run under workers leaves none. A real
// pytest-xdist drives the same paths in executions_workers_real_test.go.
package executions

import (
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// workersSaid is what pytest-xdist prints of a run cut after 5 of its 8
// tests finished.
const workersSaid = `created: 4/4 workers\n4 workers [8 items]\n\n.....\n!!!!!!!!!!!!!!!!!!!!!!!!!!!!!! KeyboardInterrupt !!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!\n============================== 5 passed in 1.00s ==============================`

// keptNoneLine is what a cut run with workers that kept nothing says after
// how it was cut.
const keptNoneLine = "kept none of the 5 tests that finished: under pytest-xdist, pytest-testmon writes a worker's tests only every 250 of them or at the session's end; run it once to its end (`jhon executions prime --timeout <minutes>`), or make its first run serial (its command without `-n`)"

func TestExecutionsAStoppedFirstRunWithWorkersSaysItKeptNone(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		p := lddtest.NewPytestProject(t)
		scratch := lddtest.Temp(t)
		ready, never := filepath.Join(scratch, "ready"), filepath.Join(scratch, "never")
		endAtCleanup(t, ready)
		run := startJhon(t, p.Root, support.Env(append(append([]string{}, p.Env...), "FAKE_UV_RECORD=", "FAKE_UV_SAY="+workersSaid, "FAKE_UV_READY="+ready, "FAKE_UV_WAIT="+never)...), "executions", "run", "c1", "--affected", "base", "--json")
		waitFile(t, ready)
		run.cmd.Process.Signal(sig)
		lddtest.Equal(t, run.wait(t), 128+int(sig), run.Stderr())
		name := map[syscall.Signal]string{syscall.SIGINT: "SIGINT", syscall.SIGTERM: "SIGTERM"}[sig]
		lddtest.Match(t, run.Stderr(), "(?m)^\\.\\.\\. lib: interrupted by "+name+"; "+regexp.QuoteMeta(keptNoneLine)+"$")
		lddtest.Equal(t, recordCounts(t, p.Data), "", name, "nothing kept")
	}
}

func TestExecutionsAFirstRunWithWorkersCutByItsDeadlineSaysItKeptNone(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	r := p.Jhon(t, []string{"FAKE_UV_RECORD=", "FAKE_UV_SAY=" + workersSaid, "FAKE_UV_SLEEP=30"}, "executions", "run", "c1", "--affected", "base", "--json", "--timeout", cutMinutes)
	lddtest.Equal(t, r.Code, 1, r.Out())
	said := "lib: the first run under pytest-testmon hit its " + cutMinutes + " min deadline; " + keptNoneLine
	lddtest.Match(t, r.Stderr, "(?m)^\\.\\.\\. "+regexp.QuoteMeta(said)+"$")
	lddtest.Match(t, strings.Join(lddtest.NotesOf(t, r.Stdout), "\n"), "(?m)^"+regexp.QuoteMeta(said)+"$")
	lddtest.Match(t, r.Stderr, "(?m)^\\.\\.\\. lib: the first run under pytest-testmon hit its "+regexp.QuoteMeta(cutMinutes)+" min deadline, so no record was kept and later runs run only the test modules the change touched; ", "the serial run's line is kept")
	lddtest.Match(t, r.Stderr, `(?m)^<== lib: timeout after `+regexp.QuoteMeta(cutMinutes)+` min; its process group was killed; pytest got through 5 of its 8 selected tests \(62%\)$`)
	lddtest.Equal(t, recordCounts(t, p.Data), "")
}

// A serial first run that kept nothing says nothing of workers.
func TestExecutionsAStoppedSerialFirstRunSaysNothingOfWorkers(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	scratch := lddtest.Temp(t)
	ready, never := filepath.Join(scratch, "ready"), filepath.Join(scratch, "never")
	endAtCleanup(t, ready)
	run := startJhon(t, p.Root, support.Env(append(append([]string{}, p.Env...), "FAKE_UV_RECORD=", "FAKE_UV_SAY=collected 8 items\\n\\ntests/test_util.py .....", "FAKE_UV_READY="+ready, "FAKE_UV_WAIT="+never)...), "executions", "run", "c1", "--affected", "base", "--json")
	waitFile(t, ready)
	run.cmd.Process.Signal(syscall.SIGINT)
	lddtest.Equal(t, run.wait(t), 130, run.Stderr())
	lddtest.NoMatch(t, run.Stderr(), `pytest-xdist|kept none`)
}
