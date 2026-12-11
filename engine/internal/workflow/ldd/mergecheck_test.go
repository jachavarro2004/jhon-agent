package ldd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// T343 (L371, L372): MergeChecked compared the merged commit with every
// merge record on disk, one `git diff` each, until one covered it, so its
// cost grew with the number of records until the hook's watchdog refused
// every merge. A record whose head is the merged commit is now looked for
// first, with no git run; the comparison runs only when none is. The
// verdict is the same for every input.

// mergeCheckRepo is a repository with LDD's layout and two commits: base, and
// merged, which changes a file of the project's code.
func mergeCheckRepo(t *testing.T) (root, base, merged string) {
	t.Helper()
	jhonRoot(t)
	root, _ = filepath.EvalSymlinks(t.TempDir())
	gitT(t, root, "init", "-q")
	write(t, filepath.Join(root, "openspec", "config.yaml"), "schema: spec-driven\n")
	write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [ ] a\n")
	write(t, filepath.Join(root, "src", "a.py"), "X = 1\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "base")
	base = revOf(t, root, "HEAD")
	write(t, filepath.Join(root, "src", "a.py"), "X = 2\n")
	gitT(t, root, "commit", "-q", "-am", "merged")
	return root, base, revOf(t, root, "HEAD")
}

func revOf(t *testing.T, root, rev string) string {
	t.Helper()
	out, ok := gitOK(root, "rev-parse", "--verify", rev)
	if !ok {
		t.Fatalf("rev-parse %s in %s", rev, root)
	}
	return strings.TrimSpace(out)
}

// writeMergeRecord writes change's ready merge check of head where every ready
// check writes its own: under the git common dir.
func writeMergeRecord(t *testing.T, root, change, head string) {
	t.Helper()
	write(t, filepath.Join(root, ".git", "jhon", "changes", change, DeliveryFile), fmt.Sprintf(`{"action":%q,"head_commit":%q}`, Merge(), head))
}

// gitDiffCount is how many `git diff` the log holds.
func gitDiffCount(t *testing.T, log string) int {
	t.Helper()
	n := 0
	for _, c := range gitCalls(t, log) {
		if strings.Contains(" "+c+" ", " diff ") {
			n++
		}
	}
	return n
}

// The cost: 150 records of another commit, and the merged commit's own
// record last in the order the records are read: covered, with no diff.
func TestAMergeOfTheCheckedCommitRunsNoDiff(t *testing.T) {
	root, base, merged := mergeCheckRepo(t)
	for i := range 150 {
		writeMergeRecord(t, root, fmt.Sprintf("c%03d", i), base)
	}
	writeMergeRecord(t, root, "zz-checked", merged)
	if got := mergeRecords(root); len(got) != 151 || got[len(got)-1].head != merged {
		t.Fatalf("records: %d, the last %+v; want 151, the merged commit's last", len(got), got[len(got)-1])
	}
	log := countGit(t)
	if !MergeChecked(root, merged) {
		t.Fatal("MergeChecked = false; want true: a ready check of the merged commit is on record")
	}
	if n := gitDiffCount(t, log); n != 0 {
		t.Errorf("%d git diff run; want none: the merged commit's own record covers it", n)
	}
}

// PRESERVE: the verdict is today's for each case the comparison exists for.
func TestMergeCheckedVerdictsAreUnchanged(t *testing.T) {
	t.Run("no record", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		if MergeChecked(root, merged) {
			t.Error("covered with no record")
		}
	})
	t.Run("a record of another commit with another tree", func(t *testing.T) {
		root, base, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", base)
		if MergeChecked(root, merged) {
			t.Error("covered by a check of a commit whose code differs")
		}
	})
	t.Run("a record of a commit whose tree differs only in the change's folder", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", merged)
		write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [x] a\n")
		gitT(t, root, "commit", "-q", "-am", "tick the task")
		after := revOf(t, root, "HEAD")
		if !MergeChecked(root, after) {
			t.Error("not covered: the commit after the check touched only the change's own folder")
		}
	})
	t.Run("a record whose head is not a sha", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", "HEAD")
		if MergeChecked(root, merged) {
			t.Error("covered by a record naming no commit")
		}
	})
	t.Run("the exact record wins at any position", func(t *testing.T) {
		for _, name := range []string{"a-first", "c005", "zz-last"} {
			root, base, merged := mergeCheckRepo(t)
			for i := range 10 {
				writeMergeRecord(t, root, fmt.Sprintf("c%03d", i), base)
			}
			writeMergeRecord(t, root, name, merged)
			if !MergeChecked(root, merged) {
				t.Errorf("%s: not covered", name)
			}
		}
	})
	t.Run("a record whose head only shares the merged commit's first characters", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		// A well-formed sha no commit has: the merged one's first 7, then others.
		other := merged[:7] + strings.Map(func(r rune) rune {
			if r == 'f' {
				return '0'
			}
			return 'f'
		}, merged[7:])
		writeMergeRecord(t, root, "c", other)
		if MergeChecked(root, merged) {
			t.Error("covered by a record of another commit that starts the same")
		}
	})
	t.Run("not a full sha", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", merged)
		if MergeChecked(root, merged[:12]) {
			t.Error("covered for an abbreviated commit")
		}
	})
}

