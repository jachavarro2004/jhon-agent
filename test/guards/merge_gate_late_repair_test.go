// T272 (S5, D3, L72 B1): a slice commit whose committed record has no
// data_reach (the previous jhon wrote it) is repaired by the run the merge
// check itself prints: the change's tests on that commit, in a detached
// worktree of its own. When the run chosen for the slice's tree has no
// data_reach and the slice changes a declared data-access path, a later run
// on the matching tree that has it counts.

package guards

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestMergeCheckRepairsARecordWithoutDataReach(t *testing.T) {
	t.Parallel()
	const change = "feat-x"
	scratch := realTemp(t)
	p := filepath.Join(scratch, "proj")
	config := "delivery: change\nexecutions_data_access: [a/db/**]\nexecutions_database_tests: [a/tests/*.py]\ntest_command_override:\n  a: \"true\"\n"
	tasks := func(one, two string) string {
		return "## Slice 1: q\n\nDelivers: CA-01\n\n- [" + one + "] 1.1 q\n\n## Slice 2: r\n\nDelivers: CA-02\n\n- [" + two + "] 2.1 r\n"
	}
	support.Write(t, p, map[string]string{
		"openspec/config.yaml":                     config,
		"openspec/changes/" + change + "/tasks.md": tasks(" ", " "),
		"a/go.mod": "module example.com/a\n",
		"a/a.go":   "package a\n",
	})
	support.GitRepo(t, p)
	commit := func(message string) {
		t.Helper()
		support.Git(t, p, "add", "-A")
		support.Git(t, p, "commit", "-q", "-m", message)
	}
	commit("base")
	support.Git(t, p, "checkout", "-q", "-b", "feat/x")
	env := support.Env("HOME=/home/jhon-merge-test", "XDG_STATE_HOME="+filepath.Join(scratch, "state"), "JHON_ROOT="+support.Root(), "GOCACHE="+goCache(t))
	run := func(dir string, want int, label string, args ...string) {
		t.Helper()
		code(t, support.Jhon(t, dir, env, append([]string{"executions", "run", change}, args...)...), want, label)
	}

	// Slice 1 changes a declared data-access path: RED, then GREEN.
	support.Write(t, p, map[string]string{"a/db/q.go": "package db\n\nconst Q = 1\n", "a/db/q_test.go": "package db\n",
		"openspec/changes/" + change + "/tasks.md": tasks("x", " ")})
	support.Write(t, p, map[string]string{"openspec/config.yaml": strings.Replace(config, `a: "true"`, `a: "false"`, 1)})
	run(p, 1, "slice 1, RED")
	support.Write(t, p, map[string]string{"openspec/config.yaml": config})
	run(p, 0, "slice 1, GREEN")
	// Its record as the previous jhon wrote it: no data_reach.
	record := ""
	for _, f := range strings.Fields(support.Git(t, p, "ls-files", "--others", "--exclude-standard", "openspec/changes/"+change)) {
		if strings.HasSuffix(f, ".json") {
			record = f
		}
	}
	if record == "" {
		t.Fatalf("no execution record under openspec/changes/%s", change)
	}
	b := support.Read(t, filepath.Join(p, record))
	stripped := regexp.MustCompile(`,\s*"data_reach":\s*\{[^}]*\}`).ReplaceAllString(b, "")
	if stripped == b || strings.Contains(stripped, "data_reach") {
		t.Fatalf("the record carries no data_reach to strip: %s", b)
	}
	support.Write(t, p, map[string]string{record: stripped})
	commit("slice 1")
	// Slice 2.
	support.Write(t, p, map[string]string{"a/r.go": "package a\n\nconst R = 1\n", "openspec/changes/" + change + "/tasks.md": tasks("x", "x")})
	run(p, 0, "slice 2")
	commit("slice 2")

	r := support.Jhon(t, p, env, "deliver", "check", change, "--action", "merge")
	code(t, r, 1, "slice 1's record has no data reach")
	matches(t, r.Stdout, regexp.QuoteMeta("records no real-database reach"), "the reason")
	add := regexp.MustCompile(`git worktree add --detach (\S+) ([0-9a-f]{40})`).FindStringSubmatch(r.Stdout)
	cd := regexp.MustCompile(`cd (\S+) && jhon executions run ` + change + ` --affected ([0-9a-f]{40})`).FindStringSubmatch(r.Stdout)
	if add == nil || cd == nil {
		t.Fatalf("the reason names the repair:\n%s", r.Stdout)
	}

	// Exactly the commands it prints.
	support.Git(t, p, "worktree", "add", "--detach", add[1], add[2])
	run(cd[1], 0, "the repair run", "--affected", cd[2])
	r = support.Jhon(t, p, env, "deliver", "check", change, "--action", "merge")
	code(t, r, 0, "the repair run's data reach counts")
}
