package status

// Status and the merge check over a tasks.md whose later slices are only
// outlined (T127).

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestStatusSuggestsTasksForAnOutlinedCurrentSlice(t *testing.T) {
	t.Parallel()
	first := "## Slice 1: a\n\nDelivers: x\n\n- [x] 1.1 a\n\n"
	for _, c := range []struct {
		name    string
		files   map[string]string
		next    string
		current any
		note    string
	}{
		{"outline current, a passing verify report", map[string]string{"openspec/changes/c1/tasks.md": first + "## Slice 2: b\n\nDelivers: y\n", "openspec/changes/c1/verify-report.md": "verdict: pass\n"}, "tasks", "Slice 2: b", "Slice 2: b"},
		{"every slice outlined, none tasked", map[string]string{"openspec/changes/c1/tasks.md": "## Intent\n\nWhy.\n\n## Slice 1: a\n\nDelivers: x\n\n## Slice 2: b\n\nDelivers: y\n"}, "tasks", "Slice 1: a", ""},
		{"current tasked, a later outline", map[string]string{"openspec/changes/c1/tasks.md": first + "## Slice 2: b\n\nDelivers: y\n\n- [ ] 2.1 b\n\n## Slice 3: c\n\nDelivers: z\n"}, "apply", "Slice 2: b", ""},
		{"old plan task, a later outline", map[string]string{"openspec/changes/c1/tasks.md": first + "## Slice 2: b\n\nDelivers: y\n\n- [ ] 2.1 Plan the slice\n\n## Slice 3: c\n\nDelivers: z\n"}, "tasks", "Slice 2: b", "Slice 2: b"},
		{"all done with a passing verify", map[string]string{"openspec/changes/c1/tasks.md": first + "## Slice 2: b\n\nDelivers: y\n\n- [x] 2.1 b\n", "openspec/changes/c1/verify-report.md": "verdict: pass\n"}, "archive", nil, ""},
	} {
		files := map[string]string{"docs/guide.md": "# Guide\n"}
		for k, v := range c.files {
			files[k] = v
		}
		root := recordRepo(t, files)
		s := lddtest.StatusJSON(t, root, "c1")
		lddtest.Equal(t, s["next"], c.next, c.name, s["notes"])
		tk, _ := s["tasks"].(map[string]any)
		lddtest.Equal(t, tk["current"], c.current, c.name)
		if c.note != "" {
			lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^"+regexp.QuoteMeta(c.note+" is next: write its spec delta and tasks, and revise the slices after it")+"$"), true, c.name, s["notes"])
		} else {
			lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "is next: write its"), false, c.name, s["notes"])
		}
	}
}

func TestStatusNotesTasksWrittenForALaterSlice(t *testing.T) {
	t.Parallel()
	src := "## Slice 1: a\n\nDelivers: x\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: y\n\n## Slice 3: c\n\nDelivers: z\n\n- [ ] 3.1 c\n- [ ] 3.2 c\n"
	root := lddtest.Tree(t, map[string]string{"openspec/config.yaml": "schema: spec-driven\n", "openspec/changes/c1/tasks.md": src})
	s := lddtest.StatusJSON(t, root, "c1")
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^"+regexp.QuoteMeta("1 task(s) in a later slice than the current one (Slice 3: c); write them when its turn comes, on what exists then")+"$"), true, s["notes"])
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "planned ahead"), false, s["notes"])
	root = lddtest.Tree(t, map[string]string{"openspec/config.yaml": "schema: spec-driven\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: x\n\n- [ ] 1.1 a\n\n## Slice 2: b\n\nDelivers: y\n"})
	s = lddtest.StatusJSON(t, root, "c1")
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "later slice"), false, s["notes"])
}

func TestRankedChangesPutOpenWorkBeforeOutlinesAndDone(t *testing.T) {
	t.Parallel()
	root := lddtest.Tree(t, map[string]string{"openspec/config.yaml": "schema: spec-driven\n",
		"openspec/changes/c-done/tasks.md":    "## Slice 1: a\nDelivers: A\n- [x] 1.1 a\n",
		"openspec/changes/c-outline/tasks.md": "## Slice 1: a\nDelivers: A\n- [x] 1.1 a\n\n## Slice 2: b\nDelivers: B\n",
		"openspec/changes/c-bare/tasks.md":    "## Slice 1: a\nDelivers: A\n\n## Slice 2: b\nDelivers: B\n",
		"openspec/changes/c-open/tasks.md":    "## Slice 1: a\nDelivers: A\n- [ ] 1.1 a\n",
	})
	now := time.Now()
	for c, ago := range map[string]time.Duration{"c-outline": 4 * time.Hour, "c-bare": 3 * time.Hour, "c-open": 2 * time.Hour, "c-done": time.Minute} {
		w := now.Add(-ago)
		if err := os.Chtimes(filepath.Join(root, "openspec/changes", c, "tasks.md"), w, w); err != nil {
			t.Fatal(err)
		}
	}
	r := lddtest.JhonGit(t, root, "status", "--json")
	s := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, s["rankedChanges"], []any{"c-open", "c-bare", "c-outline", "c-done"}, r.Stdout)
}

