package deliver

// T316 (odd/tasks/phase2-guards.md; the owner's rule of L222, "Entregar con
// una nota"): in a repository where discovery finds no project with tests,
// the full run has nothing to run, and the delivery refusal named that same
// full run, so it could never clear. Now a complete full run whose record
// says it found no project with tests here, nor at the change's base, is
// the tested tree, with a note that says so and names how to declare a test
// command. Every way a change could make a repository with tests look like
// one with none is refused, each with the reason that names what clears it.

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

const (
	// noTestsFix is what the note and the run say works where there is no
	// project at all: test_command_override applies to no project there.
	noTestsFix  = "Jhon finds a project by its package.json, go.mod, pyproject.toml or Cargo.toml, and test_command_override applies only to a project it finds: to have Jhon run this repository's tests, add a package.json at its root holding `{\"private\": true, \"scripts\": {\"test\": \"<the command that runs them>\"}}`, which the full run runs as `npm test`"
	noTestsNote = "the last test run (the full run) found no project here, nor one with tests at the change's base, so there was nothing to run; " + noTestsFix
	noTestsSaid = "no project with tests was found here, nor at the change's base: `jhon deliver check` takes this run as the tested tree, with a note; " + noTestsFix
	// exemptFix is the fix for a structurally exempt root project with a
	// package.json, and exemptPyFix for one with a pyproject.toml only.
	exemptFix      = ". is structurally_exempt (no test command, no test configuration, no test or source file), for which test_command_override is ignored: to have Jhon run tests there, add `\"scripts\": {\"test\": \"<the command that runs them>\"}` to package.json"
	exemptPyFix    = ". is structurally_exempt (no test command, no test configuration, no test or source file), for which test_command_override is ignored: to have Jhon run tests there, add its tests under tests/ and, under test_command_override in openspec/config.yaml, the line `  .: \"<the command that runs them>\"`"
	noTestsHead    = "the last test run (the full run) found no project with tests here, nor at the change's base, so there was nothing to run; "
	fullRunRefusal = "the last test run did not pass: it ran no project; run `jhon executions run v` (the full run), then `jhon deliver check`"
)

// noTestsRepo is a repository whose main holds documents, the active change
// v and base's files, on branch feat with change applied and committed (a
// path mapped to "" is removed with git rm).
func noTestsRepo(t *testing.T, base, change map[string]string) string {
	t.Helper()
	root := support.GitRepo(t, lddtest.Temp(t))
	files := map[string]string{"docs/index.md": "# Docs\n", lddtest.DeliverDir + "/tasks.md": "- [x] done\n", "openspec/config.yaml": "schema: spec-driven\n"}
	maps.Copy(files, base)
	support.Write(t, root, files)
	lddtest.Commit(t, root, "base")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	written := map[string]string{"docs/more.md": "# More\n"}
	for p, s := range change {
		if s == "" {
			support.Git(t, root, "rm", "-rq", p)
		} else {
			written[p] = s
		}
	}
	support.Write(t, root, written)
	lddtest.Commit(t, root, "the change")
	return root
}

// fullRun is the change's full run, passed, its record committed.
func fullRun(t *testing.T, root string) (support.Result, map[string]any) {
	t.Helper()
	r := lddtest.JhonGit(t, root, "executions", "run", lddtest.DeliverChange, "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	rec := lddtest.Object(t, support.Read(t, filepath.Join(root, lddtest.DeliverDir, "execution-record.json")))
	lddtest.Commit(t, root, "record")
	return r, rec
}

// mergeGuard is route-guard's exit code for `gh pr merge` of HEAD in root.
func mergeGuard(t *testing.T, root string) support.Result {
	t.Helper()
	sha := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	payload := `{"tool_name": "Bash", "cwd": "` + root + `", "permission_mode": "default", "tool_input": {"command": "gh pr merge 1 --squash --match-head-commit ` + sha + `"}}`
	return support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "route-guard"}, Env: support.Env(), Stdin: payload})
}

