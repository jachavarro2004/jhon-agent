// `jhon executions run <change>` (contracts/ldd.md, "Test runs").
//
// For every selected testable project it runs the resolved command through
// `sh -c` in the project's directory, sequentially, continuing after a
// failure or a timeout, streaming the output, and records each exit code. The
// record lands at a fixed path in the change directory, rewritten after every
// project. `--dry-run` runs and writes nothing.
//
// Every command in these fixtures is harmless shell run inside a temporary
// directory: `pwd`, `exit 3`, `echo ok`, `touch`.
package executions

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// testRuns are the record's test-command executions, its code checks left out.
func testRuns(rec map[string]any) []map[string]any {
	var out []map[string]any
	for _, e := range lddtest.Executions(rec) {
		if _, check := e["kind"]; !check {
			out = append(out, e)
		}
	}
	return out
}

// The fake runner observes the scheduler and environment inside each project.
func TestExecutionsLowersSuitePriorityOnceWithoutChangingJSON(t *testing.T) {
	const runner = `printf 'observed=%s:%d:%s\n' "$0" "$(ps -o ni= -p $$)" "$PYTEST_XDIST_AUTO_NUM_WORKERS"`
	parent, err := exec.Command("ps", "-o", "ni=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Fatal(err)
	}
	ni, err := strconv.Atoi(strings.TrimSpace(string(parent)))
	if err != nil {
		t.Fatal(err)
	}
	limit := max(1, runtime.NumCPU()/2)
	for _, tc := range []struct {
		env     string
		workers int
	}{{"999999", limit}, {"1", 1}, {"invalid", limit}, {"0", limit}, {"-2", limit}, {"+3", min(3, limit)}} {
		t.Run(tc.env, func(t *testing.T) {
			t.Setenv("PYTEST_XDIST_AUTO_NUM_WORKERS", tc.env)
			root := lddtest.Workspace(t, "a", runner, "b", runner, "c", runner)
			r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--jobs", "2", "--json")
			lddtest.Equal(t, r.Code, 0, r.Stderr)
			lddtest.Equal(t, lddtest.Object(t, r.Stdout)["record"], lddtest.Record)
			observed := fmt.Sprintf("observed=sh:%d:%d", min(19, ni+10), tc.workers)
			notice := fmt.Sprintf("suite priority lowered; xdist auto <= %d", tc.workers)
			counts := map[string]int{}
			for _, line := range strings.Split(r.Stderr, "\n") {
				counts[line]++
			}
			lddtest.Equal(t, counts[observed], 3, r.Stderr)
			lddtest.Equal(t, counts[notice], 1, r.Stderr)
			for _, step := range testRuns(lddtest.ReadRecord(t, root)) {
				lddtest.Equal(t, step["command"], runner)
			}
		})
	}
}

func TestExecutionsNoPriorityNoticeWhenNoSuiteStarts(t *testing.T) {
	root := lddtest.Workspace(t, "a", "true", "b", "true", "c", "true")
	support.GitRepo(t, root)
	run := func(args ...string) support.Result {
		t.Helper()
		r := lddtest.JhonGit(t, root, append([]string{"executions", "run", "c1", "--json"}, args...)...)
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		lddtest.Object(t, r.Stdout)
		return r
	}
	const notice = "suite priority lowered; xdist auto <= "
	dry := run("--dry-run")
	lddtest.Equal(t, strings.Contains(dry.Stderr, notice), false, dry.Stderr)
	first := run()
	lddtest.Equal(t, strings.Count(first.Stderr, notice), 1, first.Stderr)
	again := run()
	lddtest.Equal(t, strings.Contains(again.Stderr, notice), false, again.Stderr)
	steps := lddtest.Executions(lddtest.ReadRecord(t, root))
	lddtest.Equal(t, len(steps), 7)
	for _, step := range steps {
		lddtest.Equal(t, step["reused"], true, step)
	}
}

// Some projects supply a shell wrapper (e.g. the cut-run fixtures); the
// priority change must not add an argument or change what $0 reports.
func TestExecutionsKeepsTheWrappedShellArguments(t *testing.T) {
	dir := t.TempDir()
	support.Write(t, dir, map[string]string{"sh": "#!/bin/sh\nexec /bin/bash \"$@\"\n"})
	if err := os.Chmod(filepath.Join(dir, "sh"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	const command = `printf 'shell=%s args=%s\n' "$0" "$#"`
	root := lddtest.Workspace(t, "a", command, "b", command, "c", command)
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, len(regexp.MustCompile(`(?m)^shell=/bin/bash args=0$`).FindAllString(r.Stderr, -1)), 3, r.Stderr)
}

func TestExecutionsRunsEachProject(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t)
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json")
	lddtest.Equal(t, r.Code, 1, "a failed execution is a non-zero exit, after the record is written")
	// `pwd` proves the working directory; in --json mode the commands' own
	// output streams to stderr so stdout stays one JSON document.
	lddtest.Match(t, r.Stderr, `(?m)^`+regexp.QuoteMeta(filepath.Join(root, "a"))+`$`)
	lddtest.Match(t, r.Stderr, `(?m)^`+regexp.QuoteMeta(filepath.Join(root, "b"))+`$`)
	lddtest.Match(t, r.Stderr, `(?m)^ok$`, "the project after the failing one still ran")
	out := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, out["record"], lddtest.Record)
	rec := lddtest.ReadRecord(t, root)
	lddtest.Equal(t, rec["schema"], strings.Join(lddtest.Vocab(t, "execution_record_schema"), ", "))
	ts, _ := rec["timestamp"].(string)
	if _, err := time.Parse(time.RFC3339, ts); err != nil {
		t.Errorf("timestamp %q: %v", ts, err)
	}
	var got []map[string]any
	for _, e := range lddtest.Executions(rec) {
		if d, ok := e["duration_ms"].(float64); !ok || d != math.Trunc(d) {
			t.Errorf("duration_ms %v is not an integer", e["duration_ms"])
		}
		e = maps.Clone(e)
		delete(e, "duration_ms")
		got = append(got, e)
	}
	lddtest.Equal(t, got, []map[string]any{
		{"project": "a", "command": "pwd", "cwd": "a", "exit_code": 0.0, "status": "pass"},
		{"project": "a", "kind": "lint", "command": "echo lint-a", "cwd": "a", "exit_code": 0.0, "status": "pass"},
		{"project": "a", "kind": "format", "command": "true", "cwd": "a", "exit_code": 0.0, "status": "pass"},
		{"project": "b", "command": "pwd; exit 3", "cwd": "b", "exit_code": 3.0, "status": "fail", "output_tail": filepath.Join(root, "b")},
		{"project": "c", "command": "echo ok", "cwd": "c", "exit_code": 0.0, "status": "pass"},
		{"project": "c", "kind": "lint", "command": "true", "cwd": "c", "exit_code": 0.0, "status": "pass"},
		{"project": "c", "kind": "format", "command": "true", "cwd": "c", "exit_code": 0.0, "status": "pass"},
	})
	lddtest.Equal(t, out["executions"], rec["executions"])
}