func TestMergeCheckWaitsForOutlinedSlicesUnderDeliveryChange(t *testing.T) {
	t.Parallel()
	cfg := "delivery: change\ntest_command_override:\n  a: \"true\"\n"
	outline := "## Slice 1: a\nDelivers: A\n- [x] 1.1 a\n\n## Slice 2: b\nDelivers: B\n\n## Slice 3: c\nDelivers: C\n"
	want := "delivery: change in openspec/config.yaml merges the change once, after its last slice; 2 slice(s) of tasks.md are outlined with no tasks yet (Slice 2: b, Slice 3: c): commit each slice on the change's branch and merge when every slice is done"
	root := lddtest.DeliverProject(t, "true")
	support.Write(t, root, map[string]string{"openspec/config.yaml": cfg, lddtest.DeliverDir + "/tasks.md": outline})
	lddtest.Commit(t, root, "outline")
	lddtest.Tested(t, root)
	r := lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, r.JSON["ready"], false, r.Out())
	if r.Code == 0 {
		t.Errorf("not ready exits 0: %s", r.Out())
	}
	lddtest.Equal(t, lddtest.Reasons(r), `["`+want+`"]`, r.Out())
	d := lddtest.Check(t, root, "--action", "deploy", "--artifact", lddtest.Digest)
	lddtest.Equal(t, d.JSON["ready"], true, d.Out())

	support.Write(t, root, map[string]string{lddtest.DeliverDir + "/tasks.md": outline + "- [ ] 3.1 c\n"})
	lddtest.Commit(t, root, "unchecked")
	lddtest.Tested(t, root)
	r = lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, r.JSON["ready"], false, r.Out())
	lddtest.Match(t, lddtest.Reasons(r), `1 task\(s\) of tasks\.md are unchecked \(3\.1 c\)`, r.Out())
	lddtest.Match(t, lddtest.Reasons(r), `1 slice\(s\) of tasks\.md are outlined with no tasks yet \(Slice 2: b\)`, r.Out())

	support.Write(t, root, map[string]string{lddtest.DeliverDir + "/tasks.md": "## Slice 1: a\nDelivers: A\n- [x] 1.1 a\n\n## Slice 2: b\nDelivers: B\n- [x] 2.1 b\n"})
	lddtest.Commit(t, root, "done")
	lddtest.Tested(t, root)
	r = lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, r.JSON["ready"], true, r.Out())
	lddtest.Match(t, r.Out(), `merge with rebase`)

	per := lddtest.DeliverProject(t, "true")
	support.Write(t, per, map[string]string{lddtest.DeliverDir + "/tasks.md": outline})
	lddtest.Commit(t, per, "outline")
	lddtest.Tested(t, per)
	r = lddtest.Check(t, per, "--action", "merge")
	lddtest.Equal(t, r.JSON["ready"], true, r.Out())
}

// S7 R4: with next tasks because the current slice is only an outline, the
// status says the slice has no tasks and they are written before apply: a
// note in the human report and in --json, as every other note is.
func TestStatusNotesAnOutlineSliceBeforeApply(t *testing.T) {
	t.Parallel()
	first := "## Slice 1: a\n\nDelivers: x\n\n- [x] 1.1 a\n\n"
	const note = "Slice 2: b has no tasks: write them before apply"
	root := recordRepo(t, map[string]string{"openspec/changes/c1/tasks.md": first + "## Slice 2: b\n\nDelivers: y\n", "openspec/changes/c1/verify-report.md": "verdict: pass\n"})
	s := lddtest.StatusJSON(t, root, "c1")
	lddtest.Equal(t, s["next"], "tasks", s["notes"])
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "^"+regexp.QuoteMeta(note)+"$"), true, s["notes"])
	h := lddtest.JhonGit(t, root, "status", "c1")
	lddtest.Equal(t, h.Code, 0, h.Stderr)
	if !strings.Contains(h.Stdout, "\n  - "+note+"\n") {
		t.Errorf("the human status does not say %q:\n%s", note, h.Stdout)
	}

	// A current slice with a task, and a later outline, keep no such note.
	tasked := recordRepo(t, map[string]string{"openspec/changes/c1/tasks.md": first + "## Slice 2: b\n\nDelivers: y\n\n- [ ] 2.1 b\n\n## Slice 3: c\n\nDelivers: z\n"})
	s = lddtest.StatusJSON(t, tasked, "c1")
	lddtest.Equal(t, s["next"], "apply", s["notes"])
	lddtest.Equal(t, lddtest.AnyMatch(s["notes"], "has no tasks: write them before apply"), false, s["notes"])
	h = lddtest.JhonGit(t, tasked, "status", "c1")
	if strings.Contains(h.Stdout, "has no tasks: write them before apply") {
		t.Errorf("a current slice with a task keeps none:\n%s", h.Stdout)
	}
}