// taken is a merge check of root that is ready, with the note, and a merge
// route-guard lets through.
func taken(t *testing.T, root, note string) {
	t.Helper()
	c := lddtest.Check(t, root)
	lddtest.Equal(t, c.Code, 0, c.Out())
	lddtest.Equal(t, c.JSON["notes"], []any{note})
	c = lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, c.Code, 0, c.Out())
	lddtest.Equal(t, c.JSON["reasons"], []any{})
	lddtest.Equal(t, c.JSON["notes"], []any{note})
	g := mergeGuard(t, root)
	lddtest.Equal(t, g.Code, 0, "gh pr merge of the tested tree", g.Out())
}

// refusedNoTests is a merge check of root refused with exactly reason among its
// reasons and no note of a run of nothing, and route-guard refusing the
// merge.
func refusedNoTests(t *testing.T, root, reason string) {
	t.Helper()
	c := lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, c.Code, 1, c.Out())
	lddtest.Equal(t, slices.Contains(c.JSON["reasons"].([]any), any(reason)), true, c.JSON["reasons"])
	lddtest.Equal(t, lddtest.AnyMatch(c.JSON["notes"], "found no project with tests|ran no test here"), false, c.JSON["notes"])
	g := mergeGuard(t, root)
	lddtest.Equal(t, g.Code, 2, "gh pr merge of an untested tree", g.Out())
}

// A repository with no project, and one whose only project is
// structurally_exempt (a package.json with no script and no Node file): the
// full run says it found none here nor at the base, its record says so with
// the base it read, and the check, the merge check and route-guard's merge
// take it with the note.
func TestAFullRunWithNoProjectWithTestsIsTheTestedTree(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		base       map[string]string
		note, said string
	}{
		"no project":                    {nil, noTestsNote, noTestsSaid},
		"a structurally exempt project": {map[string]string{"package.json": `{"name": "x"}` + "\n"}, noTestsHead + exemptFix, "no project with tests was found here, nor at the change's base: `jhon deliver check` takes this run as the tested tree, with a note; " + exemptFix},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := noTestsRepo(t, c.base, nil)
			main := strings.TrimSpace(support.Git(t, root, "rev-parse", "main"))
			r, rec := fullRun(t, root)
			notes := lddtest.NotesOf(t, r.Stdout)
			lddtest.Equal(t, slices.Contains(notes, "no project selected; the record holds no execution"), true, notes)
			lddtest.Equal(t, slices.Contains(notes, c.said), true, notes)
			want := map[string]any{"base": main}
			if c.base != nil {
				want["exempt"] = []any{"."}
			}
			lddtest.Equal(t, rec["no_testable_project"], want)
			lddtest.Equal(t, rec["executions"], []any{})
			lddtest.Equal(t, rec["scope"], "full")
			taken(t, root, c.note)
		})
	}
}

// A project discovery marks unknown (tests may exist, no command is
// certain) is not "no project with tests": the record names it, and the
// refusal names the fix, test_command_override (S11). The same for a uv
// project whose extra has an invalid name (T315).
func TestAnUnknownProjectIsRefusedWithItsFix(t *testing.T) {
	t.Parallel()
	const reason = "the last test run did not pass: it ran no project, since discovery marks . unknown (tests may exist, but no test command is certain; `jhon status` says why): declare the command under test_command_override in openspec/config.yaml, then run `jhon executions run v` (the full run) and `jhon deliver check`"
	for name, base := range map[string]map[string]string{
		"tests with no command": {"pyproject.toml": "[project]\nname = \"x\"\n", "tests/test_a.py": "def test_a():\n    pass\n"},
		"an invalid extra name (T315)": {
			"pyproject.toml": "[project]\nname = \"a\"\n\n[project.optional-dependencies]\n\"t;x\" = [\"pytest\"]\n\n[tool.pytest.ini_options]\naddopts = \"-q\"\n",
			"uv.lock":        "version = 1\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := noTestsRepo(t, base, nil)
			r, rec := fullRun(t, root)
			lddtest.Equal(t, slices.Contains(lddtest.NotesOf(t, r.Stdout), "not run, unknown: ."), true, r.Stdout)
			lddtest.Equal(t, rec["unknown_projects"], []any{"."})
			lddtest.Equal(t, rec["no_testable_project"], nil)
			refusedNoTests(t, root, reason)
		})
	}
}

