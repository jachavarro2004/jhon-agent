package execution

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
)

// keepCut makes file, a run file pytest-testmon wrote in a run that did not
// end (its deadline, a stop, a crash), the record at data when it is worth
// more (a regular file, never a link, regularRun) (T299): a sound pytest-testmon record with tests a run finished, more
// of them than the record holds (none when there is none), whose failures
// are not the test environment's (w's Refusal; w is nil for a run nobody
// watched to its end). A test it holds as not run yet is selected by the
// next run, so a kept file never lets a test that did not run count as
// run. kept is what the record holds then; file is left in place when not
// kept, for its caller to drop. With env (the environment the run used,
// T336) the tests counted are that environment's: a cut run of an
// environment new to the record is worth more than none, and the other
// environments' tests are kept as the record holds them (mergeEnvironments).
// What it did not read of the modules the record names goes into u.
func keepCut(file, data, root string, w *Watch, env string, u *unread, expected os.FileInfo, completed []string) (kept Counts, ok bool, refused string) {
	if refused = w.Refusal(); refused != "" {
		return Counts{}, false, refused
	}
	if !regularRun(file) {
		return Counts{}, false, ""
	}
	c, sound := TestmonCountsIn(file, env)
	if !sound || c.Ran == 0 {
		return Counts{}, false, ""
	}
	had, ok := TestmonCountsIn(data, env)
	if ok && had.Ran >= c.Ran {
		return Counts{}, false, ""
	}
	if ok, why := publishObserved(file, data, expected, root, env, u, completed); !ok {
		return Counts{}, false, publishNote(why)
	}
	if now, sound := TestmonCountsIn(data, env); sound {
		c = now
	}
	os.Remove(cutFile(data))
	return c, true, ""
}

// keepNotRun puts back into the run file copy, which goes on from the
// partial record at shared, the tests shared holds as not run yet that copy
// lost (pytest-testmon forgets a test of a module it did not collect when
// that module holds no test that ran), as they were: not run. A row goes
// from not run to run, never away while its test still exists: when root
// (the record's rootdir) is given, a test whose module or function is gone
// from it is let go (T299 B2), and so is one whose module it does not read
// (testmonExists), which goes into u.
func keepNotRun(shared, copy, root string, u *unread) bool {
	// Both are in the cache a sandboxed command can write: neither is read
	// nor written through anything planted there (sqliteFile, T312).
	s, ok1 := sqliteFile(shared)
	c, ok2 := sqliteFile(copy)
	if !ok1 || !ok2 {
		return false
	}
	out, err := recordPython(testmonKeepNotRun, s, c, root)
	if err == nil {
		u.take(out)
	}
	return err == nil
}

// testmonExists is what keepNotRun's and testmonMerge's scripts share
// (T324): exists(name) is whether the test name (`<module>::<test>`) is
// still defined under the rootdir root (always, when root is ""). The
// module's name is the record's, which a sandboxed command can write, so
// the module is reached from a descriptor of root, opened once (root itself
// may be a link), one component at a time, none followed if it is a link
// (L364): a folder without waiting for one that is none, the module without
// waiting, read only as a regular file within
// boundedfile.ReaderModuleLimit. A name with an empty, `.` or `..`
// component (an absolute one too) opens nothing. So nothing outside the
// project is opened, whatever a sandboxed command swaps meanwhile, and a
// link inside the project, to a folder or a module inside it, is not
// followed either. A component that is not there is no test, as before;
// any other module is not read, its test is not kept (pytest-testmon runs a
// test it holds no record of, as new), and report() says how many and the
// first, always as the script's last line: `unread\t<how many>\t<the
// first, as JSON>` (unread.take).
var testmonExists = `import json, stat
LIMIT = ` + strconv.Itoa(boundedfile.ReaderModuleLimit) + `
FOLLOW_NONE = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_CLOEXEC", 0)
unread = []
top = []
def refuse(module):
    if module not in unread:
        unread.append(module)
def module_text(module):
    parts = module.split("/")
    if any(p in ("", ".", "..") for p in parts):
        return refuse(module)
    fds = []
    try:
        if not top:
            top.append(os.open(root, os.O_RDONLY | os.O_DIRECTORY | getattr(os, "O_CLOEXEC", 0)))
        for p in parts[:-1]:
            fds.append(os.open(p, FOLLOW_NONE | os.O_DIRECTORY, dir_fd=(fds or top)[-1]))
        fds.append(os.open(parts[-1], FOLLOW_NONE | getattr(os, "O_NONBLOCK", 0), dir_fd=(fds or top)[-1]))
        if not stat.S_ISREG(os.fstat(fds[-1]).st_mode):
            return refuse(module)
        data = b""
        while len(data) <= LIMIT:
            chunk = os.read(fds[-1], LIMIT + 1 - len(data))
            if not chunk:
                break
            data += chunk
        if len(data) > LIMIT:
            return refuse(module)
    except FileNotFoundError:
        return None
    except (OSError, ValueError):
        return refuse(module)
    finally:
        for fd in fds:
            os.close(fd)
    return data.decode("utf-8", "replace")
def exists(name):
    if not root:
        return True
    module, _, rest = name.partition("::")
    text = module_text(module)
    if text is None:
        return False
    func = re.sub(r"\[.*$", "", rest.split("::")[-1])
    return re.search(r"def\s+" + re.escape(func) + r"\s*\(", text) is not None
def report():
    print("unread\t%d\t%s" % (len(unread), json.dumps(unread[0] if unread else "")))
`