// A run that did not pass keeps the end of its output and the tests it
// names as failed, so what failed is read from the record, not found again
// by a run outside jhon.
func TestExecutionsRecordWhatFailed(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "printf 'collected 3 items\\nFAILED tests/test_a.py::test_x - assert 1 == 2\\nERROR tests/test_b.py::test_y\\n'; exit 1", "b", "echo fine")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, 1)
	for _, e := range lddtest.Executions(lddtest.ReadRecord(t, root)) {
		if e["project"] == "a" && e["kind"] == nil {
			lddtest.Equal(t, e["failed_tests"], []any{"tests/test_a.py::test_x", "tests/test_b.py::test_y"})
			lddtest.Match(t, e["output_tail"].(string), `FAILED tests/test_a.py::test_x - assert 1 == 2`)
		}
		if e["status"] == "pass" && (e["output_tail"] != nil || e["failed_tests"] != nil) {
			t.Errorf("a pass keeps no output: %v", e)
		}
	}
}

func TestExecutionsHumanReport(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "pwd", "c", "true", "b", "true")
	r := lddtest.JhonGit(t, root, "executions", "run", "c1")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Match(t, r.Stdout, `(?m)^`+regexp.QuoteMeta(filepath.Join(root, "a"))+`$`, "command output reaches the terminal")
	m := regexp.MustCompile(`(?m)^record\s+(\S+)$`).FindStringSubmatch(r.Stdout)
	if m == nil {
		t.Fatalf("no record line:\n%s", r.Stdout)
	}
	lddtest.Equal(t, m[1], lddtest.Record, r.Stdout)
}

func TestExecutionsDryRun(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "touch ran-a", "b", "touch ran-b", "c", "true")
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--dry-run")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Match(t, r.Stdout, `touch ran-a`)
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta(filepath.Join(root, "b")))
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta(lddtest.Record))
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, "a", "ran-a")), false, "nothing ran")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, "b", "ran-b")), false, "nothing ran")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, lddtest.Record)), false, "nothing was written")
}

func TestExecutionsUnknownChange(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "touch ran-a", "b", "true", "c", "true")
	for _, change := range []string{"ghost", "archive", "../c1"} {
		lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", change).Code, 2, change)
		lddtest.Equal(t, lddtest.Exists(filepath.Join(root, "a", "ran-a")), false, change)
	}
	// T146 (L1211): with none named, the change status selects runs, named first.
	r := lddtest.JhonGit(t, root, "executions", "run")
	lddtest.Equal(t, r.Code, 0, "the selected change runs", r.Out())
	lddtest.Match(t, r.Stdout, `^jhon executions: change c1\b`)
}

// ── the tested revision ─────────────────────────────────────────────────────
// The record names what was tested: HEAD, HEAD's tree, and whether the working
// tree was clean. Identity is the tree; a dirty tree never enables delivery.

// committed is the workspace above, committed: a git repository whose
// working tree is clean.
func committed(t *testing.T, overrides ...string) string {
	t.Helper()
	root := lddtest.Workspace(t, overrides...)
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "workspace")
	return root
}

var allTrue = []string{"a", "true", "b", "true", "c", "true"}

func TestExecutionsRecordsCandidate(t *testing.T) {
	t.Parallel()
	root := committed(t, allTrue...)
	head := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	treeID := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD^{tree}"))
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	for _, got := range []map[string]any{lddtest.Object(t, r.Stdout), lddtest.ReadRecord(t, root)} {
		lddtest.Equal(t, got["candidate_commit"], head)
		lddtest.Equal(t, got["candidate_tree"], treeID)
		lddtest.Equal(t, got["working_tree_clean"], true)
	}
}

func TestExecutionsUncommittedFileUnclean(t *testing.T) {
	t.Parallel()
	root := committed(t, allTrue...)
	support.Write(t, root, map[string]string{"a/new.go": "package a\n"})
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["working_tree_clean"], false)
}

