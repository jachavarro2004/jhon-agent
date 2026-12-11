package execution

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
)

// pytest-testmon's environments (T336). pytest-testmon keeps a record's
// tests under an environment it looks up by name alone (`default` unless
// named), and when the packages or the Python it finds there differ from the
// run's it deletes that environment with every test of it and runs every
// test again. One record is shared by every worktree of a repository
// (T255), and two worktrees whose packages differ would throw each other's
// tests away on every run. So a run names its environment by its packages
// and Python: each environment keeps its own tests in the one record, a
// worktree with the packages of another narrows from that one's tests at
// once, one whose packages differ from those a checkout of its stamp
// (EnvStamp) used only by which are installed narrows from that one's tests
// (Jhon's plugin copies them under the run's environment, jhon_pytest.py),
// and a worktree with other packages runs every test once.

// envExpression is pytest-testmon's `environment_expression` (an ini option
// it evaluates, so `-o` passes it): the first 12 hex digits of the SHA-256 of
// pytest-testmon's own string of the installed packages (get_system_packages,
// patch versions dropped as pytest-testmon stores them) and " python
// <major.minor.micro>": what pytest-testmon compares, so one name is one
// environment (envNameOf computes it from a stored one). A pytest-testmon
// without those functions gets the Python version alone; one whose evaluation
// fails names the environment by the error, as one name for all, which is how
// every run was before.
const envExpression = `(lambda c, v: __import__("hashlib").sha256((getattr(c, "drop_patch_version", str)(getattr(c, "get_system_packages", str)()) + " python %d.%d.%d" % tuple(v[:3])).encode()).hexdigest()[:12])(__import__("testmon.common").common, __import__("sys").version_info)`

// EnvOption is what a pytest-testmon command (Precise, Collect) passes to
// name its environment.
var EnvOption = " -o " + shq("environment_expression="+envExpression)

// envName is an environment's name as envExpression gives it.
var envName = lazyregexp.New(`^[0-9a-f]{12}$`)

// testmonEnvRows is the Python a reader of a record shares: rows(c, env) is the
// test_execution rows of the environment env as a table to select from, or
// every row when env is "" or the record names no environment. Given files
// (TestmonReachers), a native record's projection holds only what a query of
// which tests' last executions ran them needs: each test's last execution
// that ran one of them, and only its rows of their fingerprints, bulk
// inserted (P42 E4: copying all 2.7 M rows one by one took 4.9 s inside
// route-guard's 9 s). Every row is still read and its fingerprints checked.
const testmonEnvRows = `def rows(c, env, files=None):
    if c.execute("pragma user_version").fetchone()[0] == 17:
        import struct
        # Project the native record into the relations the planner reads. Only
        # connection-local tables change; the main database is open read-only.
        c.execute("begin")
        envs = dict(c.execute("select id, environment_name from main.environment"))
        paths = {(e, i): p for e, i, p in c.execute("select environment_id, id, path from main.file")}
        c.execute("create temp view file_fp as select p.id, f.environment_id, f.path filename from main.fp p join main.file f on f.id = p.file_id")
        fps = set(c.execute("select environment_id, id from file_fp"))
        c.execute("create temp table test_execution(id integer primary key, test_name, duration, failed)")
        c.execute("create temp table test_execution_file_fp(test_execution_id, fingerprint_id)")
        if files is not None:
            wanted = {r[0] for r in c.execute("select id from file_fp where filename in (%s)" % ",".join("?" * len(files)), files)}
            held = {}
            for e, i in fps:
                held.setdefault(e, set()).add(i)
            last, tid = {}, 0
        for e, f, name, duration, failed, deps in c.execute("select environment_id, file_id, name, duration, failed, deps from main.test"):
            if envs[e] != env and env:
                continue
            path = paths[e, f]
            node = path + ("::" if name and not name.startswith("::") else "") + name
            if files is not None:
                # The ids the projection of every row would give.
                tid += 1
                blob = b"" if deps is None and duration is None else deps
                if len(blob) % 4:
                    raise ValueError("unresolved testmon fingerprint")
                ids = struct.unpack("=%dI" % (len(blob) // 4), blob)
                if not held.get(e, set()).issuperset(ids):
                    raise ValueError("unresolved testmon fingerprint")
                last[node] = (tid, duration, failed, [fp for fp in ids if fp in wanted])
                continue
            tid = c.execute("insert into test_execution(test_name, duration, failed) values(?, ?, ?)", (node, duration, failed)).lastrowid
            for (fp,) in struct.iter_unpack("=I", b"" if deps is None and duration is None else deps):
                if (e, fp) not in fps:
                    raise ValueError("unresolved testmon fingerprint")
                c.execute("insert into test_execution_file_fp values(?, ?)", (tid, fp))
        if files is not None:
            c.executemany("insert into test_execution values(?, ?, ?, ?)", [(t, node, d, x) for node, (t, d, x, hit) in last.items() if hit])
            c.executemany("insert into test_execution_file_fp values(?, ?)", [(t, fp) for t, d, x, hit in last.values() for fp in hit])
        return "test_execution"
    if env:
        try:
            ids = [r[0] for r in c.execute("select id from environment where environment_name = ?", (env,))]
            return "(select * from test_execution where environment_id in (%s))" % ",".join(str(int(i)) for i in ids)
        except sqlite3.OperationalError:
            pass
    return "test_execution"`

