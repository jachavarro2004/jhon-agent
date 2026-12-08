package deliver

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// The owner's act on the data-access slice line (T350 R6): a slice commit
// that changed a file under a declared data-access path no real-database
// test reached holds the merge until the owner accepts it with `jhon
// accept data-access <commit> --reason "<why>"`. The acceptance lives in the
// state folders, keyed by the project root, the change and that commit: the
// merge check then notes it for that commit only, and status notes it.

// dataAccessRepo is a `delivery: change` repository whose change c1 closed
// two slices, each changing a file under the declared data-access path with
// a passing run on record that reached neither; the slice commits.
func dataAccessRepo(t *testing.T) (root string, slices []string) {
	t.Helper()
	root = lddtest.Temp(t)
	support.Write(t, root, map[string]string{
		"openspec/config.yaml": "delivery: change\nexecutions_data_access: [app/repo/**]\nexecutions_database_tests: [app/tests/db/*.py]\n",
		"app/repo/query.py":    "def page(): return []\n", "app/repo/other.py": "X = 1\n",
		"README": root + "\n", // each repository its own commits
	})
	support.GitRepo(t, root)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "checkout", "-q", "-b", "c1")
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n- [ ] 1.1 a\n\n## Slice 2: b\n- [ ] 2.1 b\n"})
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "plan")
	rec := "openspec/changes/c1/execution-record.json"
	for i, step := range []map[string]string{
		{"app/repo/query.py": "def page(): return [1]\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n- [x] 1.1 a\n\n## Slice 2: b\n- [ ] 2.1 b\n"},
		{"app/repo/other.py": "X = 2\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n- [x] 1.1 a\n\n## Slice 2: b\n- [x] 2.1 b\n"},
	} {
		support.Write(t, root, step)
		support.Git(t, root, "add", "-A")
		support.Git(t, root, "rm", "--cached", "-q", "--ignore-unmatch", rec)
		tree := strings.TrimSpace(support.Git(t, root, "write-tree"))
		support.Write(t, root, map[string]string{rec: `{"complete": true, "scope": "affected", "working_tree": "` + tree + `", "after_working_tree": "` + tree +
			`", "executions": [{"project": ".", "command": "pytest", "status": "pass"}], "data_reach": {"checked": true, "reached": []}}` + "\n"})
		support.Git(t, root, "add", "-A")
		support.Git(t, root, "commit", "-q", "-m", "slice "+string(rune('1'+i)))
		slices = append(slices, strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD")))
	}
	return root, slices
}

func acceptEnv(t *testing.T) (env []string, state string) {
	home := lddtest.Temp(t)
	state = filepath.Join(home, "state")
	return support.Env("HOME="+home, "XDG_STATE_HOME="+state), state
}

func mergeCheck(t *testing.T, root string, env []string) (reasons, notes []string) {
	t.Helper()
	r := support.Jhon(t, root, env, "deliver", "check", "c1", "--json", "--action", "merge")
	o := lddtest.Object(t, r.Stdout)
	for _, k := range []string{"reasons", "notes"} {
		list, _ := o[k].([]any)
		for _, x := range list {
			if strings.Contains(x.(string), "data-access") {
				if k == "reasons" {
					reasons = append(reasons, x.(string))
				} else {
					notes = append(notes, x.(string))
				}
			}
		}
	}
	return reasons, notes
}

func lineOf(slice, file, commit string) string {
	return slice + " of c1, committed at " + commit[:12] + ", changes " + file + " under a declared data-access path (executions_data_access), and no test declared as real-database (executions_database_tests) reached it in the run that tested its tree: a run of that tree cannot reach it without a new test, so it is the owner's to decide: the owner accepts it with `jhon accept data-access " + commit[:12] + " --change c1 --reason \"<why>\"` (an agent cannot), or a new test declared as real-database reaches it; never rewrite the branch for it."
}

