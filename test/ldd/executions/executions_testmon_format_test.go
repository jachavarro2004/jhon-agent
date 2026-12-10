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

// schema17Project is a project whose pytest-testmon record is a format 17
// one (2.4.2). The record is the one a run at the change's base leaves, and
// the checkout holds every file it names at the version it records:
// lib/tests/test_other.py is the base's, and the change that follows edits
// lib/util.py only. So pytest-testmon judges one file of the three (and its
// one test), as a real record does (P40b E1).
func schema17Project(t *testing.T) *lddtest.PytestProject {
	t.Helper()
	p := lddtest.NewPytestProject(t)
	support.Write(t, p.Root, map[string]string{"lib/tests/test_other.py": "def test_other():\n    pass\n"})
	support.Git(t, p.Root, "add", "-A")
	support.Git(t, p.Root, "commit", "-q", "-m", "the tests the record holds")
	support.Git(t, p.Root, "tag", "-f", "base")
	support.Write(t, p.Root, map[string]string{"lib/util.py": "X = 4\n"})
	if err := os.MkdirAll(filepath.Dir(p.Data), 0755); err != nil {
		t.Fatal(err)
	}
	_, err := exec.Command("python3", "-I", "-c", `import sqlite3,sys
with sqlite3.connect(sys.argv[1]) as c:
 c.executescript('''pragma user_version=17;
 create table metadata(dataid text primary key, data text);
 create table environment(id integer primary key, environment_name text, system_packages text, python_version text);
 create table file(id integer primary key, environment_id integer, path text, fsha text);
 create table fp(id integer primary key, file_id integer, checksums blob, stale integer);
 create table test(environment_id integer, file_id integer, name text, duration real, failed integer, forced integer, deps blob);
 insert into environment values(1,'env','','3.12');
 insert into fp values(1,1,x'01000000',0),(2,2,x'02000000',0),(3,3,x'03000000',0);
 insert into test values(1,2,'::test_x',1,0,0,x'0100000002000000'),(1,3,'::test_other',9,0,0,x'03000000');''')
 c.execute("insert into file values(1,1,'lib/util.py',?),(2,1,'lib/tests/test_util.py',?),(3,1,'lib/tests/test_other.py',?)", (sys.argv[2], sys.argv[3], sys.argv[4]))`, p.Data,
		lddtest.Version("X = 3\n"), lddtest.Version("def test_x(): pass\n"), lddtest.Version("def test_other():\n    pass\n")).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Use the public planner. A v17 record must not be offered to the v15
// selector: that selector resets the record even during collection.
func TestExecutionsPlansMatchingTestmonFormat(t *testing.T) {
	p := schema17Project(t)
	before := p.Shared(t)
	command, _, notes := p.Plan(t, "--affected", "base")
	if !strings.Contains(command, "pytest-testmon==2.4.2") || !strings.Contains(notes, "2.4.2") || strings.Contains(notes, "python3 is needed") {
		t.Fatalf("schema 17 must select and explain the matching version; command=%q notes=%q", command, notes)
	}
	lddtest.Equal(t, p.Shared(t), before, "planning preserves history")
}

func TestPlannerUsesLiteralCachePath(t *testing.T) {
	for _, format := range []string{"supported", "unknown"} {
		t.Run(format, func(t *testing.T) {
			p := schema17Project(t)
			prefix := filepath.Join(lddtest.Temp(t), "cache")
			cache := prefix + "#scratch"
			data := lddtest.TestmonData(cache, filepath.Join(p.Root, ".git"), "lib")
			if err := os.MkdirAll(filepath.Dir(data), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(p.Data, data); err != nil {
				t.Fatal(err)
			}
			p.Data = data
			if format == "unknown" {
				changeFormatFixture(t, data, "pragma user_version=99")
			}
			before := p.Shared(t)
			r := p.Jhon(t, []string{"XDG_CACHE_HOME=" + cache}, "executions", "run", "c1", "--affected", "base", "--dry-run", "--json")
			_, err := os.Lstat(prefix)
			if !os.IsNotExist(err) || p.Shared(t) != before || len(p.Calls(t)) != 0 {
				t.Errorf("planner touched storage: prefix stat=%v", err)
			}
			if format == "supported" {
				lddtest.Equal(t, r.Code, 0, r.Out())
				lddtest.Match(t, r.Stdout, `pytest-testmon==2\.4\.2`)
				lddtest.Match(t, r.Stdout, `1 of its 2 tests`)
			} else {
				lddtest.Equal(t, r.Code, 1, r.Out())
				lddtest.Match(t, r.Out(), `unrecognized or unreadable pytest-testmon history; kept unchanged`)
			}
		})
	}
}

func TestExecutionsDoesNotLaunchPytestWhenCheckoutFails(t *testing.T) {
	p := schema17Project(t)
	before := p.Shared(t)
	dir := filepath.Dir(p.Data)
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0755) })
	if os.Geteuid() == 0 {
		t.Skip("root bypasses the read-only directory fixture")
	}
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--jobs", "1")
	if r.Code == 0 || !strings.Contains(r.Out(), "private pytest-testmon copy") || len(p.Calls(t)) != 0 || p.Shared(t) != before {
		t.Fatalf("checkout failure: exit=%d, calls=%d, unchanged=%t; %s", r.Code, len(p.Calls(t)), p.Shared(t) == before, r.Out())
	}
}