// The change takes the tests, their command or their project away: the
// base, read the same way, has one, so the run is refused, naming it. A
// manifest edited so that the test command goes (the package.json's test
// script), a test folder deleted (the base's tests had no command: unknown
// is never none), a project deleted, the LDD config's override removed.
func TestAChangeThatTakesTheTestsAwayIsRefused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		base, change map[string]string
		at           string
		// exempt is whether the change leaves the root project exempt.
		exempt bool
	}{
		"the manifest's test command removed": {
			base:   map[string]string{"package.json": `{"name": "x", "scripts": {"test": "true"}}` + "\n"},
			change: map[string]string{"package.json": `{"name": "x"}` + "\n"}, at: ".", exempt: true},
		"the test folder deleted": {
			base:   map[string]string{"package.json": `{"name": "x"}` + "\n", "__tests__/a.test.js": "test('a', () => {})\n"},
			change: map[string]string{"__tests__": ""}, at: ".", exempt: true},
		"the project deleted": {
			base:   map[string]string{"a/go.mod": "module example.com/a\n", "a/a.go": "package a\n", "a/a_test.go": "package a\n"},
			change: map[string]string{"a": ""}, at: "a"},
		"the override removed with the code": {
			base: map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n", "x.py": "X = 1\n",
				"openspec/config.yaml": "schema: spec-driven\ntest_command_override:\n  .: \"true\"\n"},
			change: map[string]string{"x.py": "", "openspec/config.yaml": "schema: spec-driven\n"}, at: ".", exempt: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := noTestsRepo(t, c.base, c.change)
			main := strings.TrimSpace(support.Git(t, root, "rev-parse", "main"))
			r, rec := fullRun(t, root)
			want := map[string]any{"base": main, "at_base": []any{c.at}}
			if c.exempt {
				want["exempt"] = []any{"."}
			}
			lddtest.Equal(t, rec["no_testable_project"], want)
			lddtest.Equal(t, slices.Contains(lddtest.NotesOf(t, r.Stdout), "no project with tests was found here, but the change's base has "+c.at+" with tests, a code check, or tests with no certain command: the change removes them or what runs them, so `jhon deliver check` does not take this run as the tested tree"), true, r.Stdout)
			refusedNoTests(t, root, "the last test run did not pass: it ran no project and found none with tests here, but the change's base has "+c.at+" with tests, a code check, or tests with no certain command: the change removes them or what runs them, which no run here tests; restore them and run `jhon executions run v` (the full run), or, if the change means to remove them, tell the owner, who decides")
		})
	}
}

// An edit of the LDD config that declares no test command away (here
// executions_jobs) in a repository that has none, here or at the base,
// is taken: the base is read with its own config, so the config cannot
// hide one (the case above), and refusing every config edit would leave
// such a repository's change of its config with no delivery at all.
func TestAConfigEditWithNoTestsAtEitherEndIsTaken(t *testing.T) {
	t.Parallel()
	root := noTestsRepo(t, nil, map[string]string{"openspec/config.yaml": "schema: spec-driven\nexecutions_jobs: 1\n"})
	fullRun(t, root)
	taken(t, root, noTestsNote)
}

// PRESERVE: a repository with tests whose executions_inert covers them
// still runs them in a full run (executions_inert is a selection setting):
// the record holds the execution and says nothing of no tests.
func TestAFullRunOfAProjectWithTestsWritesNoSuchField(t *testing.T) {
	t.Parallel()
	root := noTestsRepo(t, map[string]string{"a/go.mod": "module example.com/a\n", "a/a.go": "package a\n",
		"openspec/config.yaml": "schema: spec-driven\nexecutions_inert: [a/]\ntest_command_override:\n  a: \"true\"\nlint_command_override:\n  a: \"true\"\nformat_command_override:\n  a: \"true\"\n"}, nil)
	_, rec := fullRun(t, root)
	lddtest.Equal(t, len(rec["executions"].([]any)) > 0, true, rec["executions"])
	lddtest.Equal(t, rec["no_testable_project"], nil)
	lddtest.Equal(t, rec["unknown_projects"], nil)
}

