package status

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// P42 E1: `jhon status` on a change whose slice touches a declared
// data-access path says only whether its tests' pytest-testmon record can be
// read: it runs no query of which tests reached which files (98 s on the
// owner's record of 5 environments), and its note is the one it was.
func TestStatusRunsNoReachQueryForTheDataAccessNote(t *testing.T) {
	t.Parallel()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 reads the pytest-testmon record")
	}
	const unchecked = "app/repo/query.py is under a declared data-access path (executions_data_access), and whether a test declared as real-database (executions_database_tests) reached it in the recorded run could not be checked for lack of a pytest-testmon record of its tests; a slice commit is not refused for it"
	root := lddtest.Temp(t)
	support.Write(t, root, map[string]string{
		"openspec/config.yaml": "delivery: change\nexecutions_data_access: [app/repo/**]\nexecutions_database_tests: [app/tests/db/*.py]\n",
		"app/repo/query.py":    "def page(): return []\n",
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "checkout", "-q", "-b", "c1")
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n- [ ] 1.1 a\n"})
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "plan")
	support.Write(t, root, map[string]string{
		"app/repo/query.py":                         "def page(): return [1]\n",
		"openspec/changes/c1/execution-record.json": `{"complete": true, "scope": "affected", "working_tree": "t", "after_working_tree": "t", "executions": [{"project": "app", "command": "pytest --testmon", "status": "pass"}]}` + "\n",
	})

	cache := lddtest.Temp(t)
	env := support.Env("XDG_CACHE_HOME=" + cache)
	dataNotes := func() []string {
		t.Helper()
		r := support.Jhon(t, root, env, "status", "c1", "--json")
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		var out []string
		list, _ := lddtest.Object(t, r.Stdout)["notes"].([]any)
		for _, n := range list {
			if s, _ := n.(string); strings.Contains(s, "data-access") {
				out = append(out, s)
			}
		}
		return out
	}

	// No record: the reach could not be checked, as before.
	lddtest.Equal(t, dataNotes(), []string{unchecked}, "no record")

	// A usable record whose reach query would take minutes (its one test's
	// id counted to 4e9): status answers at once, with no note, as for one whose
	// reach query reads.
	data := lddtest.TestmonData(cache, filepath.Join(root, ".git"), "app")
	if err := os.MkdirAll(filepath.Dir(data), 0o755); err != nil {
		t.Fatal(err)
	}
	script := `import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
c.executescript("""create table file_fp (id integer primary key, filename text, method_checksums blob, mtime float, fsha text);
create table test_execution_file_fp (test_execution_id integer, fingerprint_id integer);
create view test_execution as select (with recursive n(i) as (select 1 union all select i + 1 from n where i < 4000000000) select count(*) from n) / 4000000000 id, 1 environment_id, 'app/tests/db/test_q.py::test_q' test_name, 1.0 duration, 0 failed, 0 forced;
insert into file_fp values (1, 'app/repo/query.py', x'00', 0, 'a');
insert into test_execution_file_fp values (1, 1);""")`
	if out, err := exec.Command(python, "-I", "-c", script, data).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	start := time.Now()
	lddtest.Equal(t, len(dataNotes()), 0, "a usable record")
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("status took %s: it ran the reach query", took)
	}
}
