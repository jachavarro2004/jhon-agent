package lddtest

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// Version is the version pytest-testmon records for a file of a checkout:
// git's blob sha of its CRLF-normalized bytes, the version of a file it reads,
// which equals the index entry of a file git stores as it is (P40b E1).
func Version(content string) string {
	b := []byte(strings.ReplaceAll(content, "\r\n", "\n"))
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// The content of the two files the records here name, so that every one of
// them holds a version the checkout really had: lib/util.py as the change's
// base leaves it and the change edits, and lib/other.py as every checkout of
// the change leaves it (the change does not touch it). A record naming a
// version no tree ever had makes pytest-testmon judge the file, and Jhon's
// estimate count it (P40b E1).
const (
	BaseUtil  = "X = 2\n"
	OtherFile = "Y = 0\n"
)

// FakeRecord writes at path a pytest-testmon record as pytest-testmon 2.4.1
// leaves a run that finished ran of lib's tests and collected pending more
// (measured, T299): a test that ran has a duration and a fingerprint with
// its file's version (here of lib/other.py, OtherFile's, which the change
// does not touch); one not run yet has neither, its fingerprint its own
// module's, to be judged.
func FakeRecord(t *testing.T, path string, ran, pending int) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table environment (id integer primary key, environment_name text, system_packages text, python_version text); create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into environment values (1, 'default', '', '3.12')")
ran, pending = int(sys.argv[2]), int(sys.argv[3])
c.execute("insert into file_fp values (2, 'lib/tests/test_util.py', x'02', null, null)")
if ran:
    c.execute("insert into file_fp values (1, 'lib/other.py', x'01', 1.0, ?)", (sys.argv[4],))
for i in range(ran + pending):
    c.execute("insert into test_execution values (?, 1, ?, ?, 0, 0)", (i, "lib/tests/test_util.py::test_%d" % i, 10 if i < ran else None))
    c.execute("insert into test_execution_file_fp values (?, ?)", (i, 1 if i < ran else 2))
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text);")
c.commit()`
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("python3", "-I", "-c", script, path, strconv.Itoa(ran), strconv.Itoa(pending), Version(OtherFile)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// PartialRecord is a record of lib's 8 tests of which ran finished.
func (p *PytestProject) PartialRecord(t *testing.T, ran int) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(p.Made), "ran"+strconv.Itoa(ran)+".db")
	if !Exists(path) {
		FakeRecord(t, path, ran, 8-ran)
	}
	return path
}

const Record = "openspec/changes/c1/execution-record.json"

// Workspace has four projects: `a` (go, discovered command replaced), `b`
// (unknown made testable by its override, which fails), `c` (rust,
// override), and `d` (unknown, no override: outside R, never run). overrides
// is a list of name, command pairs, in the order config.yaml lists them.
// The code checks go and cargo discover in `a` and `c` are overridden by
// harmless commands (contracts/ldd.md, "Code checks").
func Workspace(t *testing.T, overrides ...string) string {
	t.Helper()
	if overrides == nil {
		overrides = []string{"a", "pwd", "b", "pwd; exit 3", "c", "echo ok"}
	}
	config := "test_command_override:\n"
	for i := 0; i < len(overrides); i += 2 {
		config += "  " + overrides[i] + ": " + overrides[i+1] + "\n"
	}
	config += "lint_command_override:\n  a: echo lint-a\n  c: \"true\"\nformat_command_override:\n  a: \"true\"\n  c: \"true\"\n"
	return Tree(t, map[string]string{
		"a/go.mod":                     "module example.com/a\n",
		"b/pyproject.toml":             "[project]\nname = \"b\"\n",
		"b/app.py":                     "print('b')\n",
		"c/Cargo.toml":                 "[package]\nname = \"c\"\n",
		"d/pyproject.toml":             "[project]\nname = \"d\"\n",
		"d/app.py":                     "print('d')\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         config,
	})
}

func ReadRecord(t *testing.T, root string) map[string]any {
	t.Helper()
	return Object(t, support.Read(t, filepath.Join(root, Record)))
}

func Executions(rec map[string]any) []map[string]any {
	var out []map[string]any
	for _, e := range rec["executions"].([]any) {
		out = append(out, e.(map[string]any))
	}
	return out
}

func PkgJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// NodeWorkspace is three Node packages, committed: `app` depends on `lib`
// through a file: reference, `tool` on it by name, and `other` on nothing.
// Every command is overridden to `true`.
func NodeWorkspace(t *testing.T, extra map[string]string) string {
	t.Helper()
	files := map[string]string{
		"lib/package.json":             PkgJSON(map[string]any{"name": "lib"}),
		"lib/index.js":                 "module.exports = 1;\n",
		"app/package.json":             `{"name":"app","dependencies":{"lib":"file:../lib"}}`,
		"app/index.js":                 "require('lib');\n",
		"tool/package.json":            `{"name":"tool","devDependencies":{"lib":"^1.0.0"}}`,
		"tool/index.js":                "require('lib');\n",
		"other/package.json":           PkgJSON(map[string]any{"name": "other"}),
		"other/index.js":               "module.exports = 2;\n",
		"README.md":                    "# workspace\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  lib: true\n  app: true\n  tool: true\n  other: true\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	root := Tree(t, files)
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "tag", "base")
	return root
}

// Worktree is a second worktree of the project's repository, on a branch of
// its own off feat, with its uv faked as the project's.
func (p *PytestProject) Worktree(t *testing.T) *PytestProject {
	t.Helper()
	wt := filepath.Join(Temp(t), "wt")
	support.Git(t, p.Root, "worktree", "add", "-q", "-b", "feat2", wt, "feat")
	q := *p
	q.Root = wt
	return &q
}

// OtherRecord is a record that differs from what the fake uv writes by
// default (p.made): a run that replaces the shared record with it shows.
func (p *PytestProject) OtherRecord(t *testing.T, failed int) string {
	t.Helper()
	db := filepath.Join(filepath.Dir(p.Log), "other-"+strconv.Itoa(failed)+".db")
	WriteRecord(t, db, failed)
	return db
}

// WriteRecord writes at db a record of lib's 10 tests, failed of them marked
// failed, all of which ran lib/other.py only, the version the checkout still
// has: a change to lib/util.py reaches none of them.
func WriteRecord(t *testing.T, db string, failed int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Remove(db)
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into file_fp values (1, 'lib/other.py', x'00', 0, ?)", (sys.argv[3],))
for i in range(10):
    c.execute("insert into test_execution values (?, 1, ?, 6, ?, 0)", (i, "lib/tests/test_other.py::t%d" % i, 1 if i < int(sys.argv[2]) else 0))
    c.execute("insert into test_execution_file_fp values (?, 1)", (i,))
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text); create table if not exists environment(id integer primary key, environment_name text, system_packages text, python_version text);")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, db, strconv.Itoa(failed), Version(OtherFile)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

// Shared reads the shared record's bytes.
func (p *PytestProject) Shared(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(p.Data)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// PlanJSON is a dry run's JSON, as the tests here read it.
type PlanJSON struct {
	Plan []struct {
		Project, Kind, Command string
		TimeoutMinutes         float64 `json:"timeout_minutes"`
	}
	Projects []struct {
		Project, Tests string
		FirstRun       *struct {
			Record          string
			Tests, Modules  int
			DeadlineMinutes float64 `json:"deadline_minutes"`
		} `json:"first_run"`
		FailedMarks *struct{ Failed, Total int } `json:"failed_marks"`
	}
	Notes []string
}

func (p *PytestProject) PlanJSON(t *testing.T, args ...string) PlanJSON {
	t.Helper()
	r := p.Jhon(t, nil, append([]string{"executions", "run", "c1", "--dry-run", "--json"}, args...)...)
	Equal(t, r.Code, 0, r.Stderr)
	var out PlanJSON
	if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
		t.Fatal(err, r.Stdout)
	}
	return out
}

// Untouched is Jhon's cache, every file with its bytes and mode, and the
// project's git status: what a command that writes nothing leaves as it
// found them.
func (p *PytestProject) Untouched(t *testing.T) []string {
	t.Helper()
	return append(Snapshot(t, filepath.Dir(filepath.Dir(filepath.Dir(p.Data))), true), support.Git(t, p.Root, "status", "--porcelain", "--untracked-files=all"))
}

// FakeUvScript stands in for uv: one line per call in FAKE_UV_LOG (the record
// it was told to write, then its arguments), a copy of FAKE_UV_RECORD at
// TESTMON_DATAFILE, FAKE_UV_SAY's lines as its output, the file
// FAKE_UV_READY names made once those are written, holding its pid, a wait until the file
// FAKE_UV_WAIT names exists (a test's own clock, never the wall's), a wait
// of FAKE_UV_SLEEP seconds, and pytest's exit code, FAKE_UV_EXIT, or
// FAKE_UV_EXIT_WHOLE when set for a call outside pytest-testmon. With
// FAKE_UV_SAY_FAILED set, a call that fails names a failed test in each
// module it was given, as pytest's summary does. With FAKE_UV_ENV set it says
// on the pipe of Jhon's pytest plugin, as the plugin does, that the run's
// pytest-testmon environment is that one (T336), and with FAKE_UV_FROM set,
// when Jhon named that environment among those the run may narrow from
// (JHON_PYTEST_SIBLINGS), that the run narrowed from it with one package
// present only here and FAKE_UV_SKIPPED of its skipped tests left out; with FAKE_UV_RECORD empty it leaves the record it was
// given as it is.
const FakeUvScript = `#!/bin/sh
printf '%s|%s\n' "${TESTMON_DATAFILE-}" "$*" >> "$FAKE_UV_LOG"
from=
case " ${JHON_PYTEST_SIBLINGS-} " in *" ${FAKE_UV_FROM-none} "*) from="$FAKE_UV_FROM";; esac
if [ -n "${FAKE_UV_ENV-}" ] && [ -n "${JHON_PYTEST_FD-}" ]; then printf '{"collected":1,"done":0,"module":"","recorded_left":0,"unrecorded_left":0,"spent":0,"environment":"%s","narrowed_from":"%s","only_here":1,"only_there":0,"sibling_skipped":%s}\n' "$FAKE_UV_ENV" "$from" "${FAKE_UV_SKIPPED:-0}" >&3; fi
if [ -n "${TESTMON_DATAFILE-}" ] && [ -n "${FAKE_UV_RECORD-}" ]; then cp "$FAKE_UV_RECORD" "$TESTMON_DATAFILE"; fi
if [ -n "${FAKE_UV_SAY-}" ]; then printf '%b\n' "$FAKE_UV_SAY"; fi
if [ -n "${FAKE_UV_READY-}" ]; then echo $$ > "$FAKE_UV_READY"; fi
if [ -n "${FAKE_UV_WAIT-}" ]; then while [ ! -e "$FAKE_UV_WAIT" ]; do sleep 0.05; done; fi
if [ -n "${FAKE_UV_SLEEP-}" ]; then sleep "$FAKE_UV_SLEEP"; fi
code="${FAKE_UV_EXIT:-0}"
if [ -z "${TESTMON_DATAFILE-}" ] && [ -n "${FAKE_UV_EXIT_WHOLE-}" ]; then code="$FAKE_UV_EXIT_WHOLE"; fi
if [ "$code" != 0 ] && [ -n "${FAKE_UV_SAY_FAILED-}" ]; then
  for a; do case "$a" in *.py) echo "FAILED $a::test_fails";; esac; done