func changeFormatFixture(t *testing.T, path, sql string) {
	t.Helper()
	if out, err := exec.Command("python3", "-I", "-c", `import sqlite3,sys
with sqlite3.connect(sys.argv[1]) as c: c.executescript(sys.argv[2])`, path, sql).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func TestUnknownLegacyHistoryIsNotAdopted(t *testing.T) {
	p := schema17Project(t)
	changeFormatFixture(t, p.Data, "pragma user_version=99")
	before := p.Shared(t)
	if err := os.Rename(p.Data, p.Legacy); err != nil {
		t.Fatal(err)
	}
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base")
	_, sharedErr := os.Lstat(p.Data)
	after, err := os.ReadFile(p.Legacy)
	if r.Code == 0 || !strings.Contains(r.Out(), "unrecognized or unreadable") || len(p.Calls(t)) != 0 || !os.IsNotExist(sharedErr) || err != nil || string(after) != before {
		t.Fatalf("legacy unsupported: exit=%d calls=%d shared=%v original unchanged=%t: %s", r.Code, len(p.Calls(t)), sharedErr, string(after) == before, r.Out())
	}
}

func TestIncompleteSchema17MustNotLaunch(t *testing.T) {
	p := schema17Project(t)
	changeFormatFixture(t, p.Data, "alter table test rename column duration to something_else")
	before := p.Shared(t)
	r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base")
	if r.Code == 0 || !strings.Contains(r.Out(), "unrecognized or unreadable") || len(p.Calls(t)) != 0 || p.Shared(t) != before {
		t.Fatalf("incomplete schema: exit=%d calls=%d unchanged=%t: %s", r.Code, len(p.Calls(t)), p.Shared(t) == before, r.Out())
	}
}

func TestEmptySchema17KeepsItsNativeCollector(t *testing.T) {
	p := schema17Project(t)
	changeFormatFixture(t, p.Data, "delete from fp;delete from test")
	before := p.Shared(t)
	command, _, notes := p.Plan(t, "--affected", "base")
	if !strings.Contains(command, "pytest-testmon==2.4.2") || !strings.Contains(command, "--testmon-noselect") || !strings.Contains(notes, "2.4.2") || p.Shared(t) != before {
		t.Fatalf("empty record: %q; %s", command, notes)
	}
}

// A dry-run pin is not evidence of selection. Start from a native v17
// history and run Jhon itself in a distinct checkout of the same repository.
func TestExecutionsNative17SelectsInFreshWorktree(t *testing.T) {
	cache := lddtest.Temp(t)
	env := realUv(t, cache)
	root := siblingRepo(t)
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "lib")
	if err := os.MkdirAll(filepath.Dir(data), 0755); err != nil {
		t.Fatal(err)
	}
	args := []string{"run", "--with", "pytest-testmon==2.4.2", "--no-project", "--with", "pytest", "pytest"}
	available := exec.Command("uv", append(args, "--version")...)
	available.Dir, available.Env = filepath.Join(root, "lib"), env
	if out, err := available.CombinedOutput(); err != nil {
		t.Skipf("pytest-testmon 2.4.2 unavailable offline: %s", out)
	}
	seed := exec.Command("uv", append(args, "--testmon-noselect", "--rootdir="+root, "-o", "environment_expression="+lddtest.EnvExpression)...)
	seed.Dir, seed.Env = available.Dir, append(env, "TESTMON_DATAFILE="+data)
	if out, err := seed.CombinedOutput(); err != nil || !strings.Contains(string(out), "2 passed") {
		t.Fatalf("seed: %v: %s", err, out)
	}
	wt := filepath.Join(lddtest.Temp(t), "wt")
	support.Git(t, root, "worktree", "add", "-q", "-b", "other", wt, "feat")
	support.Write(t, wt, map[string]string{"lib/b.py": "def b():\n    return 1 + 1\n"})
	r := support.Jhon(t, wt, env, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `pytest-testmon==2\.4\.2`)
	lddtest.Match(t, r.Stdout, `(?m)^tests/test_b\.py \.`)
	lddtest.Match(t, r.Stdout, `1 passed in `)
	lddtest.NoMatch(t, r.Stdout, `(?m)^tests/test_a\.py |new DB|original kept|record .*not kept`)
	check := exec.Command("python3", "-I", "-c", `import sqlite3,sys
with sqlite3.connect('file:'+sys.argv[1]+'?mode=ro',uri=True) as c:
 assert c.execute('pragma user_version').fetchone()==(17,)
 assert c.execute('select count(*) from test where deps is not null').fetchone()==(2,)`, data)
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("history after selecting: %v %s", err, out)
	}
	// A passing invocation alone does not prove Jhon kept the new fingerprint.
	// No code changed since the second checkout ran test_b: it must not run again.
	next := support.Jhon(t, wt, env, "executions", "run", "c1", "--affected", "base", "--force")
	lddtest.Equal(t, next.Code, 0, next.Out())
	lddtest.Equal(t, pytestSelected(t, next.Stdout), 0, next.Out())
	lddtest.NoMatch(t, next.Stdout, `new DB|original kept|record .*not kept`)
}
