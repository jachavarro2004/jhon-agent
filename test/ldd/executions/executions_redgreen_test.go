package executions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// A change's RED before GREEN (T31): `jhon executions` keeps each earlier
// complete run's outcome in the record's `history`, and says whether a
// failing run preceded the last one, which passed (`red_before_green`).
// `red` in the root makes project a's tests fail.
func TestExecutionsRedBeforeGreen(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, root string, red bool) map[string]any {
		t.Helper()
		flag := filepath.Join(root, "red")
		if red {
			support.Write(t, root, map[string]string{"red": ""})
		} else {
			os.Remove(flag)
		}
		r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json", "--force")
		want := 0
		if red {
			want = 1
		}
		lddtest.Equal(t, r.Code, want, r.Stderr)
		return lddtest.Object(t, r.Stdout)
	}
	for _, c := range []struct {
		name string
		runs []bool
		want bool
	}{
		{"fail then pass", []bool{true, false}, true},
		{"pass only", []bool{false, false}, false},
		{"pass then fail", []bool{false, true}, false},
		{"fail, pass, then fail", []bool{true, false, true}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := lddtest.Workspace(t, "a", "test ! -f ../red", "b", "true", "c", "true")
			var out map[string]any
			for _, red := range c.runs {
				out = run(t, root, red)
			}
			lddtest.Equal(t, out["red_before_green"], c.want, "the run's summary")
			lddtest.Equal(t, len(lddtest.ReadRecord(t, root)["history"].([]any)), len(c.runs)-1, "each earlier complete run is kept")
			tests := lddtest.Field(t, []byte(lddtest.JhonGit(t, root, "status", "c1", "--json").Stdout), "tests")
			lddtest.Equal(t, lddtest.Object(t, string(tests))["red_before_green"], c.want, "status's tests")
		})
	}
}

// A record written before the history existed reads as no RED known, and
// is still read: its last run, and a new run that keeps its outcome.
func TestExecutionsOldRecordHasNoRed(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "true", "b", "true", "c", "true")
	support.Write(t, root, map[string]string{lddtest.Record: `{"schema":"jhon.execution-record/v2","timestamp":"2026-01-01T00:00:00.000Z","complete":true,"scope":"full","base":null,"scope_reasons":[],"selection":[],"timeout_minutes":20,"candidate_commit":"","candidate_tree":"","working_tree_clean":false,"after":null,"dirty":false,"executions":[{"project":"a","command":"false","cwd":"a","exit_code":1,"status":"fail","duration_ms":1}]}` + "\n"})
	tests := lddtest.Object(t, string(lddtest.Field(t, []byte(lddtest.JhonGit(t, root, "status", "c1", "--json").Stdout), "tests")))
	lddtest.Equal(t, tests["passed"], false, "the old record's last run is read")
	lddtest.Equal(t, tests["red_before_green"], false)
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["red_before_green"], true, "the old record's failing run is kept as history")
}