func TestExecutionsOutsideGit(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, allTrue...)
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	for _, got := range []map[string]any{lddtest.Object(t, r.Stdout), lddtest.ReadRecord(t, root)} {
		lddtest.Equal(t, got["candidate_commit"], "unknown")
		lddtest.Equal(t, got["candidate_tree"], "unknown")
		lddtest.Equal(t, got["working_tree_clean"], "unknown")
	}
}

// ── proportional verification: deadline, affected selection, post-run identity ──

func TestExecutionsTimeout(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "(sleep 1; touch late) & wait", "b", "true", "c", "echo ok")
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json", "--timeout", "0.01")
	lddtest.Equal(t, r.Code, 1, r.Stderr)
	rec := lddtest.ReadRecord(t, root)
	lddtest.Equal(t, rec["timeout_minutes"], 0.01)
	lddtest.Equal(t, rec["complete"], true)
	var got [][]any
	for _, e := range testRuns(rec) {
		got = append(got, []any{e["project"], e["status"], e["exit_code"]})
	}
	lddtest.Equal(t, got, [][]any{{"a", "timeout", nil}, {"b", "pass", 0.0}, {"c", "pass", 0.0}})
	time.Sleep(1500 * time.Millisecond)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, "a", "late")), false, "the timed-out project's children were killed")
}

func TestExecutionsDefaultAndInvalidTimeout(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, allTrue...)
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--json").Code, 0)
	lddtest.Equal(t, lddtest.ReadRecord(t, root)["timeout_minutes"], 20.0)
	for _, bad := range []string{"0", "-1", "soon"} {
		lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--timeout", bad).Code, 2, bad)
	}
}

func TestExecutionsPartialResults(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "true", "b", "exit 3", "c", "cp ../openspec/changes/c1/execution-record.json ../seen.json")
	// One at a time, so c sees what ran before it.
	lddtest.JhonGit(t, root, "executions", "run", "c1", "--json", "--jobs", "1")
	seen := lddtest.Object(t, support.Read(t, filepath.Join(root, "seen.json")))
	lddtest.Equal(t, seen["complete"], false)
	var projects []any
	for _, e := range testRuns(seen) {
		projects = append(projects, e["project"])
	}
	lddtest.Equal(t, projects, []any{"a", "b"})
	lddtest.Equal(t, lddtest.ReadRecord(t, root)["complete"], true)
}

func TestExecutionsFullScope(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, allTrue...)
	lddtest.JhonGit(t, root, "executions", "run", "c1", "--json")
	lddtest.Equal(t, lddtest.ReadRecord(t, root)["scope"], "full")
	lddtest.Equal(t, lddtest.ReadRecord(t, root)["base"], nil)
}

func TestExecutionsCandidateReadAfterRun(t *testing.T) {
	t.Parallel()
	clean := committed(t, allTrue...)
	lddtest.Equal(t, lddtest.JhonGit(t, clean, "executions", "run", "c1", "--json").Code, 0)
	rc := lddtest.ReadRecord(t, clean)
	lddtest.Equal(t, rc["dirty"], false, "the record's own file never makes the run dirty")
	lddtest.Equal(t, rc["after"], map[string]any{"candidate_commit": rc["candidate_commit"], "candidate_tree": rc["candidate_tree"], "working_tree_clean": true})

	root := committed(t, "a", "true", "b", "touch made-by-b", "c", "true")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--json").Code, 0)
	rd := lddtest.ReadRecord(t, root)
	lddtest.Equal(t, rd["working_tree_clean"], true)
	lddtest.Equal(t, rd["after"].(map[string]any)["working_tree_clean"], false)
	lddtest.Equal(t, rd["dirty"], true)
}

func ran(t *testing.T, root string) []string {
	t.Helper()
	out := []string{}
	for _, e := range lddtest.Executions(lddtest.ReadRecord(t, root)) {
		out = append(out, e["project"].(string))
	}
	slices.Sort(out)
	return out
}

func TestExecutionsAffected(t *testing.T) {
	t.Parallel()
	root := lddtest.NodeWorkspace(t, nil)
	support.Write(t, root, map[string]string{"lib/index.js": "module.exports = 3;\n"})
	support.Git(t, root, "commit", "-qam", "change lib")
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json", "--affected", "base")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, ran(t, root), []string{"app", "lib", "tool"})
	rec := lddtest.ReadRecord(t, root)
	lddtest.Equal(t, rec["scope"], "affected")
	lddtest.Equal(t, rec["base"], "base")
	why := map[string]string{}
	for _, s := range rec["selection"].([]any) {
		m := s.(map[string]any)
		why[m["project"].(string)], _ = m["reason"].(string)
	}
	lddtest.Match(t, why["lib"], `lib/index\.js`)
	lddtest.Match(t, why["app"], `depends on lib`)
	lddtest.Match(t, why["tool"], `depends on lib`)
}

func TestExecutionsAffectedUncommittedAndOpenspec(t *testing.T) {
	t.Parallel()
	root := lddtest.NodeWorkspace(t, nil)
	support.Write(t, root, map[string]string{
		"other/new.js":                 "x\n",
		"openspec/changes/c1/tasks.md": "- [x] done\n- [x] more\n",
	})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--json", "--affected", "base").Code, 0)
	lddtest.Equal(t, ran(t, root), []string{"other"})

	quiet := lddtest.NodeWorkspace(t, nil)
	support.Write(t, quiet, map[string]string{"openspec/changes/c1/tasks.md": "- [x] done\n- [x] more\n"})
	lddtest.JhonGit(t, quiet, "executions", "run", "c1", "--json", "--affected", "base")
	lddtest.Equal(t, ran(t, quiet), []string{}, "a change confined to openspec/ affects no project")
	lddtest.Equal(t, lddtest.ReadRecord(t, quiet)["scope"], "affected")
}