// repeatedMergeRecords is a repository whose 20 trees (its own and 19
// worktrees) each carry the same 6 merge records, c0 to c5, over 3 heads,
// none of them the merged commit nor one whose tree differs from it only in
// the change's folder: 120 records, 6 distinct (change, head), as each
// worktree of a project carries the records its branch was cut with (L23).
func repeatedMergeRecords(t *testing.T) (root, merged string) {
	t.Helper()
	root, base, merged := mergeCheckRepo(t)
	heads := []string{base}
	for _, x := range []string{"3", "4"} {
		write(t, filepath.Join(root, "src", "a.py"), "X = "+x+"\n")
		gitT(t, root, "commit", "-q", "-am", "head "+x)
		heads = append(heads, revOf(t, root, "HEAD"))
	}
	trees := []string{root}
	parent, _ := filepath.EvalSymlinks(t.TempDir())
	for i := range 19 {
		wt := filepath.Join(parent, fmt.Sprintf("wt%02d", i))
		gitT(t, root, "worktree", "add", "-q", "--detach", wt, base)
		trees = append(trees, wt)
	}
	for _, tr := range trees {
		for i := range 6 {
			write(t, filepath.Join(tr, "openspec", "changes", fmt.Sprintf("c%d", i), DeliveryFile),
				fmt.Sprintf(`{"action":%q,"head_commit":%q}`, Merge(), heads[i%3]))
		}
	}
	if n := len(mergeRecords(root)); n != 120 {
		t.Fatalf("%d merge records; want 120", n)
	}
	return root, merged
}

// gitCallCount is how many runs the log holds whose arguments contain args.
func gitCallCount(t *testing.T, log, args string) int {
	t.Helper()
	n := 0
	for _, c := range gitCalls(t, log) {
		if strings.Contains(" "+c+" ", " "+args+" ") {
			n++
		}
	}
	return n
}

// When no record names the merged commit, each distinct (change, head) is
// compared with it once, however many trees carry its record: the number of
// git diff runs follows the distinct records, not the files (L23, L24 M2,
// M6).
func TestAMergeComparesEachDistinctRecordOnce(t *testing.T) {
	root, merged := repeatedMergeRecords(t)
	log := countGit(t)
	if MergeChecked(root, merged) {
		t.Fatal("MergeChecked = true; want false: every record's tree differs from the merged commit in src/a.py")
	}
	if n := gitDiffCount(t, log); n != 6 {
		t.Errorf("%d git diff runs for 120 records of 6 distinct (change, head); want 6", n)
	}
}