// PRESERVE (T278 option B): in a repository with no project with tests, an
// `--affected <base>` run writes no such field and is taken as before, with
// option B's note.
func TestAnAffectedRunWithNoTestsKeepsOptionB(t *testing.T) {
	t.Parallel()
	root := noTestsRepo(t, nil, nil)
	r := lddtest.JhonGit(t, root, "executions", "run", lddtest.DeliverChange, "--affected", "main", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, slices.Contains(lddtest.NotesOf(t, r.Stdout), noTestsSaid), false, r.Stdout)
	rec := lddtest.Object(t, support.Read(t, filepath.Join(root, lddtest.DeliverDir, "execution-record.json")))
	lddtest.Equal(t, rec["no_testable_project"], nil)
	lddtest.Commit(t, root, "record")
	c := lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, c.Code, 0, c.Out())
	lddtest.Equal(t, c.JSON["notes"], []any{"the last test run (`--affected` from the change's base) ran no test here: the change selects no project's tests, or leaves every selected project's tests to the PR's CI, so the PR's CI tests it"})
}

// The commit that closes a slice of a `delivery: change` after such a full
// run runs with the note (a delivery note, as option B's).
func TestASliceCommitAfterAFullRunWithNoTestsHasTheNote(t *testing.T) {
	t.Parallel()
	root := support.GitRepo(t, lddtest.Temp(t))
	support.Write(t, root, map[string]string{"openspec/config.yaml": "delivery: change\n", "openspec/changes/c1/tasks.md": lddtest.OpenSlice, "docs/index.md": "# Docs\n"})
	lddtest.Commit(t, root, "base")
	// The branch has a commit of its own: with none, the change's base is
	// HEAD itself, which no run of nothing is taken from.
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"docs/more.md": "# More\n"})
	lddtest.Commit(t, root, "the notes")
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": lddtest.ClosedSlice})
	r := lddtest.JhonGit(t, root, "executions", "run", "c1", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	// The note as the runtime reads it (noted: exit 0, nothing on stderr).
	c := lddtest.Noted(t, lddtest.SliceCommit(t, root), "the slice commit")
	lddtest.Match(t, c.Stderr, regexp.QuoteMeta(lddtest.DeliveryNote+"this commit closes Slice 1: a of c1, and "+noTestsNote+"."))
	lddtest.NoMatch(t, c.Stderr, `holds no execution|stops without it`)
}

// A workspace member with tests while the primary has none: the primary's
// own full run is taken, but its delivery waits on the member's, which has
// no run.
func TestAMemberWithTestsIsStillOwedItsRun(t *testing.T) {
	t.Parallel()
	dir := lddtest.Temp(t)
	app, lib := filepath.Join(dir, "app"), filepath.Join(dir, "lib")
	env := support.Env("XDG_STATE_HOME=" + filepath.Join(dir, "state"))
	support.Write(t, app, map[string]string{"ldd/config.yaml": "workspace:\n  lib: ../lib\n", "ldd/changes/c/tasks.md": lddtest.WsTasks, "docs/index.md": "# Docs\n"})
	support.Write(t, lib, map[string]string{"a/go.mod": "module example.com/a\n", "a/a.go": "package a\n",
		"ldd/config.yaml": "test_command_override:\n  a: \"true\"\n"})
	for _, p := range []string{app, lib} {
		support.GitRepo(t, p)
		lddtest.Commit(t, p, "base")
	}
	lddtest.Equal(t, support.Jhon(t, lib, env, "workspace", "join", app).Code, 0)
	support.Git(t, app, "checkout", "-q", "-b", "feat")
	support.Write(t, app, map[string]string{"docs/more.md": "# More\n"})
	lddtest.Commit(t, app, "the change")
	r := support.Jhon(t, app, env, "executions", "run", "c", "--json")
	lddtest.Equal(t, r.Code, 0, r.Out())
	rec := lddtest.Object(t, support.Read(t, filepath.Join(app, "ldd", "changes", "c", "execution-record.json")))
	lddtest.Equal(t, rec["no_testable_project"] != nil, true, rec)
	lddtest.Commit(t, app, "record")
	c := support.Jhon(t, app, env, "deliver", "check", "c", "--json", "--action", "merge")
	lddtest.Equal(t, c.Code, 1, c.Out())
	got := lddtest.Object(t, c.Stdout)
	lddtest.Equal(t, lddtest.AnyMatch(got["reasons"], `^workspace member lib is not ready`), true, got["reasons"])
	lddtest.Equal(t, lddtest.AnyMatch(got["reasons"], `the last test run`), false, got["reasons"])
}