func TestExecutionsAffectedOutsideEveryProject(t *testing.T) {
	t.Parallel()
	root := lddtest.NodeWorkspace(t, nil)
	support.Write(t, root, map[string]string{"Makefile": "all:\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--json", "--affected", "base").Code, 0)
	lddtest.Equal(t, ran(t, root), []string{"app", "lib", "other", "tool"})
	rec := lddtest.ReadRecord(t, root)
	lddtest.Equal(t, rec["scope"], "full")
	lddtest.Equal(t, lddtest.AnyMatch(rec["scope_reasons"], `Makefile`), true, lddtest.PkgJSON(rec["scope_reasons"]))

	// Documentation outside every project is test input only to the tests that name it.
	docs := lddtest.NodeWorkspace(t, nil)
	support.Write(t, docs, map[string]string{"README.md": "# changed\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, docs, "executions", "run", "c1", "--json", "--affected", "base").Code, 0)
	lddtest.Equal(t, ran(t, docs), []string{}, "a document no test reads affects no project")
}

func TestExecutionsAffectedIncompleteDependencies(t *testing.T) {
	t.Parallel()
	root := lddtest.NodeWorkspace(t, map[string]string{"other/package.json": "{ not json"})
	support.Write(t, root, map[string]string{"lib/index.js": "module.exports = 4;\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1", "--json", "--affected", "base").Code, 0)
	lddtest.Equal(t, ran(t, root), []string{"app", "lib", "other", "tool"})
	rec := lddtest.ReadRecord(t, root)
	lddtest.Equal(t, rec["scope"], "full")
	lddtest.Equal(t, lddtest.AnyMatch(rec["scope_reasons"], `other/package\.json`), true, lddtest.PkgJSON(rec["scope_reasons"]))
}

func TestExecutionsAffectedUnresolvedBase(t *testing.T) {
	t.Parallel()
	root := lddtest.NodeWorkspace(t, nil)
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--affected", "no-such-ref")
	lddtest.Equal(t, r.Code, 2)
	lddtest.Match(t, r.Stderr, `no-such-ref`, "the refusal names the base")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, lddtest.Record)), false)
}

// ── interruption ────────────────────────────────────────────────────────────
// SIGINT or SIGTERM stops the run: the running project's process group is
// sent SIGTERM, waited for (bounded), escalated to SIGKILL, and only then
// does the executor write its partial record and exit.

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func until(cond func() bool, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cond()
}

func TestExecutionsInterruptKillsStubbornProject(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "sh stubborn.sh", "b", "true", "c", "true")
	pidFile := filepath.Join(root, "child.pid")
	// The project ignores SIGTERM and SIGINT, and records its pid.
	support.Write(t, root, map[string]string{"a/stubborn.sh": "trap '' TERM INT\necho $$ > " + pidFile + "\nwhile :; do sleep 0.1; done\n"})
	child := exec.Command(support.Bin(t), "executions", "run", "c1")
	child.Dir, child.Env = root, support.Env()
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	pid := 0
	exited := false
	defer func() {
		if pid != 0 && alive(pid) {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		if !exited {
			child.Process.Kill()
			child.Wait()
		}
	}()
	if !until(func() bool { b, err := os.ReadFile(pidFile); return err == nil && strings.TrimSpace(string(b)) != "" }, 10*time.Second) {
		t.Fatal("the project never started")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(support.Read(t, pidFile)))
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err = child.Wait()
	exited = true
	var exit *exec.ExitError
	code := 0
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	lddtest.Equal(t, code, 128+15)
	if !until(func() bool { return !alive(pid) }, 2*time.Second) {
		t.Errorf("the project %d survived the executor", pid)
	}
	lddtest.Equal(t, lddtest.ReadRecord(t, root)["complete"], false)
}

// A project's code checks run after its test command and are recorded with
// their kind; a failing one fails the run as a failing test does, and a
// project with nothing to test still runs its checks (contracts/ldd.md,
// "Code checks").
func TestExecutionsRunsTheCodeChecks(t *testing.T) {
	t.Parallel()
	root := lddtest.Tree(t, map[string]string{
		"package.json":                 `{"name": "root", "workspaces": ["svc"]}`,
		"svc/package.json":             `{"name": "svc", "scripts": {"test": "x", "lint": "x"}}`,
		"svc/index.test.js":            "",
		"openspec/changes/c1/tasks.md": "- [x] done\n",
		"openspec/config.yaml":         "test_command_override:\n  svc: \"true\"\nlint_command_override:\n  svc: echo linted; exit 2\nformat_command_override:\n  \".\": \"true\"\n",
	})
	dry := lddtest.JhonGit(t, root, "executions", "run", "c1", "--dry-run")
	lddtest.Match(t, dry.Stdout, `would run  svc \(lint\): sh -c 'echo linted; exit 2'`)
	r := lddtest.JhonGit(t, root, "executions", "run", "c1")
	lddtest.Equal(t, r.Code, 1, "a failing check fails the run")
	lddtest.Match(t, r.Stdout, `(?m)^==> svc \(lint\): echo linted; exit 2$`)
	lddtest.Match(t, r.Stdout, `(?m)^fail\s+svc \(lint\)$`)
	var got []string
	for _, e := range lddtest.Executions(lddtest.ReadRecord(t, root)) {
		kind, _ := e["kind"].(string)
		got = append(got, e["project"].(string)+"/"+kind+"/"+e["status"].(string))
	}
	lddtest.Equal(t, got, []string{"./format/pass", "svc//pass", "svc/lint/fail"})
}