// unread is what the end of a run did not read of the test modules its
// record names (testmonExists): how many, and the first.
type unread struct {
	n     int
	first string
}

// unreadLine is testmonExists's report as it prints it.
var unreadLine = lazyregexp.New(`^unread\t([0-9]{1,9})\t("(?:[^"\\]|\\.)*")$`)

// take adds to u what a script's output says it did not read, and is the
// output without that report. Only the output's last line is the report:
// testmonExists prints it last, always, so a line before it (an
// environment's name the merge prints, which the record chooses) is never
// one. A nil u takes nothing.
func (u *unread) take(out []byte) []byte {
	text := strings.TrimRight(string(out), "\n")
	rest, last, _ := cutLast(text, "\n")
	m := unreadLine.FindStringSubmatch(last)
	if m == nil {
		return out
	}
	var first string
	if n, err := strconv.Atoi(m[1]); u != nil && err == nil && n > 0 && json.Unmarshal([]byte(m[2]), &first) == nil {
		if u.n == 0 {
			u.first = first
		}
		u.n += n
	}
	return []byte(rest)
}

// cutLast is s cut around its last sep: what comes before and after it; with
// no sep, before is "" and after is s.
func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return "", s, false
}

// testmonKeepNotRun copies the not-run rows of a record (argv 1) that a run
// file (argv 2) lost into it, in the run file's environment; argv 3 is the
// rootdir whose files say a test still exists, or "".
var testmonKeepNotRun = `import os, re, sqlite3, sys
from pathlib import Path
shared, copy, root = sys.argv[1], sys.argv[2], sys.argv[3]
s = sqlite3.connect(Path(shared).as_uri() + "?mode=ro", uri=True)
c = sqlite3.connect(copy)
names = {r[0] for r in c.execute("select test_name from test_execution")}
env = c.execute("select environment_id from test_execution order by id desc limit 1").fetchone()
if env is None:
    env = s.execute("select environment_id from test_execution order by id desc limit 1").fetchone()
` + testmonExists + `
with c:
    for tid, name in s.execute("select id, test_name from test_execution where duration is null").fetchall():
        if name in names or env is None or not exists(name):
            continue
        new = c.execute("insert into test_execution (environment_id, test_name, duration, failed, forced) values (?, ?, null, 0, null)", (env[0], name)).lastrowid
        for filename, checksums, fsha, mtime in s.execute("select f.filename, f.method_checksums, f.fsha, f.mtime from test_execution_file_fp x join file_fp f on f.id = x.fingerprint_id where x.test_execution_id = ?", (tid,)).fetchall():
            row = c.execute("select id from file_fp where filename = ? and fsha is ? and method_checksums = ?", (filename, fsha, checksums)).fetchone()
            fp = row[0] if row else c.execute("insert into file_fp (filename, method_checksums, mtime, fsha) values (?, ?, ?, ?)", (filename, checksums, mtime, fsha)).lastrowid
            c.execute("insert or ignore into test_execution_file_fp values (?, ?)", (new, fp))
c.close()
report()`