// envNameOf is envExpression's name, from what pytest-testmon stores.
const envNameOf = `def name_of(packages, python):
    return hashlib.sha256(((packages or "") + " python " + (python or "")).encode()).hexdigest()[:12]`

// EnvStamp is what a checkout's environment is made of, as Jhon reads it
// without starting a process in it: the project's test command (its `uv run`
// options) and the uv.lock and .python-version nearest the project at
// projectPath under root, up to top. Checkouts with one stamp have had one
// environment (Remember), until a new release of a package the lock does not
// pin (what the `--with 'pytest-testmon<2.4.2'` overlay brings) gives a new one.
func EnvStamp(root, top, projectPath, command string) string {
	h := sha256.New()
	h.Write([]byte(command))
	for _, name := range []string{"uv.lock", ".python-version"} {
		h.Write([]byte{0})
		for dir := filepath.Join(root, projectPath); ; dir = filepath.Dir(dir) {
			if b, err := boundedfile.Read(filepath.Join(dir, name), boundedfile.FileLimit); err == nil {
				h.Write(b)
				break
			}
			if dir == top || dir == root && top == "" || filepath.Dir(dir) == dir {
				break
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// memoryPrefix names, beside a record, the file that says which environment
// the checkouts of a stamp last used: `<record>.env-<stamp>`, its time the
// last use.
const memoryPrefix = ".env-"

// memory is the environment a stamp's checkouts last used, and when.
type memory struct {
	env  string
	used time.Time
}

// memoryFiles are the files beside the record data that remember an
// environment.
func memoryFiles(data string) []string {
	entries, err := os.ReadDir(filepath.Dir(data))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if key, ok := strings.CutPrefix(e.Name(), filepath.Base(data)+memoryPrefix); ok && (len(key) == 16 || len(key) == 33) {
			out = append(out, filepath.Join(filepath.Dir(data), e.Name()))
		}
	}
	return out
}

// memories are the environments the record data's checkouts used, by key:
// `<stamp>-<checkout>` (checkoutKey), or a stamp alone.
// In the cache a sandboxed command may write: a file that is not a regular
// one of this user's, or names no environment, is none (openRecord).
func memories(data string) map[string]memory {
	out := map[string]memory{}
	for _, file := range memoryFiles(data) {
		f, ok := openRecord(file, boundedfile.CutMarkerLimit)
		if !ok {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, boundedfile.CutMarkerLimit))
		st, serr := f.Stat()
		f.Close()
		if env := strings.TrimSpace(string(b)); err == nil && serr == nil && envName.MatchString(env) {
			out[strings.TrimPrefix(filepath.Base(file), filepath.Base(data)+memoryPrefix)] = memory{env, st.ModTime()}
		}
	}
	return out
}

// checkoutKey is a checkout's part of a memory's key: its top level's.
func checkoutKey(top string) string {
	sum := sha256.Sum256([]byte(top))
	return hex.EncodeToString(sum[:8])
}

// Remember keeps, beside the record data, that the checkout whose top level
// is top, of stamp (EnvStamp), used the environment env, a name
// envExpression gave; any other name is not kept.
func Remember(data, stamp, top, env string) {
	if !envName.MatchString(env) || len(stamp) != 16 || os.MkdirAll(filepath.Dir(data), 0o777) != nil {
		return
	}
	// Serialize stamp writes with the publisher that removes expired stamps.
	dir, err := os.Open(filepath.Dir(data))
	if err != nil {
		return
	}
	defer dir.Close()
	if syscall.Flock(int(dir.Fd()), syscall.LOCK_EX) != nil {
		return
	}
	// Written whole each time, which makes its time the last use.
	_ = boundedfile.WriteFile(data+memoryPrefix+stamp+"-"+checkoutKey(top), []byte(env+"\n"), 0o644)
}

// Env is the environment a checkout runs pytest-testmon in, as Jhon knows it
// before the run (CurrentEnv): Name, whose tests the readers read (every
// test when ""), or New, an environment the record holds no test of;
// Dropped is why, when a run pruned it (in words: "no checkout had used it
// for 14 days"). From are the environments the record holds that the
// checkouts of its stamp used, the last used first: a run whose own
// environment is new to the record narrows from the first whose packages
// differ from its own only by which are installed (Run.Siblings); Sibling is
// whether Name is one of those and not one this checkout used.
type Env struct {
	Name    string
	New     bool
	Dropped string
	Known   []string // recorded names, not authorized sibling-copy sources
	From    []string
	Sibling bool
}

// CurrentEnv is the environment of the checkout whose top level is top, of
// stamp (EnvStamp), for the record data: the one this checkout last used
// while the record holds it, else the one a checkout of its stamp used last
// that the record holds (a new worktree narrows from a sibling's tests);
// New when the record holds none of its stamp (Dropped when a run pruned
// this checkout's or the last used one, said with why), or no checkout of
// its stamp used any; and every test (Name "") for a record no run named an
// environment in (before T336), as runs read it then.
func CurrentEnv(data, stamp, top string) Env {
	mem, pruned := memories(data), prunedOf(data)
	if len(mem) == 0 && len(pruned) == 0 {
		return Env{}
	}
	names, ok := TestmonEnvironments(data)
	if !ok {
		return Env{}
	}
	key := stamp + "-" + checkoutKey(top)
	var ofStamp []memory
	for k, m := range mem {
		if k == stamp || strings.HasPrefix(k, stamp+"-") {
			ofStamp = append(ofStamp, m)
		}
	}
	slices.SortFunc(ofStamp, func(a, b memory) int { return b.used.Compare(a.used) })
	var from []string
	for _, m := range ofStamp {
		if slices.Contains(names, m.env) && !slices.Contains(from, m.env) {
			from = append(from, m.env)
		}
	}
	own, found := mem[key]
	switch {
	case found && slices.Contains(names, own.env):
		return Env{Name: own.env, From: from}
	case len(from) > 0:
		return Env{Name: from[0], From: from, Sibling: true}
	case found:
		return Env{New: true, Dropped: pruned[own.env]}
	}
	if why, ok := pruned[key]; ok {
		return Env{New: true, Dropped: why}
	}
	if len(ofStamp) > 0 {
		return Env{New: true, Dropped: pruned[ofStamp[0].env]}
	}
	return Env{New: true, Known: slices.DeleteFunc(names, func(n string) bool { return !envName.MatchString(n) })}
}

// prunedFile beside a record names the environments runs pruned from it in
// the last EnvAge, one per line: `<key> <environment> <age|count> <unix
// time>`, the key a memory's that named it, or "-".
func prunedFile(data string) string { return data + ".pruned" }

// maxPruned bounds the lines prunedFile keeps.
const maxPruned = 256

// prunedLines are prunedFile's lines of the last EnvAge, well formed. In the
// cache a sandboxed command may write: read bounded, never through a link.
func prunedLines(data string) [][]string {
	f, ok := openRecord(prunedFile(data), boundedfile.CutMarkerLimit*16)
	if !ok {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, boundedfile.CutMarkerLimit*16))
	f.Close()
	if err != nil {
		return nil
	}
	var out [][]string
	for _, l := range strings.Split(string(b), "\n") {
		w := strings.Fields(l)
		if len(w) != 4 || !envName.MatchString(w[1]) || w[2] != "age" && w[2] != "count" {
			continue
		}
		if t, err := strconv.ParseInt(w[3], 10, 64); err == nil && time.Since(time.Unix(t, 0)) < EnvAge {
			out = append(out, w)
		}
	}
	return out
}

// prunedOf is why runs pruned environments from the record data, in words,
// by memory key and by environment.
func prunedOf(data string) map[string]string {
	out := map[string]string{}
	for _, w := range prunedLines(data) {
		why := fmt.Sprintf("no checkout had used it for %d days", int(EnvAge.Hours()/24))
		if w[2] == "count" {
			why = fmt.Sprintf("the record keeps the %d environments used last", EnvKeep)
		}
		out[w[1]] = why
		if w[0] != "-" {
			out[w[0]] = why
		}
	}
	return out
}

// notePruned adds to prunedFile the environments a run dropped, each "<name>
// <age|count>", under every key of mem (the memories before the run) that
// named it.
func notePruned(data string, mem map[string]memory, dropped []string) {
	lines := prunedLines(data)
	now := strconv.FormatInt(time.Now().Unix(), 10)
	for _, d := range dropped {
		name, why, _ := strings.Cut(d, " ")
		lines = append(lines, []string{"-", name, why, now})
		for k, m := range mem {
			if m.env == name {
				lines = append(lines, []string{k, name, why, now})
			}
		}
	}
	var b strings.Builder
	for _, w := range lines[max(0, len(lines)-maxPruned):] {
		b.WriteString(strings.Join(w, " ") + "\n")
	}
	_ = boundedfile.WriteFile(prunedFile(data), []byte(b.String()), 0o644)
}

// testmonEnvironments prints the names of a record's environments.
const testmonEnvironments = testmonReadDB + `for r in c.execute("select environment_name from environment"):
    print(r[0])`

// TestmonEnvironments are the names of the environments the record at data
// holds; ok is false when there is no record, python3 cannot read it, or it
// names none.
func TestmonEnvironments(data string) ([]string, bool) {
	out, found, err := queryRecord(testmonEnvironments, data)
	if !found || err != nil {
		return nil, false
	}
	return strings.Fields(string(out)), true
}

// testmonAdopt renames, in a run's copy (argv 1), a record's environment
// from before T336 (`default`) to the name envExpression gives its packages
// and Python, when none has it: a checkout with those packages then narrows
// from its tests, as it did before. It prints whether it renamed one, then
// the names of the copy's environments.
const testmonAdopt = `import hashlib, sqlite3, sys
` + envNameOf + `
c = sqlite3.connect(sys.argv[1])
try:
    rows = c.execute("select id, environment_name, system_packages, python_version from environment").fetchall()
except sqlite3.OperationalError:
    sys.exit(0)
names = {r[1] for r in rows}
adopted = 0
for i, name, packages, python in rows:
    new = name_of(packages, python)
    if name == "default" and new not in names:
        c.execute("update environment set environment_name = ? where id = ?", (new, i))
        names.discard(name)
        names.add(new)
        adopted = 1
c.commit()
if adopted:
    c.execute("pragma wal_checkpoint(TRUNCATE)")
c.close()
print(adopted)
for n in sorted(names):
    print(n)`

// adoptDefault runs testmonAdopt on a run's copy: envs are its
// environments then, adopted whether `default` was renamed.
func adoptDefault(file string) (envs []string, adopted bool) {
	real, ok := sqliteFile(file)
	if !ok {
		return nil, false
	}
	out, err := recordPython(testmonAdopt, real)
	if err != nil {
		return nil, false
	}
	lines := strings.Fields(string(out))
	if len(lines) == 0 {
		return nil, false
	}
	return lines[1:], lines[0] == "1"
}

// testmonMerge puts into a run's copy (argv 2) what the shared record
// (argv 1) holds that the copy lacks: an environment another run added
// meanwhile, whole, and in an environment both hold with the same packages,
// each test the copy lost (pytest-testmon forgets a module's tests it did not
// collect), as the record held it: a narrowed or cut run never leaves the
// record holding less than it held for the modules it did not collect (T336
// E4). Of a module the copy holds any test of in that environment, the run
// collected it (pytest-testmon forgets a test of a module it did not collect
// only when it forgets every test of that module) and its rows are the
// truth: a test the run no longer found there (a removed parametrization) is
// not put back. A test of the run's environment (argv
// 4; every environment's when "") is put back only while it exists under the
// rootdir (argv 3), as keepNotRun does (T299 B2). Then it drops the
// environments the policy (argv 5, prunePolicy) lets go. It prints 1, then
// each environment it dropped and why (age, count), or 0 when either file
// names no environment (a record from before environments).
var testmonMerge = `import hashlib, json, os, re, sqlite3, sys
from pathlib import Path
` + envNameOf + `
shared, copy, root, current, policy = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4], json.loads(sys.argv[5])
c = sqlite3.connect(Path(copy).as_uri() + "?mode=rw", uri=True)
c.execute("pragma foreign_keys = on")
c.execute("attach database ? as s", (Path(shared).as_uri() + "?mode=ro",))
try:
    theirs = c.execute("select id, environment_name, system_packages, python_version from s.environment").fetchall()
    ours = {r[1]: r for r in c.execute("select id, environment_name, system_packages, python_version from main.environment")}
except sqlite3.OperationalError:
    print(0)
    sys.exit(0)
if not theirs and not ours:
    print('unnamed')
    sys.exit(0)
` + testmonExists + `
c.execute("create temp table lost (sid integer primary key, env integer)")
pruned = False
dropped = []
with c:
    for sid, name, packages, python in theirs:
        mine = ours.get(name) or (ours.get(name_of(packages, python)) if name == "default" else None)
        whole = mine is None
        if whole:
            new = c.execute("insert into main.environment (environment_name, system_packages, python_version) values (?, ?, ?)", (name, packages, python)).lastrowid
            mine = ours[name] = (new, name, packages, python)
        elif (mine[2], mine[3]) != (packages, python):
            continue
        check = not whole and (not current or mine[1] == current)
        have = {r[0] for r in c.execute("select test_name from main.test_execution where environment_id = ?", (mine[0],))}
        collected = {t.partition("::")[0] for t in have}
        for tid, test in c.execute("select id, test_name from s.test_execution where environment_id = ?", (sid,)).fetchall():
            if test not in have and test.partition("::")[0] not in collected and (not check or exists(test)):
                c.execute("insert into lost values (?, ?)", (tid, mine[0]))
    c.execute("insert into main.test_execution (environment_id, test_name, duration, failed, forced) select l.env, t.test_name, t.duration, t.failed, t.forced from lost l join s.test_execution t on t.id = l.sid")
    c.execute("insert or ignore into main.file_fp (filename, method_checksums, mtime, fsha) select f.filename, f.method_checksums, max(f.mtime), f.fsha from lost l join s.test_execution_file_fp x on x.test_execution_id = l.sid join s.file_fp f on f.id = x.fingerprint_id where not exists (select 1 from main.file_fp m where m.filename = f.filename and m.fsha is f.fsha and m.method_checksums = f.method_checksums) group by f.filename, f.fsha, f.method_checksums")
    c.execute("insert or ignore into main.test_execution_file_fp (test_execution_id, fingerprint_id) select t.id, m.id from lost l join s.test_execution st on st.id = l.sid join main.test_execution t on t.environment_id = l.env and t.test_name = st.test_name join s.test_execution_file_fp x on x.test_execution_id = st.id join s.file_fp f on f.id = x.fingerprint_id join main.file_fp m on m.filename = f.filename and m.fsha is f.fsha and m.method_checksums = f.method_checksums")
    # The tests each other environment's runs skipped (jhon_pytest.py), as
    # the shared record notes them: newer than the copy's.
    try:
        c.execute("insert or replace into main.metadata select dataid, data from s.metadata where dataid like 'jhon:skipped:%' and dataid != ?", ("jhon:skipped:" + current,))
    except sqlite3.OperationalError:
        pass
    if policy["count"] and current:
        used = policy["used"]
        envs = c.execute("select id, environment_name from main.environment").fetchall()
        aged = [i for i, n in envs if n != current and n in used and used[n] < policy["now"] - policy["age"]]
        rest = sorted((e for e in envs if e[0] not in aged), key=lambda e: float("inf") if e[1] == current else used.get(e[1], -1), reverse=True)
        over = [i for i, n in rest[policy["count"]:] if n != current]
        drop = aged + over
        names = dict(envs)
        dropped = ["%s age" % names[i] for i in aged] + ["%s count" % names[i] for i in over]
        if drop:
            c.execute("delete from main.environment where id in (%s)" % ",".join("?" * len(drop)), drop)
            c.execute("delete from main.file_fp where id not in (select fingerprint_id from main.test_execution_file_fp)")
            pruned = True
c.execute("detach database s")
if pruned:
    c.execute("vacuum")
c.close()
print(1)
for d in dropped:
    print(d)
report()`

// The environments a record keeps (T336 E6): at most EnvKeep, the ones a
// checkout used last, and none no checkout used for EnvAge, the run's own
// always kept. How recently a checkout used one is what Jhon remembers
// beside the record (Remember): pytest-testmon stores no time of a run.
const (
	EnvKeep = 4
	EnvAge  = 14 * 24 * time.Hour
)

// prunePolicy is testmonMerge's policy for a run of the record data in the
// environment current, whose copy is own: when each environment was last
// used, and how many to keep. None is dropped when the run's environment is
// not known, nor while another run holds a copy of the record (othersHold);
// otherwise the memories older than EnvAge go too.
func prunePolicy(data, own, current string, mem map[string]memory) (string, []string) {
	var expired []string
	now := time.Now()
	p := struct {
		Now   float64            `json:"now"`
		Age   float64            `json:"age"`
		Count int                `json:"count"`
		Used  map[string]float64 `json:"used"`
	}{float64(now.Unix()), EnvAge.Seconds(), EnvKeep, map[string]float64{}}
	if current == "" || othersHold(data, own) {
		p.Count = 0
	}
	for stamp, m := range mem {
		p.Used[m.env] = max(p.Used[m.env], float64(m.used.Unix()))
		if p.Count > 0 && now.Sub(m.used) > EnvAge {
			expired = append(expired, stamp)
		}
	}
	b, _ := json.Marshal(p)
	return string(b), expired
}

// othersHold is whether a run other than the one whose file is own holds a
// file of the record data (a copy or a first run's, by its lock, hold).
func othersHold(data, own string) bool {
	entries, err := os.ReadDir(filepath.Dir(data))
	if err != nil {
		return true
	}
	for _, e := range entries {
		m := lockOf.FindStringSubmatch(e.Name())
		if m == nil || !strings.HasPrefix(m[1], filepath.Base(data)+".") || filepath.Join(filepath.Dir(data), m[1]) == own {
			continue
		}
		f, err := os.OpenFile(filepath.Join(filepath.Dir(data), e.Name()), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			continue
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return true
		}
	}
	return false
}

// mergeEnvironments runs testmonMerge on a run's copy of the record shared,
// root the record's rootdir ("" when not known) and env the environment the
// run used ("" when not known); false when either names no environment, or
// python3 could not run it. What it did not read of the modules the record
// names goes into u (testmonExists).
func mergeEnvironments(shared, copy, root, env string, u *unread) (afterPublish func(), ok bool) {
	// Both are in the cache a sandboxed command can write (sqliteFile, T312).
	s, ok1 := sqliteFile(shared)
	c, ok2 := sqliteFile(copy)
	if !ok1 || !ok2 {
		return nil, false
	}
	mem := memories(shared)
	policy, expired := prunePolicy(shared, copy, env, mem)
	out, err := recordPython(testmonMerge, s, c, root, env, policy)
	if err != nil {
		return nil, false
	}
	lines := strings.Split(strings.TrimSpace(string(u.take(out))), "\n")
	if lines[0] == "unnamed" {
		return nil, keepNotRun(shared, copy, root, u)
	}
	if lines[0] != "1" {
		return nil, false
	}
	return func() {
		for _, stamp := range expired {
			os.Remove(shared + memoryPrefix + stamp)
		}
		if len(lines) > 1 {
			notePruned(shared, mem, lines[1:])
		}
	}, true
}