// An affected run narrows a uv-run pytest project to the tests its change
// reaches: pytest-testmon, rooted at the repository so a library beside the
// project is tracked too, its record in Jhon's cache. A full run is unchanged.
//
// A wide run, one testmon would not narrow (a changed file it does not
// track) or would narrow to half the project's test time or more,
// or past ten minutes, by the record's durations, runs only the test modules
// the change touched: the PR's CI runs the suite whole, and its green checks
// test the delivery. A narrowed run notes its estimate. A file
// executions_inert declares is no test input.
func TestExecutionsAffectedRunsPytestUnderTestmon(t *testing.T) {
	t.Parallel()
	root := lddtest.NodeWorkspace(t, map[string]string{
		"openspec/config.yaml": "test_command_override:\n  lib: uv run --extra dev pytest\n  app: true\n  tool: true\n  other: true\n",
		// The versions the record below names: the change edits lib/util.py
		// from what its base holds, and leaves lib/other.py as it is.
		"lib/util.py":  lddtest.BaseUtil,
		"lib/other.py": lddtest.OtherFile,
	})
	support.Write(t, root, map[string]string{"lib/util.py": "X = 3\n"})
	cache := t.TempDir()
	type dry struct {
		Plan     []struct{ Project, Kind, Command string }
		Projects []struct {
			Project, Tests string
			Modules        int
			Estimate       *struct {
				Tests, Total int
				Seconds      float64
				AllSeconds   float64 `json:"all_seconds"`
			}
		}
		Notes []string
	}
	run := func(args ...string) dry {
		r := support.Jhon(t, root, support.Env("XDG_CACHE_HOME="+cache), append([]string{"executions", "run", "c1", "--dry-run", "--json"}, args...)...)
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		var out dry
		if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
			t.Fatal(err, r.Stdout)
		}
		return out
	}
	command := func(args ...string) string {
		for _, p := range run(args...).Plan {
			if p.Project == "lib" && p.Kind == "" {
				return p.Command
			}
		}
		return ""
	}
	lddtest.Equal(t, command(), "uv run --extra dev pytest", "a full run")
	// The panel reads how each project's tests are narrowed as data, too.
	lib := func(args ...string) string {
		for _, p := range run(args...).Projects {
			if p.Project == "lib" {
				e := ""
				if p.Estimate != nil {
					e = fmt.Sprintf(" %d/%d %g/%g", p.Estimate.Tests, p.Estimate.Total, p.Estimate.Seconds, p.Estimate.AllSeconds)
				}
				return fmt.Sprintf("%s %d%s", p.Tests, p.Modules, e)
			}
		}
		return "absent"
	}
	lddtest.Equal(t, lib(), "whole 0")

	// No record: every test runs once, collecting it (executions_unit_run_test.go).
	lddtest.Match(t, command("--affected", "base"), `^mkdir -p '[^']+/jhon/testmon' && TESTMON_DATAFILE='[^']+\.db\.[0-9]+-[0-9]+\.building' uv run --with 'pytest-testmon==2\.4\.1' --extra dev pytest --testmon-noselect --rootdir='[^']+'`+regexp.QuoteMeta(lddtest.EnvOption)+`$`)
	lddtest.Equal(t, lib("--affected", "base"), "whole 0")
	support.Write(t, root, map[string]string{"lib/tests/test_util.py": "def test_x(): pass\n"})
	notes := strings.Join(run("--affected", "base").Notes, "\n")
	lddtest.Match(t, notes, `lib: pytest-testmon has no record of it yet, so all its tests run once \(1 test function in 1 module\) and become its record, under the first-run deadline of 180 min; later runs are narrowed`)

	// A record where the change reaches 1 of 4 tests narrows; 3 of 4 is
	// wide. Every worktree of the repository shares it (T255).
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	record := func(reached int, seconds float64) {
		os.Remove(data)
		os.MkdirAll(filepath.Dir(data), 0o755)
		script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("create table test_execution (id integer primary key, environment_id integer, test_name text, duration float, failed bit, forced bit); create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text); create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer)")
c.execute("insert into file_fp values (1, 'lib/util.py', x'00', 0, ?), (2, 'lib/other.py', x'00', 0, ?)", (sys.argv[4], sys.argv[5]))
for i in range(4):
    c.execute("insert into test_execution values (?, 1, ?, ?, 0, 0)", (i, "t%d" % i, float(sys.argv[3])))
    c.execute("insert into test_execution_file_fp values (?, ?)", (i, 1 if i < int(sys.argv[2]) else 2))
c.executescript("pragma user_version=15; create table if not exists metadata(dataid text primary key, data text); create table if not exists environment(id integer primary key, environment_name text, system_packages text, python_version text);")
c.commit()`
		if out, err := exec.Command("python3", "-I", "-c", script, data, strconv.Itoa(reached), strconv.FormatFloat(seconds, 'f', -1, 64), lddtest.Version(lddtest.BaseUtil), lddtest.Version(lddtest.OtherFile)).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	record(1, 10)
	lddtest.Match(t, strings.Join(run("--affected", "base").Notes, "\n"), `lib: pytest-testmon would run about 1 of its 4 tests, 10 s of 40 s by the last recorded durations`)
	lddtest.Equal(t, lib("--affected", "base"), "testmon 0 1/4 10/40")
	lddtest.Match(t, command("--affected", "base"), `^mkdir -p '[^']+/jhon/testmon' && TESTMON_DATAFILE='[^']+/jhon/testmon/[0-9a-f]+\.db' uv run --with 'pytest-testmon==2\.4\.1' --extra dev pytest --testmon --rootdir=`+regexp.QuoteMeta("'"+root+"'"+lddtest.EnvOption)+`$`)
	record(3, 10)
	lddtest.Equal(t, command("--affected", "base"), "uv run --extra dev pytest 'tests/test_util.py'", "the change reaches 3 of 4 tests' time")
	lddtest.Match(t, strings.Join(run("--affected", "base").Notes, "\n"), `lib: the change reaches about 3 of its 4 tests, 30 s of 40 s`)
	// A quarter of the time, but past ten minutes, is wide too.
	record(1, 700)
	lddtest.Equal(t, command("--affected", "base"), "uv run --extra dev pytest 'tests/test_util.py'", "a narrowed run past ten minutes")

	// testmon tracks Python files only: any other changed file makes the run
	// wide, unless executions_inert declares it no test input.
	record(1, 10)
	support.Write(t, root, map[string]string{"lib/fixtures.json": "{}\n"})
	lddtest.Equal(t, command("--affected", "base"), "uv run --extra dev pytest 'tests/test_util.py'", "a non-Python change")
	support.Write(t, root, map[string]string{"openspec/config.yaml": support.Read(t, filepath.Join(root, "openspec/config.yaml")) + "executions_inert: [lib/fixtures.json]\n"})
	lddtest.Match(t, command("--affected", "base"), `--testmon`)

	// Documentation is not untracked input: testmon still narrows, and a test
	// module that names a changed document runs first, beside its selection.
	support.Write(t, root, map[string]string{"lib/docs/api.md": "# API\n"})
	lddtest.Match(t, command("--affected", "base"), `^mkdir -p .* --testmon `)
	support.Write(t, root, map[string]string{"lib/tests/test_api_doc.py": "DOC = 'docs/api.md'\ndef test_doc(): pass\n"})
	lddtest.Match(t, command("--affected", "base"), `^uv run --extra dev pytest 'tests/test_api_doc\.py' && mkdir -p .* --testmon `)
	lddtest.Match(t, strings.Join(run("--affected", "base").Notes, "\n"), `lib: 1 test module\(s\) name a changed document, and run beside testmon's selection`)
	os.Remove(filepath.Join(root, "lib/docs/api.md"))
	os.Remove(filepath.Join(root, "lib/tests/test_api_doc.py"))

	// A test that checks the whole project (every route) is touched by no
	// change: executions_always keeps it in a narrowed run.
	record(3, 10)
	support.Write(t, root, map[string]string{
		"lib/tests/test_contract.py": "def test_routes(): pass\n",
		"openspec/config.yaml":       support.Read(t, filepath.Join(root, "openspec/config.yaml")) + "executions_always: [lib/tests/test_contract.py, lib/tests/test_util.py, other/tests/*.py]\n",
	})
	support.Git(t, root, "add", "lib/tests/test_contract.py")
	support.Git(t, root, "commit", "-qm", "the contract test is on the base")
	support.Git(t, root, "tag", "-f", "base")
	lddtest.Equal(t, command("--affected", "base"), "uv run --extra dev pytest 'tests/test_util.py' 'tests/test_contract.py'", "the change's module and the one executions_always declares, once each")
	lddtest.Match(t, strings.Join(run("--affected", "base").Notes, "\n"), `only the 1 test module\(s\) the change touched and the 1 executions_always declares run here`)
}

