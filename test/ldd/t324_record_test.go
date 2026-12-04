package ldd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T324 (L356, L357 F4): the python3 that reads a pytest-testmon record
// outside the sandbox is the first on PATH outside every folder a sandboxed
// command may write: one the project holds, first on PATH, never runs, and
// the next one reads the record.
func TestT324APython3InTheProjectNeverReadsTheRecord(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	equal(t, p.jhon(t, nil, "executions", "prime").Code, 0, "the record is built")
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 reads the record")
	}
	marker := filepath.Join(filepath.Dir(p.log), "planted-python3-ran")
	support.Write(t, p.root, map[string]string{"bin/python3": "#!/bin/sh\necho ran >> '" + marker + "'\nexec '" + python + "' \"$@\"\n"})
	if err := os.Chmod(filepath.Join(p.root, "bin", "python3"), 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, p.root, map[string]string{".git/info/exclude": "bin/\n"})
	path := "PATH=" + filepath.Join(p.root, "bin") + string(os.PathListSeparator) + filepath.Join(filepath.Dir(p.log), "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	p.env = append(p.env, path)
	_, tests, notes := p.plan(t, "--affected", "base")
	equal(t, tests, "testmon", "the record narrows the run: "+notes)
	noMatch(t, notes, `could not be read`)
	if _, err := os.Stat(marker); err == nil {
		t.Error("the python3 the project holds ran outside the sandbox")
	}
}

// T324 F5: a not-run test the record names in a module outside the project
// is not kept, never fails the run, and the run's note says so, once.
func TestT324ARunSaysWhenTheRecordNamedAModuleItDidNotRead(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	support.Write(t, filepath.Dir(p.root), map[string]string{"outside.py": "def test_x(): pass\n"})
	if err := os.MkdirAll(filepath.Dir(p.data), 0o755); err != nil {
		t.Fatal(err)
	}
	// The record a run built (made), with one test it holds as not run of
	// ../outside.py: a partial record.
	script := `import shutil, sqlite3, sys
shutil.copyfile(sys.argv[1], sys.argv[2])
c = sqlite3.connect(sys.argv[2])
c.execute("insert into test_execution values (100, 1, '../outside.py::test_x', null, 0, 0)")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, p.made, p.data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	r := p.jhon(t, nil, "executions", "run", "c1", "--affected", "base")
	equal(t, r.Code, 0, r.Out())
	const note = `lib: its pytest-testmon record named 1 test module Jhon does not read \(\.\./outside\.py: outside the project, reached through a link, not a regular file, or over 1 MiB\), so their tests were not kept and pytest-testmon runs them as new$`
	// Said as the project ends, and among the run's notes, as a cut run's
	// kept record is.
	match(t, r.Stdout, `(?m)^\.\.\. `+note, "the line")
	match(t, r.Stdout, `(?m)^note +`+note, "the run's note")
	equal(t, strings.Count(r.Stdout, "Jhon does not read"), 2, r.Stdout)
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
print(c.execute("select count(*) from test_execution where test_name like '%outside%'").fetchone()[0])`, p.data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	equal(t, strings.TrimSpace(string(out)), "0", "the row of a module outside the project is not kept")
}

// L364 (1): the python3 that reads the record is refused in every folder the
// sandbox of the project run may write, wherever Jhon starts: run with
// --root from another folder, a python3 in the project's .venv/bin first on
// PATH never runs, for a run and for prime.
func TestT324APython3InTheProjectNeverRunsUnderRootFromElsewhere(t *testing.T) {
	t.Parallel()
	p := newPytestProject(t)
	equal(t, p.jhon(t, nil, "executions", "prime").Code, 0, "the record is built")
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 reads the record")
	}
	marker := filepath.Join(filepath.Dir(p.log), "planted-python3-ran")
	support.Write(t, p.root, map[string]string{".venv/bin/python3": "#!/bin/sh\necho ran >> '" + marker + "'\nexec '" + python + "' \"$@\"\n"})
	if err := os.Chmod(filepath.Join(p.root, ".venv", "bin", "python3"), 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, p.root, map[string]string{".git/info/exclude": ".venv/\n"})
	env := []string{"PATH=" + filepath.Join(p.root, ".venv", "bin") + string(os.PathListSeparator) + filepath.Join(filepath.Dir(p.log), "bin") + string(os.PathListSeparator) + os.Getenv("PATH")}
	// Started elsewhere, with a TMPDIR of its own: the project then lies in
	// no scratch folder of the start folder's sandbox (where the test's
	// own temporary folder is /tmp, it does, and the test proves less).
	elsewhere := temp(t)
	env = append(env, "TMPDIR="+filepath.Join(elsewhere, "tmp"))
	if err := os.MkdirAll(filepath.Join(elsewhere, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"executions", "run", "c1", "--affected", "base", "--root", p.root}, {"executions", "prime", "--root", p.root}} {
		r := support.Jhon(t, elsewhere, support.Env(append(append([]string{}, p.env...), env...)...), args...)
		equal(t, r.Code, 0, r.Out())
		if _, err := os.Stat(marker); err == nil {
			t.Errorf("%s: the python3 the project holds ran outside the sandbox", strings.Join(args[:2], " "))
			os.Remove(marker)
		}
	}
}
