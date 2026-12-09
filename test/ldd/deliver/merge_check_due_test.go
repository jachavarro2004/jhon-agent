// T272 (S5, D3): the merge check holds what the commit and the PR only
// note. `jhon deliver check <change> --action merge` is not ready without
// the change's RED before GREEN, and under `delivery: change` without a
// passing run on record of each slice commit's tree, made at any time: a
// slice committed untested is repaired by running the change's tests on that
// commit in a worktree of its own, no history rewritten, and the reason
// names those commands. A slice whose commit holds nothing the default
// branch did not (delivered by another PR) owes no run.

package deliver

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// sliceBranch is a project under `delivery: change` on branch feat, its
// change c1 planned in two slices.
func sliceBranch(t *testing.T) (root, config string) {
	t.Helper()
	root = lddtest.Workspace(t, "a", "true", "b", "true", "c", "true", "d", "true")
	config = filepath.Join(root, "openspec", "config.yaml")
	b := support.Read(t, config)
	support.Write(t, root, map[string]string{"openspec/config.yaml": b + "delivery: change\n",
		"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [ ] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"})
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	return root, config
}

// run records a run of c1 with the test command set to cmd, wanting exit.
func runWith(t *testing.T, root, config, cmd string, want int) {
	t.Helper()
	b := support.Read(t, config)
	if cmd != "true" {
		support.Write(t, root, map[string]string{"openspec/config.yaml": strings.Replace(b, "  a: true\n", "  a: "+cmd+"\n", 1)})
	}
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, want, "jhon executions run c1 with "+cmd)
	if cmd != "true" {
		support.Write(t, root, map[string]string{"openspec/config.yaml": b})
		// The index learns the file is as committed again.
		support.Git(t, root, "update-index", "-q", "--refresh")
	}
}

// rebaseMergeGuard is route-guard's answer to `gh pr merge` of HEAD in root
// with --rebase, the form `delivery: change` merges with.
func rebaseMergeGuard(t *testing.T, root string) support.Result {
	t.Helper()
	sha := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	payload := `{"tool_name": "Bash", "cwd": "` + root + `", "permission_mode": "default", "tool_input": {"command": "gh pr merge 1 --rebase --match-head-commit ` + sha + `"}}`
	return support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "route-guard"}, Env: support.Env(), Stdin: payload})
}

func TestMergeCheckHoldsEachSliceCommitsTree(t *testing.T) {
	t.Parallel()
	root, config := sliceBranch(t)
	base := strings.TrimSpace(support.Git(t, root, "rev-parse", "main"))
	// Slice 1 committed with no run of its tree, as a note now lets it.
	support.Write(t, root, map[string]string{"a/one.go": "package a\n", "a/one_test.go": "package a\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"})
	slice1 := lddtest.GitCommit(t, root, "slice 1")
	// Slice 2 with its RED before GREEN, the record committed with it.
	support.Write(t, root, map[string]string{"a/two.go": "package a\n", "a/two_test.go": "package a\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [x] 2.1 b\n"})
	runWith(t, root, config, `"false"`, 1)
	runWith(t, root, config, `true`, 0)
	lddtest.GitCommit(t, root, "slice 2")

	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "slice 1's tree was never tested")
	wt := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-worktrees", "c1-"+slice1[:7])
	want := "Slice 1: a of c1, committed at " + slice1[:12] + ", has no passing run of its tree on record (a run that passed, complete and undisturbed, not a unit's, on that tree: its record committed then or later, or kept in a worktree of it). Run the change's tests on that commit, with no history rewritten:\n" +
		"  git worktree add --detach " + wt + " " + slice1 + "\n" +
		"  cd " + wt + " && jhon executions run c1 --affected " + base + "\n" +
		"Keep that worktree until `jhon deliver check c1 --action merge` is ready, then remove it: `git worktree remove " + wt + "`. If those tests fail on that tree, the slice is the owner's to decide: tell the owner, and never rewrite the branch for it."
	if !strings.Contains(r.Stdout, want) {
		t.Errorf("the reason names the repair:\n got %s\nwant %s", r.Stdout, want)
	}
	lddtest.NoMatch(t, r.Stdout, `Slice 2: b of c1, committed`, "slice 2's tree is tested")

	// The repair: the change's tests on that commit, in a worktree of its own.
	support.Git(t, root, "worktree", "add", "-q", "--detach", wt, slice1)
	lddtest.Equal(t, lddtest.JhonGit(t, wt, "executions", "run", "c1", "--affected", base).Code, 0, "the repair run")
	r = lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 0, "every slice commit's tree tested: "+r.Stdout)
	// The branch kept its commits: nothing was rewritten.
	lddtest.Equal(t, strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD~1")), slice1, "no history rewritten")
}

