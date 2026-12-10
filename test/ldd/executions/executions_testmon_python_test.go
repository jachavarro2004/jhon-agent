package executions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T324 (L356, L357 F4): the python3 that reads a pytest-testmon record
// outside the sandbox is the first on PATH outside every folder a sandboxed
// command may write: one the project holds, first on PATH, never runs, and
// the next one reads the record.
func TestAPython3InTheProjectNeverReadsTheRecord(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0, "the record is built")
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 reads the record")
	}
	marker := filepath.Join(filepath.Dir(p.Log), "planted-python3-ran")
	support.Write(t, p.Root, map[string]string{"bin/python3": "#!/bin/sh\necho ran >> '" + marker + "'\nexec '" + python + "' \"$@\"\n"})
	if err := os.Chmod(filepath.Join(p.Root, "bin", "python3"), 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, p.Root, map[string]string{".git/info/exclude": "bin/\n"})
	path := "PATH=" + filepath.Join(p.Root, "bin") + string(os.PathListSeparator) + filepath.Join(filepath.Dir(p.Log), "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	p.Env = append(p.Env, path)
	_, tests, notes := p.Plan(t, "--affected", "base")
	lddtest.Equal(t, tests, "testmon", "the record narrows the run: "+notes)
	lddtest.NoMatch(t, notes, `could not be read`)
	if _, err := os.Stat(marker); err == nil {
		t.Error("the python3 the project holds ran outside the sandbox")
	}
}

// T324 F5: a not-run test the record names in a module outside the project
// is not kept, never fails the run, and the run's note says so, once.
func TestARunSaysWhenTheRecordNamedAModuleItDidNotRead(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	support.Write(t, filepath.Dir(p.Root), map[string]string{"outside.py": "def test_x(): pass\n"})
	if err := os.MkdirAll(filepath.Dir(p.Data), 0o755); err != nil {
		t.Fatal(err)
	}
	// The record a run built (made), with one test it holds as not run of
	// ../outside.py: a partial record.
	script := `import hashlib, shutil, sqlite3, sys
# Use an already named environment; legacy adoption is a separate case.
with sqlite3.connect(sys.argv[1]) as c:
    c.execute("insert into environment values (1, ?, '', '3.12')", (hashlib.sha256(b' python 3.12').hexdigest()[:12],))
shutil.copyfile(sys.argv[1], sys.argv[2])
c = sqlite3.connect(sys.argv[2])
c.execute("insert into test_execution values (100, 1, '../outside.py::test_x', null, 0, 0)")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, p.Made, p.Data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Out())
	const note = `lib: its pytest-testmon record named 1 test module Jhon does not read \(\.\./outside\.py: outside the project, reached through a link, not a regular file, or over 1 MiB\), so their tests were not kept and pytest-testmon runs them as new$`
	// Said as the project ends, and among the run's notes, as a cut run's
	// kept record is.
	lddtest.Match(t, r.Stdout, `(?m)^\.\.\. `+note, "the line")
	lddtest.Match(t, r.Stdout, `(?m)^note +`+note, "the run's note")
	lddtest.Equal(t, strings.Count(r.Stdout, "Jhon does not read"), 2, r.Stdout)
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(c.execute("select count(*) from test_execution where test_name like '%outside%'").fetchone()[0])`, p.Data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	lddtest.Equal(t, strings.TrimSpace(string(out)), "0", "the row of a module outside the project is not kept")
}

// L364 (1): the python3 that reads the record is refused in every folder the
// sandbox of the project run may write, wherever Jhon starts: run with
// --root from another folder, a python3 in the project's .venv/bin first on
// PATH never runs, for a run and for prime.
func TestAPython3InTheProjectNeverRunsUnderRootFromElsewhere(t *testing.T) {
	t.Parallel()
	p := lddtest.NewPytestProject(t)
	lddtest.Equal(t, p.Jhon(t, nil, "executions", "prime").Code, 0, "the record is built")
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 reads the record")
	}
	marker := filepath.Join(filepath.Dir(p.Log), "planted-python3-ran")
	support.Write(t, p.Root, map[string]string{".venv/bin/python3": "#!/bin/sh\necho ran >> '" + marker + "'\nexec '" + python + "' \"$@\"\n"})
	if err := os.Chmod(filepath.Join(p.Root, ".venv", "bin", "python3"), 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, p.Root, map[string]string{".git/info/exclude": ".venv/\n"})
	env := []string{"PATH=" + filepath.Join(p.Root, ".venv", "bin") + string(os.PathListSeparator) + filepath.Join(filepath.Dir(p.Log), "bin") + string(os.PathListSeparator) + os.Getenv("PATH")}
	// Started elsewhere, with a TMPDIR of its own: the project then lies in
	// no scratch folder of the start folder's sandbox (where the test's
	// own temporary folder is /tmp, it does, and the test proves less).
	elsewhere := lddtest.Temp(t)
	env = append(env, "TMPDIR="+filepath.Join(elsewhere, "tmp"))
	if err := os.MkdirAll(filepath.Join(elsewhere, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"executions", "run", "c1", "--affected", "base", "--root", p.Root}, {"executions", "prime", "--root", p.Root}} {
		r := support.Jhon(t, elsewhere, support.Env(append(append([]string{}, p.Env...), env...)...), args...)
		lddtest.Equal(t, r.Code, 0, r.Out())
		if _, err := os.Stat(marker); err == nil {
			t.Errorf("%s: the python3 the project holds ran outside the sandbox", strings.Join(args[:2], " "))
			os.Remove(marker)
		}
	}
}