// One merge check finds the repository's top level once, not twice for
// every record it compares (L24 M3).
func TestAMergeFindsTheTopLevelOnce(t *testing.T) {
	root, merged := repeatedMergeRecords(t)
	log := countGit(t)
	MergeChecked(root, merged)
	if n := gitCallCount(t, log, "rev-parse --show-toplevel"); n != 1 {
		t.Errorf("%d top-level lookups for 120 records; want 1", n)
	}
}

// mergeRecordAt writes a ready merge check of head for change at path,
// relying on the acceptances of subjects (kind "k").
func mergeRecordAt(t *testing.T, path, change, head string, subjects ...string) {
	t.Helper()
	d := Delivery{Action: Merge(), HeadCommit: head}
	for _, s := range subjects {
		d.Accepted = append(d.Accepted, AcceptedRef{Kind: "k", Change: change, Subject: s})
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, string(b))
}

// The answer is today's for every kind of record (L24 M1): judging each
// distinct (change, head) once reuses its comparison, never a record's own
// acceptances, so two records of one pair are each held to theirs.
func TestMergeCheckedAnswersAsBeforeForEachRecord(t *testing.T) {
	// ticked is the repository with change c's task ticked in a commit after
	// merged: its tree differs from merged only in the change's folder.
	ticked := func(t *testing.T, root string) string {
		t.Helper()
		write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [x] a\n")
		gitT(t, root, "commit", "-q", "-am", "tick the task")
		return revOf(t, root, "HEAD")
	}
	common := func(root, change string) string {
		return filepath.Join(root, ".git", "jhon", "changes", change, DeliveryFile)
	}
	worktree := func(root, change string) string {
		return filepath.Join(root, "openspec", "changes", change, DeliveryFile)
	}
	accept := func(t *testing.T, root, subject string) {
		t.Helper()
		if err := grant.Accept(grant.Acceptance{Kind: "k", Root: root, Change: "c", Subject: subject, Reason: "r"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		// setup writes the records and is the commit merged.
		setup func(t *testing.T, root, base, merged string) string
		want  bool
	}{
		{"a record naming the commit", func(t *testing.T, root, base, merged string) string {
			mergeRecordAt(t, common(root, "c"), "c", merged)
			return merged
		}, true},
		{"a record whose tree differs only in the change's own folder", func(t *testing.T, root, base, merged string) string {
			mergeRecordAt(t, common(root, "c"), "c", merged)
			return ticked(t, root)
		}, true},
		{"a record whose tree differs outside the change", func(t *testing.T, root, base, merged string) string {
			mergeRecordAt(t, common(root, "c"), "c", base)
			return merged
		}, false},
		{"two records of one pair, only the second's acceptances held", func(t *testing.T, root, base, merged string) string {
			mergeRecordAt(t, worktree(root, "c"), "c", merged, "not-held")
			mergeRecordAt(t, common(root, "c"), "c", merged, "held")
			accept(t, root, "held")
			return ticked(t, root)
		}, true},
		{"two records of one pair, neither's acceptances held", func(t *testing.T, root, base, merged string) string {
			mergeRecordAt(t, worktree(root, "c"), "c", merged, "not-held")
			mergeRecordAt(t, common(root, "c"), "c", merged, "held")
			return ticked(t, root)
		}, false},
		{"no record", func(t *testing.T, root, base, merged string) string {
			return merged
		}, false},
		{"not a sha", func(t *testing.T, root, base, merged string) string {
			mergeRecordAt(t, common(root, "c"), "c", merged)
			return merged[:12]
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			root, base, merged := mergeCheckRepo(t)
			commit := tc.setup(t, root, base, merged)
			if got := MergeChecked(root, commit); got != tc.want {
				t.Errorf("MergeChecked = %v; want %v", got, tc.want)
			}
		})
	}
	// A project in a folder of its repository: the change's own folder is
	// named from the repository's top level.
	t.Run("a project in a folder of its repository", func(t *testing.T) {
		jhonRoot(t)
		top, _ := filepath.EvalSymlinks(t.TempDir())
		root := filepath.Join(top, "app")
		gitT(t, top, "init", "-q")
		write(t, filepath.Join(root, "openspec", "config.yaml"), "schema: spec-driven\n")
		write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [ ] a\n")
		write(t, filepath.Join(root, "src", "a.py"), "X = 1\n")
		gitT(t, top, "add", "-A")
		gitT(t, top, "commit", "-q", "-m", "base")
		mergeRecordAt(t, common(top, "c"), "c", revOf(t, top, "HEAD"))
		if !MergeChecked(root, ticked(t, root)) {
			t.Error("not covered: the commit after the check touched only the change's own folder")
		}
		write(t, filepath.Join(root, "src", "a.py"), "X = 2\n")
		gitT(t, top, "commit", "-q", "-am", "code")
		if MergeChecked(root, revOf(t, top, "HEAD")) {
			t.Error("covered by a check of a commit whose code differs")
		}
	})
}

// P43 (L5 A2): a record whose head has no folder of its change (an
// archive's) leaves no own path out: a later file under the change's old
// folder is not covered.
func TestMergeCheckedArchiveRecordCoversItsTreeOnly(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		want       bool
	}{
		{"the same tree", "", true},
		{"a file under the change's old folder", "openspec/changes/gone/x.go", false},
		// Tool data stays exempt for every record.
		{"a tool's data", "zz/.jhon/studio/render.mp4", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, merged := mergeCheckRepo(t)
			writeMergeRecord(t, root, "gone", merged)
			if tc.file != "" {
				write(t, filepath.Join(root, filepath.FromSlash(tc.file)), "x\n")
				gitT(t, root, "add", "-A")
			}
			gitT(t, root, "commit", "-q", "--allow-empty", "-m", "after the check")
			if got := MergeChecked(root, revOf(t, root, "HEAD")); got != tc.want {
				t.Errorf("MergeChecked = %v; want %v", got, tc.want)
			}
		})
	}
}