fi
exit "$code"
`

// PytestProject is NodeWorkspace with `lib` a uv-run pytest project, on a
// branch `feat` off main (tagged base) whose one commit changes lib/util.py
// and its test module, with the fake uv first on PATH and a cache of its own.
type PytestProject struct {
	Root string
	// data is where Jhon keeps lib's pytest-testmon record, shared by every
	// worktree of the repository (T255); legacy is where it was kept before,
	// one per worktree.
	Data, Legacy string
	// made is what the fake uv writes as a run's record.
	Made string
	Log  string
	Env  []string
}

// TestmonData is where Jhon keeps the pytest-testmon record of the project
// at projectPath in the repository whose git common dir is common, under
// cache (execution.TestmonData).
func TestmonData(cache, common, projectPath string) string {
	sum := sha256.Sum256([]byte(common + "\x00" + projectPath))
	return filepath.Join(cache, "jhon", "testmon", hex.EncodeToString(sum[:8])+".db")
}

// Private is s with a run's private copy of a record
// (`<record>.<pid>-<n>.run`) and a first run's file
// (`<record>.<pid>.building`) named without the numbers that make each its
// own: `<record>.run`, `<record>.building`.
func Private(s string) string { return PrivateNumber.ReplaceAllString(s, ".db.$1") }

var PrivateNumber = regexp.MustCompile(`\.db\.[0-9]+(?:-[0-9]+)?\.(run|building)\b`)

func NewPytestProject(t *testing.T) *PytestProject {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	root := NodeWorkspace(t, map[string]string{
		"openspec/config.yaml": "test_command_override:\n  lib: uv run --extra dev pytest\n  app: true\n  tool: true\n  other: true\n",
		// The versions the records here name: the change edits lib/util.py
		// from what its base holds, and leaves lib/other.py as it is.
		"lib/util.py":  BaseUtil,
		"lib/other.py": OtherFile,
	})
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"lib/util.py": "X = 3\n", "lib/tests/test_util.py": "def test_x(): pass\n"})
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "the change")
	scratch := Temp(t)
	support.Write(t, scratch, map[string]string{"bin/uv": FakeUvScript})
	if err := os.Chmod(filepath.Join(scratch, "bin", "uv"), 0o755); err != nil {
		t.Fatal(err)
	}
	// What a run of pytest-testmon leaves: the change reaches 1 of 4 tests.
	made := filepath.Join(scratch, "made.db")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into file_fp values (1, 'lib/util.py', x'00', 0, ?), (2, 'lib/other.py', x'00', 0, ?)", (sys.argv[2], sys.argv[3]))
for i in range(4):
    c.execute("insert into test_execution values (?, 1, ?, 10, 0, 0)", (i, "t%d" % i))
    c.execute("insert into test_execution_file_fp values (?, ?)", (i, 1 if i < 1 else 2))
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text); create table if not exists environment(id integer primary key, environment_name text, system_packages text, python_version text);")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, made, Version(BaseUtil), Version(OtherFile)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	cache := filepath.Join(scratch, "cache")
	p := &PytestProject{Root: root, Data: TestmonData(cache, filepath.Join(root, ".git"), "lib"), Legacy: TestmonData(cache, root, "lib"),
		Made: made, Log: filepath.Join(scratch, "uv.log")}
	p.Env = []string{"PATH=" + filepath.Join(scratch, "bin") + string(os.PathListSeparator) + os.Getenv("PATH"),
		"XDG_CACHE_HOME=" + cache, "FAKE_UV_LOG=" + p.Log, "FAKE_UV_RECORD=" + made, "FAKE_UV_EXIT=0", "FAKE_UV_SLEEP=", "FAKE_UV_SAY="}
	return p
}

// Jhon runs `jhon <args>` in the project with uv faked; env overrides it.
func (p *PytestProject) Jhon(t *testing.T, env []string, args ...string) support.Result {
	t.Helper()
	return support.Jhon(t, p.Root, support.Env(append(append([]string{}, p.Env...), env...)...), args...)
}

// Calls are the fake uv's calls so far, oldest first, a private record
// named without its number (private).
func (p *PytestProject) Calls(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(p.Log)
	if err != nil {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(Private(string(b)), "\n"), "\n")
}

// Plan is a dry run's command for lib's tests, how they are narrowed, and its notes.
func (p *PytestProject) Plan(t *testing.T, args ...string) (command, tests, notes string) {
	t.Helper()
	r := p.Jhon(t, nil, append([]string{"executions", "run", "c1", "--dry-run", "--json"}, args...)...)
	Equal(t, r.Code, 0, r.Stderr)
	var out struct {
		Plan     []struct{ Project, Kind, Command string }
		Projects []struct{ Project, Tests string }
		Notes    []string
	}
	if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
		t.Fatal(err, r.Stdout)
	}
	for _, s := range out.Plan {
		if s.Project == "lib" && s.Kind == "" {
			command = Private(s.Command)
		}
	}
	for _, s := range out.Projects {
		if s.Project == "lib" {
			tests = s.Tests
		}
	}
	return command, tests, strings.Join(out.Notes, "\n")
}

// EnvExpression is the environment expression every pytest-testmon command
// Jhon builds names (T336): EnvOption as the command says it, test/ldd's
// envArgs as uv is given it.
const (
	EnvExpression = `(lambda c, v: __import__("hashlib").sha256((getattr(c, "drop_patch_version", str)(getattr(c, "get_system_packages", str)()) + " python %d.%d.%d" % tuple(v[:3])).encode()).hexdigest()[:12])(__import__("testmon.common").common, __import__("sys").version_info)`
	EnvOption     = " -o 'environment_expression=" + EnvExpression + "'"
)

// Collecting is lib's whole test command under pytest-testmon with selection
// off, writing beside the record; narrowed is its command once it has one.
func (p *PytestProject) Collecting() string {
	return "mkdir -p '" + filepath.Dir(p.Data) + "' && TESTMON_DATAFILE='" + p.Data + ".building' uv run --with 'pytest-testmon==2.4.1' --extra dev pytest --testmon-noselect --rootdir='" + p.Root + "'" + EnvOption
}

func (p *PytestProject) Narrowed() string {
	return "mkdir -p '" + filepath.Dir(p.Data) + "' && TESTMON_DATAFILE='" + p.Data + "' uv run --with 'pytest-testmon==2.4.1' --extra dev pytest --testmon --rootdir='" + p.Root + "'" + EnvOption
}

func NotesOf(t *testing.T, stdout string) []string {
	t.Helper()
	var out struct{ Notes []string }
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err, stdout)
	}
	return out.Notes
}

// Cut runs lib's first run under a deadline it cannot meet, cut before
// pytest-testmon recorded any test it ran (a cut that kept some is
// executions_cut_test.go's).
func (p *PytestProject) Cut(t *testing.T) support.Result {
	t.Helper()
	return p.Jhon(t, []string{"FAKE_UV_SLEEP=30", "FAKE_UV_RECORD=" + p.PartialRecord(t, 0)}, "executions", "run", "c1", "--affected", "base", "--json", "--timeout", "0.01")
}

// SliceCommit is the route guard's answer to the commit that closes a slice
// of the `delivery: change` project at root.
func SliceCommit(t *testing.T, root string) support.Result {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "git add -A && git commit -m 'slice 1'"},
		"cwd": root, "permission_mode": "default"})
	return support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "route-guard"}, Env: support.Env(), Stdin: string(payload)})
}

const (
	OpenSlice   = "## Slice 1: a\n\nDelivers: CA-01\n\n- [ ] 1.1 a\n"
	ClosedSlice = "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n"
)

// Sliced makes the pytest project a `delivery: change` whose change has one
// open slice, committed and tagged `slice`: what changes after it touches no
// test module. lib is its only testable project, so a run that runs none of
// lib's tests holds no execution.
func (p *PytestProject) Sliced(t *testing.T) {
	t.Helper()
	support.Write(t, p.Root, map[string]string{
		"openspec/config.yaml":         "test_command_override:\n  lib: uv run --extra dev pytest\ndelivery: change\n",
		"openspec/changes/c1/tasks.md": OpenSlice,
		"lib/other.py":                 "Y = 1\n",
	})
	support.Git(t, p.Root, "add", "-A")
	support.Git(t, p.Root, "commit", "-q", "-m", "the slice starts")
	support.Git(t, p.Root, "tag", "slice")
}

// WideRecord gives lib a usable pytest-testmon record in which lib/util.py
// reaches test_x for twelve minutes, past WideSeconds, and test_untouched, in
// the same module, reaches only lib/other.py; and adds a new test module the
// record holds no test of. It returns the record, for FAKE_UV_RECORD.
func (p *PytestProject) WideRecord(t *testing.T) string {
	t.Helper()
	wide := filepath.Join(filepath.Dir(p.Log), "wide.db")
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into file_fp values (1, 'lib/util.py', x'00', 0, ?), (2, 'lib/other.py', x'00', 0, ?)", (sys.argv[2], sys.argv[3]))
c.execute("insert into test_execution values (1, 1, 'lib/tests/test_util.py::test_x', 720, 0, 0), (2, 1, 'lib/tests/test_util.py::test_untouched', 1, 0, 0), (3, 1, 'lib/tests/test_other.py::test_z', 1, 0, 0)")
c.execute("insert into test_execution_file_fp values (1, 1), (2, 2), (3, 2)")
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text); create table if not exists environment(id integer primary key, environment_name text, system_packages text, python_version text);")
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", script, wide, Version(BaseUtil), Version(OtherFile)).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	b, err := os.ReadFile(wide)
	if err != nil {
		t.Fatal(err)
	}
	support.Write(t, filepath.Dir(p.Data), map[string]string{filepath.Base(p.Data): string(b)})
	support.Write(t, p.Root, map[string]string{"lib/tests/test_new.py": "def test_new(): pass\n"})
	return wide
}

// RedGreenRuns runs change's tests failing (RED), then passing (GREEN).
func RedGreenRuns(t *testing.T, root, change string) {
	t.Helper()
	support.Write(t, root, map[string]string{"red": ""})
	Equal(t, JhonGit(t, root, "executions", "run", change, "--force").Code, 1, "RED")
	os.Remove(filepath.Join(root, "red"))
	r := JhonGit(t, root, "executions", "run", change, "--force")
	Equal(t, r.Code, 0, "GREEN", r.Stderr)
}

func LightVerifyNotes(t *testing.T, recordPath string) []any {
	t.Helper()
	notes, _ := Object(t, support.Read(t, recordPath))["light_verify"].([]any)
	return notes
}
