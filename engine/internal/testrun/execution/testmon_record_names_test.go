//go:build unix

package execution

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// T324 (L356, L357 F1, F2): a test's name in a pytest-testmon record is data
// a sandboxed command can write, and a run that ends over a partial record
// opens each not-run test's module to see whether the test still exists
// (keepNotRun, and testmonMerge for a record with environments). A module
// name that is absolute, holds `..`, or resolves outside the project is
// never opened; what is opened is a regular file, read without following a
// final link, without waiting, and within boundedfile.ReaderModuleLimit.
// Such a row is not kept: pytest-testmon runs a test it holds no record of,
// so it runs as a new one.

// notRunRecord makes at path a record holding lib/tests/test_a.py::test_0 as
// run and each of notRun as not run; withEnv gives it pytest-testmon's
// environment table (testmonMerge's record), without it is a record from
// before environments (keepNotRun's).
func notRunRecord(t *testing.T, path string, withEnv bool, notRun ...string) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
if sys.argv[2] == "1":
    c.executescript("create table environment (id integer primary key, environment_name text, system_packages text, python_version text); insert into environment values (1, '0123456789ab', 'pk', '3.12')")
c.execute("insert into file_fp values (1, 'lib/tests/test_a.py', x'01', 1.0, 'abc')")
c.execute("insert into test_execution values (1, 1, 'lib/tests/test_a.py::test_0', 0.5, 0, 0)")
c.execute("insert into test_execution_file_fp values (1, 1)")
for i, n in enumerate(sys.argv[3:]):
    c.execute("insert into file_fp values (?, ?, x'02', null, null)", (i + 2, n.partition("::")[0]))
    c.execute("insert into test_execution values (?, 1, ?, null, 0, 0)", (i + 2, n))
    c.execute("insert into test_execution_file_fp values (?, ?)", (i + 2, i + 2))
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text); create table if not exists environment(id integer primary key, environment_name text, system_packages text, python_version text);")
c.commit()`
	flag := "0"
	if withEnv {
		flag = "1"
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	if out, err := exec.Command("python3", append([]string{"-I", "-c", script, path, flag}, notRun...)...).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// finishNotRun runs a run over the partial record at data that holds notRun
// as not run, in the repository root, whose copy ran test_a.py alone and
// lost every not-run test (pytest-testmon forgets them), and ends it: what
// the record holds after, how long the end took, and what it did not read
// (Private.Unread). A FIFO it waits on is opened for writing, again and
// again, until it ends.
func finishNotRun(t *testing.T, data, root string, withEnv bool, fifos []string, notRun ...string) (map[string]string, time.Duration, int, string) {
	t.Helper()
	drop(data)
	notRunRecord(t, data, withEnv, notRun...)
	p, err := CheckOutIn(data, root)
	if err != nil {
		t.Fatal(err)
	}
	drop(p.File())
	notRunRecord(t, p.File(), withEnv)
	start := time.Now()
	done := make(chan bool, 1)
	go func() {
		published, _ := p.Finish(ptr(0), NewWatch())
		done <- published
	}()
	var took time.Duration
	select {
	case published := <-done:
		took = time.Since(start)
		if !published {
			t.Fatal("the run's copy was not published")
		}
	case <-time.After(5 * time.Second):
		took = time.Since(start)
		for waiting := true; waiting; {
			for _, f := range fifos {
				openFIFO(f)()
			}
			select {
			case <-done:
				waiting = false
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	n, first := p.Unread()
	return testmonRows(t, data), took, n, first
}

// notRunProject is a repository whose lib/tests/test_b.py defines test_1 and
// whose lib/tests/test_c.py no longer defines test_2, beside a folder
// outside it; and the rows a run over a record holding both as not run
// keeps, as main keeps them.
func notRunProject(t *testing.T) (root, outside string, honest []string, want map[string]string) {
	dir := tempDir(t)
	root, outside = filepath.Join(dir, "repo"), filepath.Join(dir, "outside")
	write(t, filepath.Join(root, "lib/tests/test_a.py"), "def test_0(): pass\n")
	write(t, filepath.Join(root, "lib/tests/test_b.py"), "def test_1(): pass\n")
	write(t, filepath.Join(root, "lib/tests/test_c.py"), "def test_3(): pass\n")
	os.MkdirAll(outside, 0o755)
	honest = []string{"lib/tests/test_b.py::test_1", "lib/tests/test_c.py::test_2"}
	want = map[string]string{"lib/tests/test_a.py::test_0": "ran", "lib/tests/test_b.py::test_1": "notrun"}
	return root, outside, honest, want
}

// sparse makes at path a sparse regular file of size bytes that ends with
// a definition of test_x.
func sparse(t *testing.T, path string, size int64) {
	t.Helper()
	tail := []byte("\ndef test_x(): pass\n")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt(tail, size-int64(len(tail))); err != nil {
		t.Fatal(err)
	}
}

func TestANameFromTheRecordNeverOpensAFileOutsideTheProject(t *testing.T) {
	const huge = 64 << 20
	cases := []struct {
		name string
		// plant makes what the planted name leads to, and gives the name
		// and the FIFOs a reader may wait on.
		plant func(t *testing.T, root, outside string) (name string, fifos []string)
	}{
		{"an absolute path to a FIFO", func(t *testing.T, root, outside string) (string, []string) {
			f := filepath.Join(outside, "fifo.py")
			if err := syscall.Mkfifo(f, 0o644); err != nil {
				t.Fatal(err)
			}
			return f + "::test_x", []string{f}
		}},
		{"a FIFO inside the project", func(t *testing.T, root, outside string) (string, []string) {
			f := filepath.Join(root, "lib/tests/test_fifo.py")
			if err := syscall.Mkfifo(f, 0o644); err != nil {
				t.Fatal(err)
			}
			return "lib/tests/test_fifo.py::test_x", []string{f}
		}},
		{"a FIFO in place of a folder inside the project", func(t *testing.T, root, outside string) (string, []string) {
			f := filepath.Join(root, "lib/fifo")
			if err := syscall.Mkfifo(f, 0o644); err != nil {
				t.Fatal(err)
			}
			return "lib/fifo/test_x.py::test_x", []string{f}
		}},
		{"a name with a . component", func(t *testing.T, root, outside string) (string, []string) {
			return "lib/./tests/test_b.py::test_1", nil
		}},
		{"../outside.py", func(t *testing.T, root, outside string) (string, []string) {
			write(t, filepath.Join(filepath.Dir(root), "outside.py"), "def test_x(): pass\n")
			return "../outside.py::test_x", nil
		}},
		{"a link to a folder inside the project that leads outside it", func(t *testing.T, root, outside string) (string, []string) {
			write(t, filepath.Join(outside, "leak.py"), "def test_x(): pass\n")
			if err := os.Symlink(outside, filepath.Join(root, "lib/lnk")); err != nil {
				t.Fatal(err)
			}
			return "lib/lnk/leak.py::test_x", nil
		}},
		// L364: every component is opened without following a link, so a
		// link inside the project to a folder or a module inside it is
		// refused too, its tests run as new.
		{"a link to a folder inside the project that stays inside it", func(t *testing.T, root, outside string) (string, []string) {
			if err := os.Symlink("tests", filepath.Join(root, "lib/same")); err != nil {
				t.Fatal(err)
			}
			return "lib/same/test_b.py::test_1", nil
		}},
		{"a link to a module inside the project", func(t *testing.T, root, outside string) (string, []string) {
			if err := os.Symlink("test_b.py", filepath.Join(root, "lib/tests/test_alias.py")); err != nil {
				t.Fatal(err)
			}
			return "lib/tests/test_alias.py::test_1", nil
		}},
		{"a link inside the project that leads outside it", func(t *testing.T, root, outside string) (string, []string) {
			write(t, filepath.Join(outside, "linked.py"), "def test_x(): pass\n")
			if err := os.Symlink(filepath.Join(outside, "linked.py"), filepath.Join(root, "lib/tests/test_link.py")); err != nil {
				t.Fatal(err)
			}
			return "lib/tests/test_link.py::test_x", nil
		}},
		{"an absolute path to a large file (as /dev/zero would be)", func(t *testing.T, root, outside string) (string, []string) {
			sparse(t, filepath.Join(outside, "huge.py"), huge)
			return filepath.Join(outside, "huge.py") + "::test_x", nil
		}},
		{"a module inside the project over the limit", func(t *testing.T, root, outside string) (string, []string) {
			sparse(t, filepath.Join(root, "lib/tests/test_huge.py"), huge)
			return "lib/tests/test_huge.py::test_x", nil
		}},
	}
	for _, c := range cases {
		for _, withEnv := range []bool{true, false} {
			reader := "testmonMerge"
			if !withEnv {
				reader = "keepNotRun"
			}
			t.Run(c.name+" ("+reader+")", func(t *testing.T) {
				root, outside, honest, want := notRunProject(t)
				name, fifos := c.plant(t, root, outside)
				data := filepath.Join(filepath.Dir(root), "0123456789abcdef.db")
				got, took, n, first := finishNotRun(t, data, root, withEnv, fifos, append(honest, name)...)
				if took > 5*time.Second {
					t.Errorf("the run's end waited %s on %s", took, name)
				}
				// The note clips the name (unreadShown): a long temp path, as CI's, is cut.
				module, _, _ := strings.Cut(name, "::")
				if shown := shorten(module, unreadShown); n != 1 || first != shown {
					t.Errorf("not read: %d, first %q; want 1, %q", n, first, shown)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("the record holds %v, want %v (%s not kept)", got, want, name)
				}
			})
		}
	}
}

// PRESERVE: a module inside the project keeps a not-run test it still
// defines and loses one it no longer defines, as on main, and a missing
// module or folder is no test, not one Jhon did not read; with the
// project's top level itself reached through a link, which is followed
// once, as the folder the project is.
func TestAModuleInsideTheProjectIsReadAsBefore(t *testing.T) {
	for _, withEnv := range []bool{true, false} {
		root, _, honest, want := notRunProject(t)
		link := filepath.Join(filepath.Dir(root), "repo-link")
		if err := os.Symlink("repo", link); err != nil {
			t.Fatal(err)
		}
		data := filepath.Join(filepath.Dir(root), "0123456789abcdef.db")
		got, _, n, first := finishNotRun(t, data, link, withEnv, nil, append(honest, "lib/tests/test_gone.py::test_9", "lib/gone/test_x.py::test_9")...)
		if !reflect.DeepEqual(got, want) || n != 0 {
			t.Errorf("withEnv %v: the record holds %v, want %v; not read %d (%q)", withEnv, got, want, n, first)
		}
	}
}

// F2: whether a row is kept never depends on a file outside the project:
// two runs that differ only in whether such a file defines the test leave
// the same record.
func TestWhetherARowIsKeptNeverDependsOnAFileOutsideTheProject(t *testing.T) {
	for _, withEnv := range []bool{true, false} {
		root, outside, honest, _ := notRunProject(t)
		data := filepath.Join(filepath.Dir(root), "0123456789abcdef.db")
		names := append(honest, "../outside/leak.py::test_x", filepath.Join(outside, "leak.py")+"::test_x")
		var records []map[string]string
		for _, body := range []string{"def test_x(): pass\n", "X = 1\n"} {
			write(t, filepath.Join(outside, "leak.py"), body)
			got, _, _, _ := finishNotRun(t, data, root, withEnv, nil, names...)
			records = append(records, got)
		}
		if !reflect.DeepEqual(records[0], records[1]) {
			t.Errorf("withEnv %v: an outside file's content decided the record: %v, then %v", withEnv, records[0], records[1])
		}
	}
}