// A1 of the second round (S11): the note's fix works when typed. In each
// kind of repository with no project with tests, what the delivery note
// says is applied as it says it (its backquoted lines, the command put in
// the place it names), and the next full run runs the tests: a Makefile
// repository with no project gets a root package.json whose script runs
// `make test`; an exempt package.json gets its test script; an exempt
// pyproject.toml gets its tests under tests/ and its override line.
func TestTheNotesFixRunsTheTestsWhenTyped(t *testing.T) {
	t.Parallel()
	const placeholder = "<the command that runs them>"
	quoted := regexp.MustCompile("`([^`]+)`")
	for name, c := range map[string]struct {
		base    map[string]string
		need    []string
		apply   func(t *testing.T, root string, lines []string)
		command string
	}{
		"no project (a Makefile)": {
			base: map[string]string{"Makefile": "test:\n\t@echo ran-the-tests\n"},
			need: []string{"npm", "make"},
			apply: func(t *testing.T, root string, lines []string) {
				// `{"private": true, "scripts": {"test": "<…>"}}`, then `npm test`.
				support.Write(t, root, map[string]string{"package.json": strings.ReplaceAll(lines[0], placeholder, "make test") + "\n"})
			},
			command: "npm test",
		},
		"an exempt package.json": {
			base: map[string]string{"package.json": `{"name": "x"}` + "\n"},
			need: []string{"npm"},
			apply: func(t *testing.T, root string, lines []string) {
				// `"scripts": {"test": "<…>"}`, added to package.json.
				support.Write(t, root, map[string]string{"package.json": `{"name": "x", ` + strings.ReplaceAll(lines[0], placeholder, "true") + "}\n"})
			},
			command: "npm test",
		},
		"an exempt pyproject.toml": {
			base: map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n"},
			apply: func(t *testing.T, root string, lines []string) {
				// Its tests under tests/, and `  .: "<…>"` under test_command_override.
				config := support.Read(t, filepath.Join(root, "openspec", "config.yaml"))
				support.Write(t, root, map[string]string{
					"tests/test_a.py":      "def test_a():\n    pass\n",
					"openspec/config.yaml": config + "test_command_override:\n" + strings.ReplaceAll(lines[len(lines)-1], placeholder, "true") + "\n",
				})
			},
			command: "true",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, n := range c.need {
				if _, err := exec.LookPath(n); err != nil {
					t.Skipf("%s is not installed: the fix runs it", n)
				}
			}
			root := noTestsRepo(t, c.base, nil)
			fullRun(t, root)
			d := lddtest.Check(t, root)
			lddtest.Equal(t, d.Code, 0, d.Out())
			note, _ := d.JSON["notes"].([]any)[0].(string)
			var lines []string
			for _, m := range quoted.FindAllStringSubmatch(note, -1) {
				if strings.Contains(m[1], placeholder) {
					lines = append(lines, m[1])
				}
			}
			if len(lines) == 0 {
				t.Fatalf("the note names no line to add: %s", note)
			}
			c.apply(t, root, lines)
			lddtest.Commit(t, root, "the note's fix")
			r := lddtest.JhonGit(t, root, "executions", "run", lddtest.DeliverChange, "--json")
			lddtest.Equal(t, r.Code, 0, r.Out())
			rec := lddtest.Object(t, support.Read(t, filepath.Join(root, lddtest.DeliverDir, "execution-record.json")))
			runs := lddtest.Executions(rec)
			lddtest.Equal(t, len(runs) > 0, true, rec)
			if len(runs) > 0 {
				lddtest.Equal(t, runs[0]["project"], ".")
				lddtest.Equal(t, runs[0]["command"], c.command)
				lddtest.Equal(t, runs[0]["status"], "pass")
			}
			lddtest.Equal(t, rec["no_testable_project"], nil)
		})
	}
}

