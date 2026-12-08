// T299 verifier: what a cut first run's record makes the next runs do, with
// real pytest and pytest-testmon (realUv, realLib). Rule: a test that did
// not run, or ran and failed, is never deselected by a later run.
package executions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// stopAt runs `jhon executions run c1 --affected <base>` on root until
// pytest is held in the blocking test, then sends SIGINT to jhon.
func stopAt(t *testing.T, root, base string, env []string) string {
	t.Helper()
	reached := filepath.Join(lddtest.Temp(t), "reached")
	// Added by the worker (L144): no pytest of the test is left behind.
	endAtCleanup(t, reached)
	run := exec.Command(support.Bin(t), "executions", "run", "c1", "--affected", base)
	var out strings.Builder
	run.Dir, run.Env, run.Stdout, run.Stderr = root, support.Env(append(append([]string{}, env...), "T299_BLOCK=1", "T299_REACHED="+reached)...), &out, &out
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(90 * time.Second); !lddtest.Exists(reached); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			run.Process.Kill()
			t.Fatalf("the run never reached the blocking test:\n%s", out.String())
		}
	}
	run.Process.Signal(syscall.SIGINT)
	run.Wait()
	lddtest.Equal(t, run.ProcessState.ExitCode(), 130, out.String())
	return out.String()
}

// B1: a test that failed before a stop cut the first run is run again by
// the next affected run (main ran the whole first run again), and the run
// does not end "no project selected" with exit 0.
func TestAFailedTestOfACutFirstRunRunsAgain(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := realLib(t, 40, 12, 0)
	p := filepath.Join(root, "lib/tests/test_m00.py")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	support.Write(t, root, map[string]string{"lib/tests/test_m00.py": string(b) + "\n\ndef test_zz_fails():\n    assert False\n"})
	support.Git(t, root, "commit", "-qam", "a failing test")
	// The change since base2 touches lib.py alone, never the failing test's module.
	support.Git(t, root, "tag", "base2")
	support.Write(t, root, map[string]string{"lib/lib.py": "def f(x):\n    return x + 1  # feat, again\n"})
	support.Git(t, root, "commit", "-qam", "lib changes")
	out := stopAt(t, root, "base2", env)
	lddtest.Match(t, out, `test_zz_fails`, "the failing test ran before the cut")
	r := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base2")
	lddtest.Match(t, r.Stdout, `test_zz_fails`, "the test that failed runs again")
	lddtest.Equal(t, r.Code, 1, r.Out())
}

// B2: an affected run narrowed to a touched test module under
// pytest-testmon, on a record a cut run kept, does not drop the tests the
// cut never ran (pytest-testmon forgets the not-run tests of a module it did
// not collect when that module holds no test that ran): prime still goes on
// from the cut and runs them.
func TestANarrowedRunKeepsWhatACutNeverRan(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	// The cut comes in the first test of a module (test_20, of test_m02): no
	// module left has a test that ran.
	root := realLib(t, 40, 20, 0)
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	stopAt(t, root, "base", env)
	lddtest.Equal(t, recordCounts(t, data), "20 20", "the cut kept 20 of 40")
	p := filepath.Join(root, "lib/tests/test_m00.py")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	support.Write(t, root, map[string]string{"lib/tests/test_m00.py": strings.Replace(string(b), "def test_00():\n", "def test_00():\n    x = 1\n", 1)})
	support.Git(t, root, "commit", "-qam", "a test module changes")
	r := support.Jhon(t, root, env, "executions", "run", "c1", "--affected", "base", "--timeout", "30")
	lddtest.Equal(t, r.Code, 0, r.Out())
	// Adapted by the worker after L131's decision B1: the affected run on a
	// cut run's record is never narrowed to the touched module; it runs every
	// test the record holds as not run, and says so, so it is the run that
	// completes the record (the verifier's build left "20 0" here and prime
	// had nothing to build). keepNotRun's loss of not-run rows is covered by
	// engine/internal/testrun/execution TestARunOverAPartialRecordKeepsWhatItHoldsAsNotRun.
	lddtest.Match(t, r.Stdout, `pytest-testmon also runs the 20 it never ran`, "the partial note")
	lddtest.Equal(t, recordCounts(t, data), "40 0", "every test ran once, no not-run row lost")
	r = support.Jhon(t, root, env, "executions", "prime")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `nothing to build`, "nothing is left for prime")
	lddtest.Equal(t, recordCounts(t, data), "40 0", "every test ran once")
}

// B3: a test that puts a file of its own on fd 3 (socket activation's first
// descriptor) reads back only what it wrote: Jhon's plugin never writes into
// a descriptor the tests reuse.
func TestATestThatUsesFd3KeepsIt(t *testing.T) {
	t.Parallel()
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := lddtest.Tree(t, map[string]string{
		"lib/pyproject.toml":           "[project]\nname = \"lib\"\nversion = \"0.0.0\"\n",
		"lib/tests/test_fd.py":         "import os, tempfile, time\n\n\ndef test_fd3():\n    fd, path = tempfile.mkstemp()\n    saved = os.dup(3)\n    os.dup2(fd, 3)\n    os.write(3, b\"mine\\n\")\n    time.sleep(2.5)\n    os.dup2(saved, 3)\n    os.close(saved)\n    os.close(fd)\n    with open(path, \"rb\") as f:\n        assert f.read() == b\"mine\\n\"\n",
		".gitignore":                   ".venv/\n__pycache__/\nuv.lock\n.pytest_cache/\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: " + testCommand + "\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	r := support.Jhon(t, root, env, "executions", "run", "c1")
	lddtest.Equal(t, r.Code, 0, r.Out())
}