// One merge check lists the integrations' data folders once, not once for
// every path of every diff it reads (L24 M4).
func TestAMergeListsTheToolDataFoldersOnce(t *testing.T) {
	root, merged := repeatedMergeRecords(t)
	listed := 0
	defer func(was func() func(string) bool) { toolDataTest = was }(toolDataTest)
	toolDataTest = func() func(string) bool {
		listed++
		return layout.ToolDataTest()
	}
	MergeChecked(root, merged)
	if listed != 1 {
		t.Errorf("the data folders listed %d times for 120 records; want 1", listed)
	}
}

// The comparison uses the tool-data test it is given, never one of its own:
// a caller that lists the folders once is not undone by a listing per path.
func TestOutsideOwnUsesTheToolDataTestItIsGiven(t *testing.T) {
	diff := func(a, b string) ([]string, bool) { return []string{"src/a.py", "x/.codegraph/i"}, true }
	if got, _ := outsideOwn(diff, map[string]bool{}, func(string) bool { return false }, "", ""); len(got) != 2 {
		t.Errorf("outside = %v; want both paths: the test given marks no path as tool data", got)
	}
}

// countedPaths replaces the tool-data test MergeChecked gets with one that
// records each path it is asked about: a path a comparison tests outside the
// change's own paths.
func countedPaths(t *testing.T) *[]string {
	t.Helper()
	var asked []string
	was := toolDataTest
	t.Cleanup(func() { toolDataTest = was })
	toolDataTest = func() func(string) bool {
		test := layout.ToolDataTest()
		return func(p string) bool {
			asked = append(asked, p)
			return test(p)
		}
	}
	return &asked
}

// manyPathsCommit commits n new files under src/many in root, each a path
// outside every change, and is the commit.
func manyPathsCommit(t *testing.T, root string, n int) string {
	t.Helper()
	for i := range n {
		write(t, filepath.Join(root, "src", "many", fmt.Sprintf("f%04d.py", i)), "x\n")
	}
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "many")
	return revOf(t, root, "HEAD")
}