// The third look's A1 (b): a base unread because of a link is refused with
// the link named and two ways out, each of which works when typed:
// declaring the tests as the note says (the next full run runs them), or
// replacing the link in the default branch (the next full run reads the
// base). A dotfiles link to a script, and a docs folder linked as tests.
func TestALinkInTheBaseHasTwoWaysOut(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files       map[string]string
		link, at    string
		replacement map[string]string
	}{
		"a dotfiles script":      {map[string]string{"scripts/backup.py": "print('x')\n"}, "../../scripts/backup.py", ".local/bin/backup.py", map[string]string{".local/bin/backup.py": "print('x')\n"}},
		"a docs folder as tests": {map[string]string{"examples/x.md": "# x\n", "docs/guide/a.md": "# a\n"}, "../../examples", "docs/guide/tests", map[string]string{"docs/guide/tests/x.md": "# x\n"}},
	} {
		for _, way := range []string{"declare the tests", "replace the link"} {
			t.Run(name+", "+way, func(t *testing.T) {
				t.Parallel()
				if _, err := exec.LookPath("npm"); err != nil && way == "declare the tests" {
					t.Skip("npm is not installed: the fix runs it")
				}
				root := support.GitRepo(t, lddtest.Temp(t))
				files := map[string]string{lddtest.DeliverDir + "/tasks.md": "- [x] done\n", "openspec/config.yaml": "schema: spec-driven\n"}
				maps.Copy(files, c.files)
				support.Write(t, root, files)
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, c.at)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(c.link, filepath.Join(root, c.at)); err != nil {
					t.Fatal(err)
				}
				lddtest.Commit(t, root, "base")
				support.Git(t, root, "checkout", "-q", "-b", "feat")
				support.Write(t, root, map[string]string{"docs/more.md": "# More\n"})
				lddtest.Commit(t, root, "the change")
				_, rec := fullRun(t, root)
				nt, _ := rec["no_testable_project"].(map[string]any)
				lddtest.Equal(t, nt["base_link"], c.at, rec)
				d := lddtest.Check(t, root, "--action", "merge")
				lddtest.Equal(t, d.Code, 1, d.Out())
				var reason string
				for _, r := range d.JSON["reasons"].([]any) {
					if s := r.(string); strings.HasPrefix(s, "the last test run") {
						reason = s
					}
				}
				lddtest.Match(t, reason, `holds the link `+regexp.QuoteMeta(c.at)+`, which Jhon never follows`)
				lddtest.Match(t, reason, `; or replace the link in the default branch with the file or folder it names`)
				lddtest.NoMatch(t, reason, `run .* again|not read again`)

				if way == "declare the tests" {
					line := regexp.MustCompile("`(\\{[^`]+)`").FindStringSubmatch(reason)
					if line == nil {
						t.Fatalf("no line to add: %s", reason)
					}
					support.Write(t, root, map[string]string{"package.json": strings.ReplaceAll(line[1], "<the command that runs them>", "true") + "\n"})
					lddtest.Commit(t, root, "the tests declared")
					_, rec = fullRun(t, root)
					runs := lddtest.Executions(rec)
					lddtest.Equal(t, len(runs) > 0 && runs[0]["command"] == "npm test" && runs[0]["status"] == "pass", true, rec)
				} else {
					support.Git(t, root, "checkout", "-q", "main")
					support.Git(t, root, "rm", "-q", c.at)
					support.Write(t, root, c.replacement)
					lddtest.Commit(t, root, "the link replaced")
					support.Git(t, root, "checkout", "-q", "feat")
					support.Git(t, root, "merge", "-q", "--no-edit", "main")
					_, rec = fullRun(t, root)
					nt, _ = rec["no_testable_project"].(map[string]any)
					lddtest.Equal(t, nt["base"], strings.TrimSpace(support.Git(t, root, "merge-base", "HEAD", "main")), rec)
					taken(t, root, noTestsNote)
				}
				d = lddtest.Check(t, root, "--action", "merge")
				lddtest.Equal(t, lddtest.AnyMatch(d.JSON["reasons"], `^the last test run`), false, d.JSON["reasons"])
			})
		}
	}
}