// The record committed after the commit it tests counts, and a slice whose
// commit holds, but for the change's folder, the default branch's tree owes
// no run (condition 6).
func TestMergeCheckSliceRecordLaterAndSliceDeliveredElsewhere(t *testing.T) {
	t.Parallel()
	root, config := sliceBranch(t)
	// Slice 1 was delivered by another PR: only its box is checked here.
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [ ] 2.1 b\n"})
	lddtest.GitCommit(t, root, "slice 1 delivered in another PR")
	runWith(t, root, config, `"false"`, 1)
	// Slice 2 committed first, its passing run and record committed after.
	support.Write(t, root, map[string]string{"a/two.go": "package a\n", "a/two_test.go": "package a\n", "openspec/changes/c1/tasks.md": "## Slice 1: a\n\nDelivers: CA-01\n\n- [x] 1.1 a\n\n## Slice 2: b\n\nDelivers: CA-02\n\n- [x] 2.1 b\n"})
	lddtest.GitCommit(t, root, "slice 2")
	runWith(t, root, config, `true`, 0)
	lddtest.GitCommit(t, root, "slice 2's record")
	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 0, "a record committed later, and a slice delivered elsewhere: "+r.Stdout)
}

// P24 (P11, odd/tasks/plan-after-phase2.md L44, L157): a slice commit that
// changes, outside the change's own paths, only documentation (.md .mdx
// .rst .adoc) no test of the repository names owes no run, as an affected
// run would test nothing for it. Documentation a test names, any other file
// (a requirements.txt) and code still owe theirs. An untested last slice of
// such documentation is not listed, and HEAD's tree, tested but for it, is
// ready and merges; HEAD's tree is still checked for any other path, with
// the same reason, and a path in the change's folder is still no difference.
func TestMergeCheckASliceOfProseNoTestReadsOwesNoRun(t *testing.T) {
	t.Parallel()
	tasks := func(done int) string {
		out := ""
		for i, n := range []string{"a", "b", "c"} {
			box := " "
			if i < done {
				box = "x"
			}
			out += "## Slice " + string(rune('1'+i)) + ": " + n + "\n\nDelivers: CA-0" + string(rune('1'+i)) + "\n\n- [" + box + "] " + string(rune('1'+i)) + ".1 " + n + "\n\n"
		}
		return out
	}
	for _, c := range []struct {
		name   string
		slice2 map[string]string
		held   bool
		slice1 map[string]string // more files slice 1 adds
		before map[string]string // a commit closing no slice, before slice 2
		gone   []string          // the files slice 2 deletes
		link   [2]string         // a symlink slice 1 adds: target, path
		slice3 map[string]string // slice 2 tested, slice 3 these files and untested
		final  string            // slice 3's paths HEAD's tree check names, "" when the merge is ready
	}{
		{name: "prose no test names", slice2: map[string]string{"README.md": "# a\n"}},
		{name: "prose a test names", slice2: map[string]string{"docs/guide.md": "# guide\n"}, held: true},
		{name: "a requirements.txt", slice2: map[string]string{"requirements.txt": "requests\n"}, held: true},
		{name: "code", slice2: map[string]string{"a/two.go": "package a\n"}, held: true},
		{name: "an unread .mdx", slice2: map[string]string{"site/page.mdx": "# p\n"}},
		{name: "an unread .rst", slice2: map[string]string{"intro.rst": "Intro\n=====\n"}},
		{name: "an unread .adoc", slice2: map[string]string{"manual.adoc": "= M\n"}},
		{name: "an unread upper-case .MD", slice2: map[string]string{"NOTES.MD": "# n\n"}},
		{name: "deleting an unread doc", slice1: map[string]string{"old.md": "# old\n"}, gone: []string{"old.md"}},
		{name: "prose and one code file", slice2: map[string]string{"README.md": "# a\n", "a/two.go": "package a\n"}, held: true},
		{name: "a .yaml", slice2: map[string]string{"deploy.yaml": "a: 1\n"}, held: true},
		{name: "a file under docs/ that is not prose", slice2: map[string]string{"docs/diagram.svg": "<svg/>\n"}, held: true},
		{name: "tests only", slice2: map[string]string{"a/two_test.go": "package a\n"}, held: true},
		{name: "prose a JavaScript test names", slice1: map[string]string{"web/app.test.ts": "import fs from 'fs'; fs.readFileSync('CHANGES.md')\n"}, slice2: map[string]string{"CHANGES.md": "# c\n"}, held: true},
		{name: "prose a Go test reads", slice1: map[string]string{"a/doc_test.go": "package a\n\nimport \"os\"\n\nvar _, _ = os.ReadFile(\"../NOTES.md\")\n"}, slice2: map[string]string{"NOTES.md": "# n\n"}, held: true},
		{name: "prose Rust code embeds", slice1: map[string]string{"r/src/lib.rs": "#![doc = include_str!(\"../README.md\")]\n"}, slice2: map[string]string{"README.md": "# a\n"}, held: true},
		{name: "prose a doctest glob covers", slice1: map[string]string{"setup.cfg": "[tool:pytest]\naddopts = --doctest-glob=*.md\n"}, slice2: map[string]string{"README.md": "# a\n"}, held: true},
		{name: "prose a symlink points at", slice1: map[string]string{"legacy.md": "# old\n"}, slice2: map[string]string{"legacy.md": "# new\n"}, link: [2]string{"../legacy.md", "a/legacy"}, held: true},
		{name: "prose whose folder Go embeds", slice1: map[string]string{"a/embed.go": "package a\n\nimport \"embed\"\n\n//go:embed guides\nvar guides embed.FS\n", "a/guides/old.md": "# old\n"}, slice2: map[string]string{"a/guides/old.md": "# new\n"}, held: true},
		{name: "prose a symlink to its folder reads", slice1: map[string]string{"manual/intro.md": "# old\n"}, slice2: map[string]string{"manual/intro.md": "# new\n"}, link: [2]string{"../manual", "a/manual"}, held: true},
		{name: "prose a shell script reads", slice1: map[string]string{"scripts/show.sh": "cat USAGE.md\n"}, slice2: map[string]string{"USAGE.md": "# u\n"}, held: true},
		{name: "prose a Dockerfile copies", slice1: map[string]string{"Dockerfile": "FROM scratch\nCOPY README.md /\n"}, slice2: map[string]string{"README.md": "# a\n"}, held: true},
		{name: "prose named only by other prose", slice1: map[string]string{"INDEX.md": "see [notes](NOTES.md)\n"}, slice2: map[string]string{"NOTES.md": "# n\n"}},
		{name: "code renamed to .md", gone: []string{"a/one.go"}, slice2: map[string]string{"a/one.md": "package a\n"}, held: true},
		{name: "code in a commit before a slice of prose", before: map[string]string{"a/mid.go": "package a\n"}, slice2: map[string]string{"README.md": "# a\n"}, held: true},
		{name: "an untested last slice of prose", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"README.md": "# a\n"}},
		{name: "an untested last slice of .rst, .mdx and .adoc", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"intro.rst": "Intro\n=====\n", "site/page.mdx": "# p\n", "manual.adoc": "= M\n"}},
		{name: "an untested last slice of an upper-case .MD", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"NOTES.MD": "# n\n"}},
		{name: "an untested last slice of an image", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"img.png": "png\n"}, final: "1 path(s) differ (img.png)"},
		{name: "an untested last slice of a .md.py", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"x.md.py": "X = 1\n"}, final: "1 path(s) differ (x.md.py)"},
		{name: "an untested last slice of code in a folder named .md", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"pkg.md/mod.py": "X = 1\n"}, final: "1 path(s) differ (pkg.md/mod.py)"},
		{name: "an untested last slice of prose and a new test", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"README.md": "# a\n", "a/test_new.py": "def test_x():\n    pass\n"}, final: "2 path(s) differ (README.md, a/test_new.py)"},
		{name: "an untested last slice of a requirements.txt", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"requirements.txt": "requests\n"}, final: "1 path(s) differ (requirements.txt)"},
		{name: "an untested last slice of prose a Go test reads", slice1: map[string]string{"a/doc_test.go": "package a\n\nimport \"os\"\n\nvar _, _ = os.ReadFile(\"../NOTES.md\")\n"}, slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"NOTES.md": "# n\n"}, final: "1 path(s) differ (NOTES.md)"},
		{name: "an untested last slice of prose a test names", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"docs/guide.md": "# guide\n"}, final: "1 path(s) differ (docs/guide.md)"},
		{name: "an untested last slice of prose and code", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"README.md": "# a\n", "a/four.go": "package a\n"}, final: "2 path(s) differ (README.md, a/four.go)"},
		{name: "an untested last slice of a file in the change's folder", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"openspec/changes/c1/notes.txt": "n\n"}},
		{name: "an untested last slice of code and a file in the change's folder", slice2: map[string]string{"a/two.go": "package a\n"}, slice3: map[string]string{"openspec/changes/c1/notes.txt": "n\n", "a/four.go": "package a\n"}, final: "1 path(s) differ (a/four.go)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root, config := sliceBranch(t)
			// Slice 1: code and a pytest module that reads docs/guide.md, RED
			// before GREEN, its record committed with it.
			files := map[string]string{"a/one.go": "package a\n", "a/one_test.go": "package a\n",
				"a/test_docs.py": "def test_guide():\n    assert open('docs/guide.md').read()\n", "openspec/changes/c1/tasks.md": tasks(1)}
			for k, v := range c.slice1 {
				files[k] = v
			}
			support.Write(t, root, files)
			if c.link[1] != "" {
				if err := os.Symlink(c.link[0], filepath.Join(root, c.link[1])); err != nil {
					t.Fatal(err)
				}
			}
			runWith(t, root, config, `"false"`, 1)
			runWith(t, root, config, `true`, 0)
			slice1 := lddtest.GitCommit(t, root, "slice 1")
			if c.before != nil {
				support.Write(t, root, c.before)
				lddtest.GitCommit(t, root, "no slice")
			}
			// Slice 2 committed with no run of its tree.
			slice2Files := map[string]string{"openspec/changes/c1/tasks.md": tasks(2)}
			for k, v := range c.slice2 {
				slice2Files[k] = v
			}
			support.Write(t, root, slice2Files)
			for _, p := range c.gone {
				if err := os.Remove(filepath.Join(root, p)); err != nil {
					t.Fatal(err)
				}
			}
			if c.slice3 != nil {
				// Slice 2 tested, its record committed after it; slice 3
				// untested and last.
				lddtest.GitCommit(t, root, "slice 2")
				runWith(t, root, config, `true`, 0)
				lddtest.GitCommit(t, root, "slice 2's record")
				c.slice3["openspec/changes/c1/tasks.md"] = tasks(3)
				support.Write(t, root, c.slice3)
				lddtest.GitCommit(t, root, "slice 3")
				r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
				lddtest.NoMatch(t, r.Stdout, `Slice [12]: [ab] of c1, committed`, "slices 1 and 2 are tested")
				if c.final == "" {
					lddtest.Equal(t, r.Code, 0, "HEAD's tree differs from the tested one only in what no test reads: "+r.Stdout)
					lddtest.NoMatch(t, r.Stdout, `Slice 3: c of c1, committed`, "slice 3 is not held")
					g := rebaseMergeGuard(t, root)
					lddtest.Equal(t, g.Code, 0, "gh pr merge of HEAD", g.Out())
					if _, inFolder := c.slice3["openspec/changes/c1/notes.txt"]; inFolder {
						return
					}
					// A deploy ships HEAD itself, so it stays exact (a release
					// passes the same condition, with a digest for artifact).
					head := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
					d := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "deploy", "--artifact", head)
					lddtest.Equal(t, d.Code, 1, "a deploy of a HEAD whose documentation was never tested: "+d.Stdout)
					lddtest.Match(t, d.Stdout, regexp.QuoteMeta("HEAD's tree is not the tested tree: "), "the deploy's HEAD-tree check")
					return
				}
				lddtest.Equal(t, r.Code, 1, "HEAD's tree was never tested")
				lddtest.Match(t, r.Stdout, `(?m)`+regexp.QuoteMeta("HEAD's tree is not the tested tree: "+c.final+"; test this revision; order: a passing run (`jhon executions run c1 --affected main`), commit the tree it tested, then `jhon deliver check`")+`$`, "the HEAD-tree check")
				g := rebaseMergeGuard(t, root)
				lddtest.Equal(t, g.Code, 2, "gh pr merge of HEAD", g.Out())
				return
			}
			slice2 := lddtest.GitCommit(t, root, "slice 2")
			// Slice 3 tested, so HEAD's tree is a tested one.
			support.Write(t, root, map[string]string{"a/three.go": "package a\n", "openspec/changes/c1/tasks.md": tasks(3)})
			runWith(t, root, config, `true`, 0)
			lddtest.GitCommit(t, root, "slice 3")

			r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
			lddtest.NoMatch(t, r.Stdout, `Slice [13]: [ac] of c1, committed`, "slices 1 and 3 are tested")
			if !c.held {
				lddtest.Equal(t, r.Code, 0, "a slice of prose no test names: "+r.Stdout)
				lddtest.NoMatch(t, r.Stdout, `Slice 2: b of c1, committed`, "slice 2 is not held")
				return
			}
			lddtest.Equal(t, r.Code, 1, "slice 2's tree was never tested")
			wt := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-worktrees", "c1-"+slice2[:7])
			want := "Slice 2: b of c1, committed at " + slice2[:12] + ", has no passing run of its tree on record (a run that passed, complete and undisturbed, not a unit's, on that tree: its record committed then or later, or kept in a worktree of it). Run the change's tests on that commit, with no history rewritten:\n" +
				"  git worktree add --detach " + wt + " " + slice2 + "\n" +
				"  cd " + wt + " && jhon executions run c1 --affected " + slice1 + "\n" +
				"Keep that worktree until `jhon deliver check c1 --action merge` is ready, then remove it: `git worktree remove " + wt + "`. If those tests fail on that tree, the slice is the owner's to decide: tell the owner, and never rewrite the branch for it."
			if !strings.Contains(r.Stdout, want) {
				t.Errorf("the reason names the repair:\n got %s\nwant %s", r.Stdout, want)
			}
		})
	}
}

// The merge check holds the RED before GREEN a PR only notes.
func TestMergeCheckHoldsRedBeforeGreen(t *testing.T) {
	t.Parallel()
	root := lddtest.Workspace(t, "a", "true", "b", "true", "c", "true", "d", "true")
	support.GitRepo(t, root)
	support.Git(t, root, "checkout", "-q", "-B", "main")
	lddtest.GitCommit(t, root, "base")
	support.Git(t, root, "checkout", "-q", "-b", "c1")
	support.Write(t, root, map[string]string{"a/one.go": "package a\n", "a/one_test.go": "package a\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, 0, "a GREEN with no RED")
	lddtest.GitCommit(t, root, "c1")
	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "no RED before GREEN")
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta("this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always)"), "the reason")
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta("Keep the work as it is: never undo, restore or stash code to redo a step"), "the reason keeps the work")
	if _, err := os.Stat(filepath.Join(root, ".git", "jhon", "changes", "c1", "delivery.json")); err == nil {
		t.Errorf("a check that is not ready records nothing")
	}
}