// Projects run in parallel, up to --jobs at a time (executions_jobs in
// openspec/config.yaml, else the CPUs, at most 4); each project's own
// commands stay in order, and each project's output is printed whole. Each
// project here passes only when it sees the other start, so a pass proves
// they overlapped and a serial run fails.
func TestExecutionsRunProjectsInParallel(t *testing.T) {
	t.Parallel()
	meet := func(me, other string) string {
		return "touch ../" + me + "-started; i=0; while [ ! -f ../" + other + "-started ]; do i=$((i+1)); [ $i -gt 100 ] && exit 1; sleep 0.05; done; echo " + me + "-done"
	}
	parallel := lddtest.Workspace(t, "a", meet("a", "b"), "b", meet("b", "a"), "c", "echo ok")
	r := lddtest.JhonGit(t, parallel, "executions", "run", "c1", "--jobs", "2")
	lddtest.Equal(t, r.Code, 0, r.Stdout+r.Stderr)
	// Each project's output is one block: its command's output follows its own start line.
	lddtest.Match(t, r.Stdout, `(?s)==> a: [^\n]*\n(?:[^=][^\n]*\n)*?a-done\n`)
	lddtest.Match(t, r.Stdout, `(?s)==> b: [^\n]*\n(?:[^=][^\n]*\n)*?b-done\n`)
	lddtest.Equal(t, ran(t, parallel), []string{"a", "a", "a", "b", "c", "c", "c"}, "every command recorded, in plan order")

	serial := lddtest.Workspace(t, "a", meet("a", "b"), "b", meet("b", "a"), "c", "echo ok")
	support.Write(t, serial, map[string]string{"openspec/config.yaml": support.Read(t, filepath.Join(serial, "openspec/config.yaml")) + "executions_jobs: 1\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, serial, "executions", "run", "c1").Code, 1, "executions_jobs: 1 runs one project at a time")

	bad := lddtest.JhonGit(t, parallel, "executions", "run", "c1", "--jobs", "0")
	lddtest.Equal(t, bad.Code, 2, bad.Stderr)
}

// Projects in one executions_exclusive group (they share state, such as a
// test database) never run at the same time; every other project still runs
// beside them. a and b each fail when they see the other running; c passes
// only when it overlaps one of them.
func TestExecutionsExclusiveGroups(t *testing.T) {
	t.Parallel()
	alone := func(me, other string) string {
		return "touch ../" + me + "-started ../" + me + "-running; sleep 0.5; [ -f ../" + other + "-running ] && exit 1; rm ../" + me + "-running"
	}
	beside := "i=0; until [ -f ../a-started ] || [ -f ../b-started ]; do i=$((i+1)); [ $i -gt 100 ] && exit 1; sleep 0.05; done"
	group := func(config string) string {
		root := lddtest.Workspace(t, "a", alone("a", "b"), "b", alone("b", "a"), "c", beside)
		support.Write(t, root, map[string]string{"openspec/config.yaml": support.Read(t, filepath.Join(root, "openspec/config.yaml")) + config})
		return root
	}
	r := lddtest.JhonGit(t, group("executions_exclusive:\n  shared-db: [a, b]\n"), "executions", "run", "c1", "--jobs", "3")
	lddtest.Equal(t, r.Code, 0, r.Stdout+r.Stderr)
	lddtest.Equal(t, lddtest.JhonGit(t, group(""), "executions", "run", "c1", "--jobs", "3").Code, 1, "without the group, a and b overlap")

	unknown := lddtest.JhonGit(t, group("executions_exclusive:\n  shared-db: [a, ghost]\n"), "executions", "run", "c1", "--jobs", "3", "--dry-run")
	lddtest.Equal(t, unknown.Code, 0, unknown.Stderr)
	lddtest.Match(t, unknown.Stdout, `executions_exclusive\.shared-db names ghost, which is not a project`)
}

// An executions_exclusive group holds across processes too: two runs at the
// same time (two sessions, a worker and its verifier) take a lock per group
// and repository, so the group's projects still run one at a time. In the
// group, a fails when another a is running; without it, each a waits for the
// other and fails when they meet, so a pass of the second case proves the
// two runs' a ran at the same time, however slowly each run started.
func TestExecutionsExclusiveGroupsAcrossRuns(t *testing.T) {
	t.Parallel()
	// With the lock, a never sees another a running: the hold only gives a
	// broken lock the chance to show.
	alone := "mkdir ../a-running || exit 1; sleep 3; rmdir ../a-running"
	// Without it, a barrier rather than a race: each a leaves its mark and
	// waits up to 60 s for the other's (a sleep-based overlap flaked at 0.5 s
	// under the pre-push suite, L385, and at 3 s on a 2-core runner, L1142).
	// The marks stay, so the second to look still sees the first.
	meet := "mkdir ../a-met.$$; i=0; until [ $(ls -d ../a-met.* | wc -l) -ge 2 ]; do i=$((i+1)); [ $i -gt 1200 ] && exit 0; sleep 0.05; done; exit 1"
	both := func(a, config string) [2]int {
		root := lddtest.Workspace(t, "a", a, "b", "true", "c", "true")
		support.Write(t, root, map[string]string{"openspec/config.yaml": support.Read(t, filepath.Join(root, "openspec/config.yaml")) + config})
		support.GitRepo(t, root)
		var codes [2]int
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() { codes[i] = lddtest.JhonGit(t, root, "executions", "run", "c1", "--jobs", "1").Code })
		}
		wg.Wait()
		return codes
	}
	lddtest.Equal(t, both(alone, "executions_exclusive:\n  shared-db: [a]\n"), [2]int{0, 0}, "the group's lock keeps the two runs' a apart")
	lddtest.Equal(t, both(meet, ""), [2]int{1, 1}, "without a group, the two runs' a overlap: each saw the other")
}