// A record that has nothing to do with the merged commit is answered by the
// first path of its diff: 30 records whose diffs hold 2,001 paths each, the
// first outside the change, test one path each, not every path.
func TestAMergeTestsOnlyTheFirstOutsidePathOfARecord(t *testing.T) {
	root, base, _ := mergeCheckRepo(t)
	merged := manyPathsCommit(t, root, 2000)
	for i := range 30 {
		writeMergeRecord(t, root, fmt.Sprintf("c%02d", i), base)
	}
	asked := countedPaths(t)
	log := countGit(t)
	if MergeChecked(root, merged) {
		t.Fatal("MergeChecked = true; want false: every record's tree differs from the merged commit in src/")
	}
	if n := gitDiffCount(t, log); n != 30 {
		t.Errorf("%d git diff runs; want 30, one per record", n)
	}
	if len(*asked) != 30 {
		t.Errorf("%d paths tested for 30 records whose diffs hold 2,001 paths, the first outside; want 30, one each", len(*asked))
	}
}

// A yes needs the whole list: a record whose diff is only the change's own
// paths and a tool's data is read to its last path.
func TestAMergeReadsTheWholeDiffOfARecordOfOnlyItsOwnPaths(t *testing.T) {
	root, _, merged := mergeCheckRepo(t)
	writeMergeRecord(t, root, "c", merged)
	write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [x] a\n")
	write(t, filepath.Join(root, "openspec", "changes", "c", "notes.md"), "n\n")
	write(t, filepath.Join(root, "zz", ".jhon", "studio", "render.mp4"), "v\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "own paths and tool data")
	asked := countedPaths(t)
	if !MergeChecked(root, revOf(t, root, "HEAD")) {
		t.Fatal("MergeChecked = false; want true: the tree differs only in the change's folder and a tool's data")
	}
	if want := []string{"zz/.jhon/studio/render.mp4"}; !slices.Equal(*asked, want) {
		t.Errorf("paths tested = %q; want %q, the diff's last path", *asked, want)
	}
}

// failingDiffGit puts a git on PATH whose diff writes printed and exits 1;
// every other git is the real one.
func failingDiffGit(t *testing.T, printed string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not on PATH")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" diff \"*) printf '%s\\n' '" + printed + "'; exit 1;; esac\nexec '" + real + "' \"$@\"\n"
	write(t, filepath.Join(bin, "git"), script)
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A diff git could not write whole never covers; a record stopped at its
// first outside path is not covered, and does not keep a later record that
// covers from answering.
func TestAMergeIsNeverCoveredByADiffGitCouldNotWrite(t *testing.T) {
	ticked := func(t *testing.T, root string) string {
		t.Helper()
		write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [x] a\n")
		gitT(t, root, "commit", "-q", "-am", "tick the task")
		return revOf(t, root, "HEAD")
	}
	// noCommit is a well-formed sha no commit has.
	noCommit := strings.Repeat("e", 40)
	t.Run("a record whose head does not resolve", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "a-missing", noCommit)
		after := ticked(t, root)
		if MergeChecked(root, after) {
			t.Error("covered by a record whose head does not resolve")
		}
		writeMergeRecord(t, root, "c", merged)
		if !MergeChecked(root, after) {
			t.Error("not covered: a later record's tree differs only in the change's own folder")
		}
	})
	t.Run("a git that fails after writing the change's own path", func(t *testing.T) {
		root, _, merged := mergeCheckRepo(t)
		writeMergeRecord(t, root, "c", merged)
		after := ticked(t, root)
		if !MergeChecked(root, after) {
			t.Fatal("not covered with git working: the tree differs only in the change's own folder")
		}
		failingDiffGit(t, "openspec/changes/c/tasks.md")
		if MergeChecked(root, after) {
			t.Error("covered by a diff whose git failed")
		}
	})
	t.Run("a record stopped at its first outside path, then one that covers", func(t *testing.T) {
		root, base, _ := mergeCheckRepo(t)
		writeMergeRecord(t, root, "a-unrelated", base)
		writeMergeRecord(t, root, "c", manyPathsCommit(t, root, 2000))
		asked := countedPaths(t)
		if !MergeChecked(root, ticked(t, root)) {
			t.Error("not covered: the later record of c differs from the commit only in the change's own folder")
		}
		if len(*asked) != 1 {
			t.Errorf("%d paths tested; want 1: the unrelated record stops at its first outside path, c's diff is all its own", len(*asked))
		}
	})
}

