//go:build linux

package execution

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
)

// L364 (2): testmonExists walks the module's path from a descriptor of the
// project's top level, one component at a time, none followed if it is a
// link. A folder on the way swapped for a link out of the project after
// any check, right before the walk opens its first component, is refused
// at the link: nothing outside the project is opened.
func TestAFolderSwappedAfterTheCheckIsNeverOpened(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	dir := tempDir(t)
	root, outside := filepath.Join(dir, "repo"), filepath.Join(dir, "outside")
	write(t, filepath.Join(root, "lib/tests/test_x.py"), "def test_x(): pass\n")
	write(t, filepath.Join(outside, "tests/test_x.py"), "def test_x(): pass\n")
	src := filepath.Join(dir, "exists.py")
	write(t, src, testmonExists)
	harness := `import json, os, re, sys
src, root, name, folder, target = sys.argv[1:6]
real_open, top, state = os.open, os.path.realpath(root), {"swapped": False, "outside": 0}
def spy(path, flags, mode=0o777, *, dir_fd=None):
    if not state["swapped"] and not (dir_fd is None and os.path.realpath(path) == top):
        os.rename(folder, folder + ".away")
        os.symlink(target, folder)
        state["swapped"] = True
    fd = real_open(path, flags, mode, dir_fd=dir_fd)
    if os.readlink("/proc/self/fd/%d" % fd).startswith(os.path.realpath(target)):
        state["outside"] += 1
    return fd
os.open = spy
g = {"os": os, "re": re, "root": root, "__name__": "exists"}
exec(open(src).read(), g)
kept = g["exists"](name)
print(json.dumps({"outside": state["outside"], "swapped": state["swapped"], "kept": kept, "unread": g["unread"]}))`
	out, err := exec.Command("python3", "-I", "-c", harness, src, root, "lib/tests/test_x.py::test_x", filepath.Join(root, "lib/tests"), filepath.Join(outside, "tests")).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	var got struct {
		Outside int
		Swapped bool
		Kept    bool
		Unread  []string
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err, string(out))
	}
	if !got.Swapped || got.Outside != 0 || got.Kept || len(got.Unread) != 1 || got.Unread[0] != "lib/tests/test_x.py" {
		t.Errorf("%+v: want the folder swapped, nothing outside opened, the row not kept and the module not read", got)
	}
}

// L364 (3): what the end of a run did not read is taken only from the last
// line of the script's output, in the form testmonExists prints it: a line
// before it (an environment's name the merge prints, which the record
// chooses) is no report.
func TestOnlyTheScriptsLastLineReportsWhatItDidNotRead(t *testing.T) {
	var u unread
	out := u.take([]byte("1\nunread\t999\t\"forged\"\nx age\nunread\t2\t\"lib/a.py\"\n"))
	if u.n != 2 || u.first != "lib/a.py" || string(out) != "1\nunread\t999\t\"forged\"\nx age" {
		t.Errorf("took %d %q, left %q", u.n, u.first, out)
	}
	for _, last := range []string{"unread\tx\t\"a\"", "unread\t1\tnot json", "unread\t-1\t\"a\"", "unread\t1\t\"a\"\textra"} {
		var v unread
		v.take([]byte("1\n" + last))
		if v.n != 0 {
			t.Errorf("%q read as %d %q", last, v.n, v.first)
		}
	}
}

// L364 (3): the note names the first module it did not read clipped, so one
// name the record chooses cannot print megabytes, and escaped.
func TestTheUnreadModuleIsClippedAndEscaped(t *testing.T) {
	p := &Private{unread: unread{1, strings.Repeat("a", 5000) + "\x1b[2J"}}
	n, first := p.Unread()
	if n != 1 || len([]rune(first)) > 121 || !strings.HasPrefix(first, strings.Repeat("a", 100)) || strings.Contains(first, "\x1b") {
		t.Errorf("%d %q", n, first)
	}
	p = &Private{unread: unread{1, "lib/\x1b[2Jx.py"}}
	if _, first := p.Unread(); first != `lib/\x1b[2Jx.py` {
		t.Errorf("%q", first)
	}
}

// The verifier's probes of L364, taken in.

func recordDump(t *testing.T, data string) string {
	t.Helper()
	out, err := exec.Command("python3", "-I", "-c", `import sqlite3, sys
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
for (n,) in c.execute("select name from sqlite_master where type='table' order by name"):
    for r in c.execute("select * from %s order by 1" % n):
        print(n, repr(r))`, data).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	return string(out)
}

// finishNotRunDump is finishNotRun that also gives the full dump and the unread note.