// An affected run narrows an Nx workspace to the projects Nx's own graph
// reaches from the change (uncommitted and untracked files included): its
// run-many becomes `nx affected` from the same base. A full run is unchanged.
func TestExecutionsAffectedRunsNxAffected(t *testing.T) {
	t.Parallel()
	root := lddtest.NodeWorkspace(t, map[string]string{"openspec/config.yaml": "test_command_override:\n  lib: npx --no-install nx run-many -t test\n  app: true\n  tool: true\n  other: true\n"})
	support.Write(t, root, map[string]string{"lib/index.js": "module.exports = 3;\n"})
	command := func(args ...string) string {
		r := lddtest.JhonGit(t, root, append([]string{"executions", "run", "c1", "--dry-run", "--json"}, args...)...)
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		var out struct {
			Plan []struct{ Project, Kind, Command string }
		}
		if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
			t.Fatal(err, r.Stdout)
		}
		for _, p := range out.Plan {
			if p.Project == "lib" && p.Kind == "" {
				return p.Command
			}
		}
		t.Fatalf("lib's tests are not planned: %s", r.Stdout)
		return ""
	}
	lddtest.Equal(t, command("--affected", "base"), "npx --no-install nx affected -t test --base='base'")
	lddtest.Equal(t, command(), "npx --no-install nx run-many -t test", "a full run")
}