// Wherever the one outside path lies in a record's diff, it is not covered:
// first, before the change's own paths, or last, after them, where the
// whole diff is read to find it.
func TestMergeCheckedIsFalseWhereverTheOutsidePathLies(t *testing.T) {
	for _, tc := range []struct{ name, outside string }{
		{"an outside path first and own paths after", "a.py"},
		{"own paths first and one outside path last", "zz.py"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _, merged := mergeCheckRepo(t)
			writeMergeRecord(t, root, "c", merged)
			write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [x] a\n")
			write(t, filepath.Join(root, "openspec", "changes", "c", "notes.md"), "n\n")
			write(t, filepath.Join(root, tc.outside), "Y = 1\n")
			gitT(t, root, "add", "-A")
			gitT(t, root, "commit", "-q", "-m", "own paths and one outside")
			asked := countedPaths(t)
			if MergeChecked(root, revOf(t, root, "HEAD")) {
				t.Errorf("covered: %s differs outside the change", tc.outside)
			}
			if want := []string{tc.outside}; !slices.Equal(*asked, want) {
				t.Errorf("paths tested = %q; want %q", *asked, want)
			}
		})
	}
}

// Every other reader of a record's comparison (deliver check, the slice
// commit and slices-tested checks, status) shows the outside paths: it
// still gets every one of them, in the diff's order.
func TestOutsideRecordListsEveryOutsidePathInOrder(t *testing.T) {
	root, base, _ := mergeCheckRepo(t)
	write(t, filepath.Join(root, "a.py"), "A = 1\n")
	write(t, filepath.Join(root, "openspec", "changes", "c", "tasks.md"), "## Slice 1: a\n\n- [x] a\n")
	write(t, filepath.Join(root, "src", "b.py"), "B = 1\n")
	write(t, filepath.Join(root, "zz", ".jhon", "studio", "render.mp4"), "v\n")
	write(t, filepath.Join(root, "zz", "c.py"), "C = 1\n")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "-q", "-m", "several outside")
	after := revOf(t, root, "HEAD")
	want := []string{"a.py", "src/a.py", "src/b.py", "zz/c.py"}
	if got, ok := outsideRecord(root, "c", base, after); !ok || !slices.Equal(got, want) {
		t.Errorf("outsideRecord = %q, %v; want %q, true", got, ok, want)
	}
	diff := func(a, b string) ([]string, bool) { return vcs.TreeDiff(root, a, b) }
	if got, ok := outsideRecordBy(diff, root, "c", base, after); !ok || !slices.Equal(got, want) {
		t.Errorf("outsideRecordBy = %q, %v; want %q, true", got, ok, want)
	}
}

// A record whose diff's first path lies outside its change answers the
// merge check without waiting for the rest of git's output: git is ended
// at that path, and no stall is recorded.
func TestAMergeEndsTheDiffOfARecordAtItsFirstOutsidePath(t *testing.T) {
	root, base, merged := mergeCheckRepo(t)
	writeMergeRecord(t, root, "c", base)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not on PATH")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" diff \"*) printf 'src/a.py\\n'; exec sleep 30;; esac\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	stalls := len(project.GitStalls())
	start := time.Now()
	if MergeChecked(root, merged) {
		t.Error("covered: the record's tree differs from the merged commit in src/a.py")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %v; want the diff ended at its first outside path", took)
	}
	if n := len(project.GitStalls()); n != stalls {
		t.Errorf("%d stalls recorded; want %d: a diff ended at its answer is no stall", n, stalls)
	}
}