func TestAcceptLiftsTheDataAccessLineForThatSliceOnly(t *testing.T) {
	t.Parallel()
	root, slices := dataAccessRepo(t)
	env, state := acceptEnv(t)
	reasons, notes := mergeCheck(t, root, env)
	lddtest.Equal(t, reasons, []string{lineOf("Slice 1: a", "app/repo/query.py", slices[0]), lineOf("Slice 2: b", "app/repo/other.py", slices[1])}, "both held, each line naming the owner's command")
	lddtest.Equal(t, len(notes), 0)

	// Not a held commit: refused, naming the ones it takes; nothing written.
	plan := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD~2"))
	r := support.Jhon(t, root, env, "accept", "data-access", plan, "--change", "c1", "--reason", "no database here")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon accept: " + plan[:12] + " is not a slice commit of c1 that the merge check holds for its data-access files (it holds: " + slices[0][:12] + ", " + slices[1][:12] + "); nothing written\n"})
	if lddtest.Exists(filepath.Join(state, "jhon", "accepted")) {
		t.Fatal("a refused acceptance writes nothing")
	}
	r = support.Jhon(t, root, env, "accept", "data-access", slices[0], "--change", "c1")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{2, "", "jhon accept: --reason \"<why>\" is required: the merge check quotes it\nusage: jhon accept data-access <slice commit> --reason \"<why>\" [--change <name>] [--root <path>]\n"})

	r = support.Jhon(t, root, env, "accept", "data-access", slices[0][:12], "--change", "c1", "--reason", "read-only replica, tested by hand")
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{0, ""})
	lddtest.Equal(t, r.Stdout, "accepted: the slice commit "+slices[0][:12]+" of c1 merges without a real-database test reaching its data-access files: read-only replica, tested by hand\n")
	day := time.Now().UTC().Format("2006-01-02")

	reasons, notes = mergeCheck(t, root, env)
	lddtest.Equal(t, reasons, []string{lineOf("Slice 2: b", "app/repo/other.py", slices[1])}, "the other slice is still held")
	lddtest.Equal(t, notes, []string{"Slice 1: a of c1, committed at " + slices[0][:12] + ": its data-access files with no real-database test reaching them were accepted with `jhon accept` on " + day + ": read-only replica, tested by hand"})
	st := lddtest.Object(t, support.Jhon(t, root, env, "status", "c1", "--json").Stdout)
	if !lddtest.AnyMatch(st["notes"], `^data-access of c1 at `+slices[0][:12]+`: accepted with `+"`jhon accept`"+` on `+day+`: read-only replica, tested by hand$`) {
		t.Errorf("status does not note the acceptance: %v", st["notes"])
	}
}

func TestAcceptIsNotReadByAnotherProjectRoot(t *testing.T) {
	t.Parallel()
	env, _ := acceptEnv(t)
	one, s1 := dataAccessRepo(t)
	two, s2 := dataAccessRepo(t)
	r := support.Jhon(t, one, env, "accept", "data-access", s1[0], "--change", "c1", "--reason", "owner's call")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	reasons, notes := mergeCheck(t, two, env)
	lddtest.Equal(t, len(reasons), 2, "another project root keeps both lines")
	lddtest.Equal(t, len(notes), 0)
	if r := support.Jhon(t, two, env, "accept", "data-access", s1[0], "--change", "c1", "--reason", "x"); r.Code == 0 {
		t.Errorf("one root's commit accepted in another: %s", r.Stdout)
	}
	r = support.Jhon(t, two, env, "accept", "data-access", s2[1], "--change", "c1", "--reason", "x")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	reasons, _ = mergeCheck(t, one, env)
	lddtest.Equal(t, len(reasons), 1, "the first root keeps its own second slice")
}

// A clone holds the same slice commits at another project root: an
// acceptance of one root is not read there.
func TestAcceptIsNotReadByACloneWithTheSameCommits(t *testing.T) {
	t.Parallel()
	env, _ := acceptEnv(t)
	one, s1 := dataAccessRepo(t)
	r := support.Jhon(t, one, env, "accept", "data-access", s1[0], "--change", "c1", "--reason", "owner's call")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	clone := filepath.Join(lddtest.Temp(t), "clone")
	support.Git(t, one, "clone", "-q", "-b", "c1", one, clone)
	reasons, notes := mergeCheck(t, clone, env)
	lddtest.Equal(t, len(reasons), 2, "a clone is another project root: both lines stay")
	lddtest.Equal(t, len(notes), 0)
	if st := lddtest.Object(t, support.Jhon(t, clone, env, "status", "c1", "--json").Stdout); lddtest.AnyMatch(st["notes"], "accepted with") {
		t.Errorf("the clone's status notes the other root's acceptance: %v", st["notes"])
	}
}

// After a rebase the accepted slice commit is no longer the branch's: the
// merge check holds the new one, and status no longer notes the acceptance.
func TestAcceptOfACommitTheBranchNoLongerHoldsIsNotNoted(t *testing.T) {
	t.Parallel()
	env, _ := acceptEnv(t)
	root, slices := dataAccessRepo(t)
	r := support.Jhon(t, root, env, "accept", "data-access", slices[0], "--change", "c1", "--reason", "owner's call")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	st := lddtest.Object(t, support.Jhon(t, root, env, "status", "c1", "--json").Stdout)
	if !lddtest.AnyMatch(st["notes"], "accepted with `jhon accept`") {
		t.Fatalf("status notes the acceptance the check applies: %v", st["notes"])
	}
	// Each commit rewritten, its tree kept.
	support.Git(t, root, "rebase", "-q", "--exec", "git -c user.name=t -c user.email=t@example.invalid commit -q --amend -m rewritten", "main")
	lddtest.Equal(t, strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD~1^{tree}")), strings.TrimSpace(support.Git(t, root, "rev-parse", slices[0]+"^{tree}")), "the tree kept")
	reasons, notes := mergeCheck(t, root, env)
	lddtest.Equal(t, []any{len(reasons), len(notes)}, []any{2, 0}, "the rewritten slice commits are held again")
	st = lddtest.Object(t, support.Jhon(t, root, env, "status", "c1", "--json").Stdout)
	if lddtest.AnyMatch(st["notes"], "accepted with") {
		t.Errorf("status notes an acceptance the merge check no longer applies: %v", st["notes"])
	}
}