// A command that passed in the last complete, undisturbed run on the same
// working tree (uncommitted bytes included) is reused, not run again: the
// record holds it as passed and reused. An edit, a failure, or --force runs
// it again.
func TestExecutionsReuseAPassOnTheSameWorkingTree(t *testing.T) {
	t.Parallel()
	counts := t.TempDir()
	tally := func(p string) string { return "echo x >> " + filepath.Join(counts, p) }
	root := lddtest.Workspace(t, "a", tally("a"), "b", tally("b")+"; exit 3", "c", tally("c"))
	support.GitRepo(t, root)
	runs := func(p string) int {
		b, _ := os.ReadFile(filepath.Join(counts, p))
		return strings.Count(string(b), "x")
	}
	run := func(args ...string) {
		lddtest.JhonGit(t, root, append([]string{"executions", "run", "c1", "--json"}, args...)...)
	}
	run()
	run()
	lddtest.Equal(t, [3]int{runs("a"), runs("b"), runs("c")}, [3]int{1, 2, 1}, "a and c passed and are reused; b failed and runs again")
	reused := map[string]bool{}
	for _, e := range lddtest.Executions(lddtest.ReadRecord(t, root)) {
		if e["kind"] == nil {
			reused[e["project"].(string)], _ = e["reused"].(bool)
			if e["project"] != "b" {
				lddtest.Equal(t, e["status"], "pass", e["project"])
			}
		}
	}
	lddtest.Equal(t, reused, map[string]bool{"a": true, "b": false, "c": true})

	support.Write(t, root, map[string]string{"a/notes.txt": "edited\n"})
	run()
	lddtest.Equal(t, runs("a"), 2, "an edit changes the working tree: a runs again")
	run("--force")
	lddtest.Equal(t, runs("a"), 3, "--force runs it anyway")
}

// jhon review freeze: a review's frozen candidate from the core, the same
// for every facet that runs it on the same bytes (contracts/review-prism.md).
func TestReviewFreeze(t *testing.T) {
	t.Parallel()
	root := lddtest.Tree(t, map[string]string{"a.txt": "a\n"})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Write(t, root, map[string]string{"a.txt": "b\n", "new.txt": "n\n"})
	r := lddtest.JhonGit(t, root, "review", "freeze", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	f := lddtest.Object(t, r.Stdout)
	again := lddtest.Object(t, lddtest.JhonGit(t, root, "review", "freeze", "--json").Stdout)
	lddtest.Equal(t, again, f, "the same bytes freeze the same")
	lddtest.Match(t, f["subject"].(string), `^[0-9a-f]{64}$`)
	sh := lddtest.JhonGit(t, root, "review", "freeze", "--base", "HEAD")
	lddtest.Match(t, sh.Stdout, `(?m)^BASE=[0-9a-f]{40}\nCANDIDATE=[0-9a-f]{40}\nSUBJECT=`+f["subject"].(string)+`$`)
	lddtest.Equal(t, lddtest.JhonGit(t, root, "review", "freeze", "--base", "no-such-ref").Code, 2)
	lddtest.Equal(t, lddtest.JhonGit(t, root, "review", "bogus").Code, 2)
}

// An affected run of a Vitest Nx workspace narrows further, inside each
// project Nx selects, with Vitest's --related: only when every changed file
// is JS or TS source, which Vitest's module graph tracks, or an Angular
// template or style standing for its component, and the workspace tests
// with Vitest alone.
func TestExecutionsAffectedNarrowsVitestToChangedSource(t *testing.T) {
	t.Parallel()
	command := func(pkg string, changed map[string]string) string {
		root := lddtest.NodeWorkspace(t, map[string]string{
			"openspec/config.yaml": "test_command_override:\n  lib: npx --no-install nx run-many -t test\n  app: true\n  tool: true\n  other: true\n",
			"lib/package.json":     pkg,
		})
		support.Write(t, root, changed)
		r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--dry-run", "--json", "--affected", "base")
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		var out struct {
			Plan []struct{ Project, Kind, Command string }
		}
		if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
			t.Fatal(err, r.Stdout)
		}
		for _, p := range out.Plan {
			if p.Project == "lib" && p.Kind == "" {
				return p.Command
			}
		}
		t.Fatalf("lib's tests are not planned: %s", r.Stdout)
		return ""
	}
	vitest := `{"name":"lib","devDependencies":{"nx":"22.6.5","vitest":"4.0.9"}}`
	related := regexp.MustCompile(`^npx --no-install nx affected -t test --base='base' -- --passWithNoTests --related='/[^']+/lib/index\.js'$`)
	if c := command(vitest, map[string]string{"lib/index.js": "module.exports = 3;\n"}); !related.MatchString(c) {
		t.Errorf("a source change: %q", c)
	}
	component := regexp.MustCompile(`^npx --no-install nx affected -t test --base='base' -- --passWithNoTests --related='/[^']+/lib/x\.component\.ts'$`)
	if c := command(vitest, map[string]string{"lib/x.component.ts": "export class X {}\n", "lib/x.component.html": "<p></p>\n"}); !component.MatchString(c) {
		t.Errorf("a template stands for its component: %q", c)
	}
	lddtest.Equal(t, command(vitest, map[string]string{"lib/index.js": "module.exports = 3;\n", "lib/vite.config.ts": "export default {};\n"}),
		"npx --no-install nx affected -t test --base='base'", "a configuration change")
	lddtest.Equal(t, command(`{"name":"lib","devDependencies":{"nx":"22.6.5","vitest":"4.0.9","jest":"30.0.0"}}`, map[string]string{"lib/index.js": "module.exports = 3;\n"}),
		"npx --no-install nx affected -t test --base='base'", "a workspace with Jest too")
}