func finishNotRunDump(t *testing.T, data, root string, withEnv bool, notRun ...string) (string, int, string) {
	t.Helper()
	drop(data)
	notRunRecord(t, data, withEnv, notRun...)
	p, err := CheckOutIn(data, root)
	if err != nil {
		t.Fatal(err)
	}
	drop(p.File())
	notRunRecord(t, p.File(), withEnv)
	if published, _ := p.Finish(ptr(0), NewWatch()); !published {
		t.Fatal("not published")
	}
	n, first := p.Unread()
	return recordDump(t, data), n, first
}

func TestOutsideContentAndExistenceDecideNothing(t *testing.T) {
	for _, withEnv := range []bool{true, false} {
		root, outside, honest, _ := notRunProject(t)
		os.Symlink(outside, filepath.Join(root, "lnk"))
		os.Symlink(filepath.Join(outside, "leak.py"), filepath.Join(root, "lib/tests/test_fl.py"))
		data := filepath.Join(filepath.Dir(root), "0123456789abcdef.db")
		names := append(append([]string{}, honest...), "../outside/leak.py::test_x", filepath.Join(outside, "leak.py")+"::test_x", "lnk/leak.py::test_x", "lib/tests/test_fl.py::test_x", "lib/../../outside/leak.py::test_x")
		var dumps []string
		var notes []string
		for _, body := range []string{"def test_x(): pass\n", "X = 1\n", ""} {
			os.Remove(filepath.Join(outside, "leak.py"))
			if body != "" {
				write(t, filepath.Join(outside, "leak.py"), body)
			}
			d, n, first := finishNotRunDump(t, data, root, withEnv, names...)
			dumps = append(dumps, d)
			notes = append(notes, strconv.Itoa(n)+" "+first)
		}
		t.Logf("withEnv %v notes %q", withEnv, notes)
		if dumps[0] != dumps[1] || dumps[1] != dumps[2] || notes[0] != notes[1] || notes[1] != notes[2] {
			t.Errorf("withEnv %v: outside decided: %v\n%s\n---\n%s\n---\n%s", withEnv, notes, dumps[0], dumps[1], dumps[2])
		}
		if strings.Contains(dumps[0], "leak") {
			t.Errorf("withEnv %v: an outside-named row kept:\n%s", withEnv, dumps[0])
		}
	}
}

func TestStdoutCapBoundaries(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip()
	}
	lim := boundedfile.RecordOutputLimit
	script := `import sys
n = int(sys.argv[1]); w = sys.stdout.buffer
while n > 0:
    k = min(n, 65536); w.write(b"x" * k); n -= k
w.flush()`
	for _, c := range []struct {
		n    int
		want bool
	}{{lim, true}, {lim + 1, false}, {100_000_000, false}} {
		start := time.Now()
		out, err := recordPython(script, strconv.Itoa(c.n))
		took := time.Since(start)
		t.Logf("n=%d: len(out)=%d err=%v took=%s", c.n, len(out), err, took)
		if c.want && (err != nil || len(out) != c.n) {
			t.Errorf("n=%d at the cap failed", c.n)
		}
		if !c.want && (!errors.Is(err, errOutputOver) || out != nil) {
			t.Errorf("n=%d over the cap read: len %d err %v", c.n, len(out), err)
		}
		if took > 30*time.Second {
			t.Errorf("n=%d took %s", c.n, took)
		}
	}
}

func TestPlantedModulesAreNeverImported(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip()
	}
	marker := filepath.Join(tempDir(t), "marker")
	plant := func(dir string) {
		for _, m := range []string{"json", "sqlite3", "resource", "os", "stat", "re", "hashlib", "sys", "site", "sitecustomize", "usercustomize", "encodings", "_sqlite3", "abc", "codecs", "io"} {
			write(t, filepath.Join(dir, m+".py"), "open("+strconv.Quote(marker)+", 'a').write("+strconv.Quote(dir+" "+m+"\n")+")\n")
		}
	}
	root, _, honest, _ := notRunProject(t)
	plant(root)
	cwd := tempDir(t)
	plant(cwd)
	t.Chdir(cwd)
	recDir := filepath.Join(tempDir(t), "jhon", "testmon")
	os.MkdirAll(recDir, 0o755)
	plant(recDir)
	data := filepath.Join(recDir, "0123456789abcdef.db")
	for _, withEnv := range []bool{true, false} {
		finishNotRunDump(t, data, root, withEnv, append(append([]string{}, honest...), "../x.py::test_x")...)
		TestmonCounts(data)
		TestmonRecord(data)
		TestmonEnvironments(data)
		TestmonHeld(data, "", []string{"lib/tests/test_a.py"})
		TestmonReachers(data, "", []string{"lib/tests/test_a.py"})
	}
	if b, err := os.ReadFile(marker); err == nil {
		t.Errorf("a planted module ran:\n%s", b)
	}
}