// A sparse checkout hides committed files, so what it shows
// is no evidence that the commit has no project with tests. The full run
// decides from HEAD's committed inventory there: the same commit gives the
// same answer in a sparse checkout and a full one, and a committed tree it
// cannot read is never taken as one with no tests.
func TestASparseCheckoutDecidesFromTheCommittedInventory(t *testing.T) {
	t.Parallel()
	withTests := map[string]string{"a/go.mod": "module example.com/a\n", "a/a.go": "package a\n",
		"openspec/config.yaml": "schema: spec-driven\ntest_command_override:\n  a: \"true\"\nlint_command_override:\n  a: \"true\"\nformat_command_override:\n  a: \"true\"\n"}
	clone := func(t *testing.T, src string, sparse bool) string {
		t.Helper()
		dir := filepath.Join(lddtest.Temp(t), "clone")
		args := []string{"clone", "-q", "-b", "feat"}
		if sparse {
			args = append(args, "--sparse")
		}
		support.Git(t, filepath.Dir(dir), append(args, src, dir)...)
		support.Git(t, dir, "remote", "set-head", "origin", "main")
		if sparse {
			support.Git(t, dir, "sparse-checkout", "add", "docs", "openspec")
		}
		return dir
	}
	t.Run("no project with tests", func(t *testing.T) {
		t.Parallel()
		src := noTestsRepo(t, nil, nil)
		for _, sparse := range []bool{false, true} {
			root := clone(t, src, sparse)
			_, rec := fullRun(t, root)
			lddtest.Equal(t, rec["no_testable_project"] != nil, true, sparse, rec)
			c := lddtest.Check(t, root)
			lddtest.Equal(t, c.Code, 0, sparse, c.Out())
			lddtest.Equal(t, c.JSON["notes"], []any{noTestsNote}, sparse)
		}
	})
	t.Run("a project with tests the sparse checkout hides", func(t *testing.T) {
		t.Parallel()
		src := noTestsRepo(t, nil, withTests)
		full := clone(t, src, false)
		_, rec := fullRun(t, full)
		lddtest.Equal(t, rec["no_testable_project"], nil)
		lddtest.Equal(t, len(rec["executions"].([]any)) > 0, true, rec["executions"])
		// The full checkout ran a: delivery's other reasons (its risk) stay, but
		// never the run of nothing nor its note.
		c := lddtest.Check(t, full, "--action", "merge")
		lddtest.Equal(t, slices.Contains(c.JSON["reasons"].([]any), any(fullRunRefusal)), false, c.JSON["reasons"])
		lddtest.Equal(t, lddtest.AnyMatch(c.JSON["notes"], "found no project with tests"), false, c.JSON["notes"])

		sparse := clone(t, src, true)
		lddtest.Equal(t, lddtest.Exists(filepath.Join(sparse, "a", "go.mod")), false, "the sparse checkout hides a/")
		r, rec := fullRun(t, sparse)
		lddtest.Equal(t, rec["no_testable_project"], nil, rec)
		lddtest.Equal(t, slices.ContainsFunc(lddtest.NotesOf(t, r.Stdout), regexp.MustCompile(`^this checkout is sparse, and HEAD's committed tree has a with tests, a code check, or tests with no certain command, which the checkout hides`).MatchString), true, r.Stdout)
		refusedNoTests(t, sparse, fullRunRefusal)
	})
	t.Run("a committed tree it cannot read", func(t *testing.T) {
		t.Parallel()
		src := noTestsRepo(t, nil, nil)
		if err := os.MkdirAll(filepath.Join(src, "pkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../docs/index.md", filepath.Join(src, "pkg", "package.json")); err != nil {
			t.Fatal(err)
		}
		lddtest.Commit(t, src, "a link discovery reads")
		sparse := clone(t, src, true)
		r, rec := fullRun(t, sparse)
		lddtest.Equal(t, rec["no_testable_project"], nil, rec)
		lddtest.Equal(t, slices.ContainsFunc(lddtest.NotesOf(t, r.Stdout), regexp.MustCompile(`^this checkout is sparse, and HEAD's committed tree was not read \(`).MatchString), true, r.Stdout)
		refusedNoTests(t, sparse, fullRunRefusal)
	})
}
