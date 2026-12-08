// T331 (S5, S9, L273 F6): one reading of a workspace member's RED before
// GREEN. A workspace whose primary holds no code of the change and whose
// member holds all of it records a failing then a passing run of the member
// on the primary's record (`jhon executions run c --repo lib`): `jhon status
// c --json` in the primary reports tests.red_before_green, and `jhon deliver
// check c --action merge` in the member agrees with it.

package workspace

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// memberOnlyFixture is lddtest.WorkspaceFixture's primary app (change c) and a
// member lib with no LDD layout of its own, as a workspace's member often
// is: its test command is the one its Go module infers, and its branch,
// named after the primary's change, names no change of its own.
func memberOnlyFixture(t *testing.T) lddtest.WsFixture {
	t.Helper()
	f, _ := membersFixture(t, "lib")
	return f
}

// membersFixture is memberOnlyFixture with the members names, each such a
// Go module at ../<name>, joined; f.lib is the first, and paths each one's.
func membersFixture(t *testing.T, names ...string) (f lddtest.WsFixture, paths map[string]string) {
	t.Helper()
	dir := lddtest.Temp(t)
	f = lddtest.WsFixture{App: filepath.Join(dir, "app"), Env: support.Env("XDG_STATE_HOME=" + filepath.Join(dir, "state"))}
	paths = map[string]string{}
	listed := ""
	for _, n := range names {
		paths[n] = filepath.Join(dir, n)
		listed += "  " + n + ": ../" + n + "\n"
	}
	f.Lib = paths[names[0]]
	for _, p := range append([]string{f.App}, slices.Sorted(maps.Values(paths))...) {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		support.GitRepo(t, p)
	}
	support.Write(t, f.App, map[string]string{
		"p/go.mod": "module example.com/p\n", "p/p.go": "package p\n",
		"ldd/config.yaml":        "test_command_override:\n  p: \"true\"\nworkspace:\n" + listed,
		"ldd/changes/c/tasks.md": lddtest.WsTasks,
	})
	lddtest.Commit(t, f.App, "app")
	for _, n := range names {
		support.Write(t, paths[n], map[string]string{"a/go.mod": "module example.com/a\n\ngo 1.21\n", "a/a.go": "package a\n\nconst V = 1\n"})
		lddtest.Commit(t, paths[n], n)
		r := support.Jhon(t, paths[n], f.Env, "workspace", "join", f.App)
		lddtest.Equal(t, r.Code, 0, r.Out())
	}
	return f, paths
}

// The member's new test, which fails while V is 1, and its fix.
const (
	memberTest = "package a\n\nimport \"testing\"\n\nfunc TestV(t *testing.T) {\n\tif V != 2 {\n\t\tt.Fatal(V)\n\t}\n}\n"
	memberFix  = "package a\n\nconst V = 2\n"
)

func TestMemberMergeCheckReadsTheMembersRedBeforeGreenAsStatusDoes(t *testing.T) {
	t.Parallel()
	f := memberOnlyFixture(t)
	// The member's branch, named after the primary's change, holds all of
	// the change's code; the primary holds none of it.
	support.Git(t, f.Lib, "checkout", "-q", "-b", "c")

	// RED: the member's new test fails on the code before the fix.
	support.Write(t, f.Lib, map[string]string{"a/a_test.go": memberTest})
	r := f.Run(t, f.App, "executions", "run", "c", "--repo", "lib")
	lddtest.Equal(t, r.Code, 1, "the member's RED", r.Out())
	// GREEN: the fix, committed, passes on the member's committed tree.
	support.Write(t, f.Lib, map[string]string{"a/a.go": memberFix})
	lddtest.Commit(t, f.Lib, "fix")
	r = f.Run(t, f.App, "executions", "run", "c", "--repo", "lib")
	lddtest.Equal(t, r.Code, 0, "the member's GREEN", r.Out())

	s := statusOf(t, f, f.App)
	tests, _ := s["tests"].(map[string]any)
	if tests == nil {
		t.Fatalf("status reports no tests: %v", s)
	}
	lddtest.Equal(t, tests["red_before_green"], true, "status in the primary")
	lddtest.Equal(t, tests["scope"], "repos.lib", "status names the member's run")

	r = f.Run(t, f.Lib, "deliver", "check", "c", "--action", "merge", "--json")
	c := lddtest.Object(t, r.Stdout)
	reasons, _ := json.Marshal(c["reasons"])
	lddtest.NoMatch(t, string(reasons), "RED before GREEN", "the member's merge check agrees with status")
	lddtest.Equal(t, c["tested_tree"], headTree(t, f.Lib), "the tested tree is HEAD's")
	lddtest.Equal(t, c["ready"], true, "the member's merge check", string(reasons))
	lddtest.Equal(t, r.Code, 0, r.Out())

	// The text form says the same.
	r = f.Run(t, f.Lib, "deliver", "check", "c", "--action", "merge")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^merge  ready$`)
}

// PRESERVE (T331): outside a workspace the merge check reads the change's
// own record as before: its RED then GREEN clears it, its GREEN alone does
// not.
func TestMergeCheckOfARepositoryOutsideAWorkspaceReadsItsOwnRecord(t *testing.T) {
	t.Parallel()
	branch := func(t *testing.T) string {
		t.Helper()
		root := lddtest.Workspace(t, "a", "grep -q good one.go", "b", "true", "c", "true", "d", "true")
		support.GitRepo(t, root)
		support.Git(t, root, "checkout", "-q", "-B", "main")
		lddtest.GitCommit(t, root, "base")
		support.Git(t, root, "checkout", "-q", "-b", "c1")
		return root
	}

	root := branch(t)
	support.Write(t, root, map[string]string{"a/one.go": "package a // bad\n", "a/one_test.go": "package a\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, 1, "the RED")
	support.Write(t, root, map[string]string{"a/one.go": "package a // good\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, 0, "the GREEN")
	lddtest.GitCommit(t, root, "c1")
	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 0, "RED then GREEN on its own record: "+r.Stdout)
	lddtest.Match(t, r.Stdout, `(?m)^merge  ready$`)

	green := branch(t)
	support.Write(t, green, map[string]string{"a/one.go": "package a // good\n", "a/one_test.go": "package a\n"})
	lddtest.Equal(t, lddtest.JhonGit(t, green, "executions", "run", "c1").Code, 0, "a GREEN with no RED")
	lddtest.GitCommit(t, green, "c1")
	r = lddtest.JhonGit(t, green, "deliver", "check", "c1", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "GREEN alone: "+r.Stdout)
	lddtest.Match(t, r.Stdout, regexp.QuoteMeta("this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always)"), "the reason")
	if strings.Contains(r.Stdout, "merge  ready") {
		t.Errorf("GREEN alone is not ready: %s", r.Stdout)
	}
}

// siblingsFixture is membersFixture's lib and lib2, each on branch c: lib2
// records its RED then its GREEN on the primary's record; lib commits its
// test and its fix together and records one passing run, no RED.
func siblingsFixture(t *testing.T) (f lddtest.WsFixture, lib2 string) {
	t.Helper()
	f, paths := membersFixture(t, "lib", "lib2")
	lib2 = paths["lib2"]
	for _, p := range []string{f.Lib, lib2} {
		support.Git(t, p, "checkout", "-q", "-b", "c")
	}
	support.Write(t, lib2, map[string]string{"a/a_test.go": memberTest})
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", "lib2").Code, 1, "lib2's RED")
	support.Write(t, lib2, map[string]string{"a/a.go": memberFix})
	lddtest.Commit(t, lib2, "fix")
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", "lib2").Code, 0, "lib2's GREEN")
	support.Write(t, f.Lib, map[string]string{"a/a_test.go": memberTest, "a/a.go": memberFix})
	lddtest.Commit(t, f.Lib, "test and fix")
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", "lib").Code, 0, "lib's GREEN alone")
	return f, lib2
}

// T331 (L285 W, L286, the owner's "Por miembro"): each member needs its own
// RED and then GREEN on the primary's record; a sibling's clears no one.
func TestMemberWithGreenOnlyIsNotClearedBySiblingsRedGreen(t *testing.T) {
	t.Parallel()
	f, lib2 := siblingsFixture(t)

	r := f.Run(t, f.Lib, "deliver", "check", "c", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "lib, GREEN alone", r.Out())
	lddtest.Match(t, r.Stdout, `the primary's change c, which the member's branch names, has no RED before GREEN on record`, "lib's reason")
	lddtest.NoMatch(t, r.Stdout, `(?m)^merge  ready$`)

	r = f.Run(t, lib2, "deliver", "check", "c", "--action", "merge")
	lddtest.Equal(t, r.Code, 0, "lib2, its own RED then GREEN", r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^merge  ready$`)
}

// T331 (L286): status reads the change's RED before GREEN per member: one
// member's does not stand for another member with GREEN alone on record;
// once that member records its own, it does.
func TestStatusReadsAWorkspaceChangesRedBeforeGreenPerMember(t *testing.T) {
	t.Parallel()
	f, _ := siblingsFixture(t)
	redGreen := func() any {
		t.Helper()
		tests, _ := statusOf(t, f, f.App)["tests"].(map[string]any)
		if tests == nil {
			return nil
		}
		return tests["red_before_green"]
	}
	lddtest.Equal(t, redGreen() == true, false, "lib has GREEN alone")

	// lib's own RED, then its GREEN on the committed tree.
	support.Write(t, f.Lib, map[string]string{"a/a.go": "package a\n\nconst V = 1\n"})
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", "lib").Code, 1, "lib's RED")
	support.Write(t, f.Lib, map[string]string{"a/a.go": memberFix})
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", "lib").Code, 0, "lib's GREEN")
	lddtest.Equal(t, redGreen(), true, "each member has its own")
}

// T331 (L286), T337 (L326 B2): `jhon archive` reads the change's RED
// before GREEN per member, as status does, but refuses only where no RED
// before GREEN is on record at all: a sibling's archives the change, with a
// note naming the member that lacks its own and its run.
func TestArchiveReadsAWorkspaceChangesRedBeforeGreenPerMember(t *testing.T) {
	t.Parallel()
	f, _ := siblingsFixture(t)
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", libFact))
	// The note names no run: an archived change records none (L327).
	lddtest.NoMatch(t, r.Stdout, "jhon executions run", "the archive's output names a run")

	g, _ := siblingsFixture(t)
	support.Write(t, g.Lib, map[string]string{"a/a.go": "package a\n\nconst V = 1\n"})
	lddtest.Equal(t, g.Run(t, g.App, "executions", "run", "c", "--repo", "lib").Code, 1, "lib's RED")
	support.Write(t, g.Lib, map[string]string{"a/a.go": memberFix})
	lddtest.Equal(t, g.Run(t, g.App, "executions", "run", "c", "--repo", "lib").Code, 0, "lib's GREEN")
	r = g.Run(t, g.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 0, "each member has its own", r.Out())
	lddtest.NoMatch(t, r.Stdout, "delivery note", "each member has its own: no note")
}

// libHint is what T331 says of member lib, which alters behaviour and has
// GREEN alone: the refusal's and the status note's words, and the archive
// note's (T337).
const libHint = "member lib alters behaviour and has no RED before GREEN of its own: run `jhon executions run c --repo lib` while its new test fails (RED), then again once it passes (GREEN)"

// libFact is what the archive's note says of member lib, which altered
// behaviour and had GREEN alone when the change was archived (T337, L327).
const libFact = "member lib altered behaviour and had no RED before GREEN of its own"

// archiveNote is the note `jhon archive` prints when it archives change
// with a RED before GREEN on record that `jhon status` does not count
// (T337, L326 B2, L327): facts is what was missing then; no run is named,
// since an archived change records none.
func archiveNote(change, facts string) string {
	return "delivery note (not a refusal; the call ran): " + change + " is archived, though `tests.red_before_green` in `jhon status " + change + " --json` was not true: " + facts +
		". Nothing more can be recorded for an archived change: this note is what `jhon audit` counts."
}

// archivedWithNote is r, `jhon archive c 2026-11-18` in f's primary: it
// exited 0, moved the change, and printed note as a line of its own.
func archivedWithNote(t *testing.T, f lddtest.WsFixture, r support.Result, note string) {
	t.Helper()
	lddtest.Equal(t, r.Code, 0, "archive", r.Out())
	lddtest.Equal(t, r.Stderr, "", "archive's stderr")
	lddtest.Match(t, r.Stdout, "(?m)^"+regexp.QuoteMeta(note)+"$", "the note")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(f.App, "ldd/changes/c")), false, "the source is gone")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(f.App, "ldd/changes/archive/2026-11-18-c/tasks.md")), true, "archived")
}

// T337 (L326 B2), kept: with no RED before GREEN anywhere on the record
// (lib's GREEN alone), archive refuses as it did before T331, with today's
// words, and moves nothing.
func TestArchiveStillRefusesWithNoRedBeforeGreenAnywhere(t *testing.T) {
	t.Parallel()
	f := memberOnlyFixture(t)
	greenMember(t, f, f.Lib, "lib")
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, r.Stderr, memberRefusal("c", "ldd", libHint))
	lddtest.Equal(t, lddtest.Exists(filepath.Join(f.App, "ldd/changes/c/tasks.md")), true, "nothing was moved")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(f.App, "ldd/changes/archive")), false, "no archive")
}

// T337 (L326 B3, PRESERVE): `jhon status` keeps T331's per-member reading
// where archive now notes: lib's GREEN alone beside lib2's RED then GREEN
// is no RED before GREEN, next stays at apply, and the note names lib.
func TestStatusKeepsItsPerMemberReadingWhereArchiveNotes(t *testing.T) {
	t.Parallel()
	f, _ := siblingsFixture(t)
	support.Write(t, f.App, map[string]string{"ldd/changes/c/tasks.md": strings.ReplaceAll(lddtest.WsTasks, "- [ ]", "- [x]")})
	lddtest.Commit(t, f.App, "tasks done")
	s := statusOf(t, f, f.App)
	tests, _ := s["tests"].(map[string]any)
	lddtest.Equal(t, tests == nil || tests["red_before_green"] != true, true, "tests.red_before_green", tests)
	lddtest.Equal(t, s["next"], "apply", "next")
	notes, _ := json.Marshal(s["notes"])
	lddtest.Match(t, string(notes), regexp.QuoteMeta(`"no RED before GREEN on record for c: `+libHint+`"`), "the status note")
}

// redGreenMember records member name's RED then GREEN from the primary: its
// new test fails, then its fix, committed with the test, passes.
func redGreenMember(t *testing.T, f lddtest.WsFixture, dir, name string) {
	t.Helper()
	support.Git(t, dir, "checkout", "-q", "-b", "c")
	support.Write(t, dir, map[string]string{"a/a_test.go": memberTest})
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", name).Code, 1, name+"'s RED")
	support.Write(t, dir, map[string]string{"a/a.go": memberFix})
	lddtest.Commit(t, dir, "fix")
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", name).Code, 0, name+"'s GREEN")
}

// greenMember records member name's one passing run on branch c, its test
// and its fix committed together: GREEN alone.
func greenMember(t *testing.T, f lddtest.WsFixture, dir, name string) {
	t.Helper()
	support.Git(t, dir, "checkout", "-q", "-b", "c")
	support.Write(t, dir, map[string]string{"a/a_test.go": memberTest, "a/a.go": memberFix})
	lddtest.Commit(t, dir, "test and fix")
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", name).Code, 0, name+"'s GREEN alone")
}

// docsMember records member name's one passing run on branch c, whose diff
// is a README.md alone: it alters no behaviour.
func docsMember(t *testing.T, f lddtest.WsFixture, dir, name string) {
	t.Helper()
	support.Git(t, dir, "checkout", "-q", "-b", "c")
	support.Write(t, dir, map[string]string{"README.md": "# " + name + "\n"})
	lddtest.Commit(t, dir, "docs")
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c", "--repo", name).Code, 0, name+"'s run")
}

// primaryRedGreen is tests.red_before_green in the primary's status of c.
func primaryRedGreen(t *testing.T, f lddtest.WsFixture) any {
	t.Helper()
	tests, _ := statusOf(t, f, f.App)["tests"].(map[string]any)
	if tests == nil {
		return nil
	}
	return tests["red_before_green"]
}

// T331 (L288 B1): a member whose diff alters no behaviour owes no RED, as
// its merge check says, and holds nothing for the change as a whole.
func TestDocsOnlyMemberRunDoesNotHoldTheArchive(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	redGreenMember(t, f, paths["lib"], "lib")
	docsMember(t, f, paths["lib2"], "lib2")

	r := f.Run(t, paths["lib2"], "deliver", "check", "c", "--action", "merge")
	lddtest.Equal(t, r.Code, 0, "lib2's merge check", r.Out())
	lddtest.Equal(t, primaryRedGreen(t, f), true, "status")
	r = f.Run(t, f.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 0, "archive", r.Out())
}

// T331 (L288 B1), the counterpart: a docs-only member proves nothing, so it
// opens nothing: with lib's GREEN alone, or with only docs-only members'
// runs and none of the primary's, the change has no RED before GREEN.
func TestDocsOnlyMemberRunDoesNotOpenTheGate(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	greenMember(t, f, paths["lib"], "lib")
	docsMember(t, f, paths["lib2"], "lib2")
	lddtest.Equal(t, primaryRedGreen(t, f) == true, false, "status with lib's GREEN alone")
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 1, "archive with lib's GREEN alone", r.Out())
	r = f.Run(t, f.Lib, "deliver", "check", "c", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "lib's merge check", r.Out())

	// Only docs-only members ran, the primary did not: as on HEAD, refused.
	g, gpaths := membersFixture(t, "lib", "lib2")
	docsMember(t, g, gpaths["lib"], "lib")
	docsMember(t, g, gpaths["lib2"], "lib2")
	lddtest.Equal(t, primaryRedGreen(t, g) == true, false, "status with docs-only members alone")
	r = g.Run(t, g.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 1, "archive with docs-only members alone", r.Out())
	lddtest.Equal(t, r.Stderr, lddtest.Refusal("c", "ldd"))
}

// T331 (L288 B1): an entry of the record that names no declared member (one
// the workspace no longer lists) holds nothing.
func TestStaleEntryOfAnUndeclaredMemberHoldsNothing(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "old")
	redGreenMember(t, f, paths["lib"], "lib")
	greenMember(t, f, paths["old"], "old")
	// The workspace no longer lists old; its entry stays in the record.
	support.Write(t, f.App, map[string]string{"ldd/config.yaml": "test_command_override:\n  p: \"true\"\nworkspace:\n  lib: ../lib\n"})
	lddtest.Commit(t, f.App, "old leaves")
	lddtest.Equal(t, primaryRedGreen(t, f), true, "status")
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 0, "archive", r.Out())
}

// T331 (L288 S1, S11): when a member is what lacks its RED before GREEN,
// the archive refusal and the status note name it and its own run.
func TestMissingMemberRedGreenNamesTheMembersRun(t *testing.T) {
	t.Parallel()
	f, _ := siblingsFixture(t)
	support.Write(t, f.App, map[string]string{"ldd/changes/c/tasks.md": strings.ReplaceAll(lddtest.WsTasks, "- [ ]", "- [x]")})
	lddtest.Commit(t, f.App, "tasks done")
	hint := "member lib alters behaviour and has no RED before GREEN of its own: run `jhon executions run c --repo lib` while its new test fails (RED), then again once it passes (GREEN)"

	notes, _ := json.Marshal(statusOf(t, f, f.App)["notes"])
	lddtest.Match(t, string(notes), regexp.QuoteMeta(`"no RED before GREEN on record for c: `+hint+`"`), "the status note")

	// T337: lib2's RED then GREEN is on record: archive notes, with the same words.
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", libFact))
}

// memberRefusal is `jhon archive`'s refusal of change, its record under
// dir/, when a workspace member lacks its own RED before GREEN: hint names
// the member and its run.
func memberRefusal(change, dir, hint string) string {
	return "archive refused: " + change + " has no RED before GREEN on record (`tests.red_before_green` in `jhon status " + change + " --json` is not true); nothing was moved. " +
		"Record it: " + hint + "; then archive again. " +
		"Only a change that alters no behaviour archives without it, while a file outside " + dir + "/ differs from the default branch (before its merge): " +
		"the standard and the verified route both keep the RED and GREEN runs of a change that alters behaviour (contracts/ldd.md, \"The record\").\n"
}

// T331: a member whose change cannot be read owes its own RED before GREEN
// (the safe side), and the words say it could not be read, not that it
// alters behaviour, still naming its run.
func TestUnreadMemberOwesItsRedGreenAndIsNamedAsUnread(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	redGreenMember(t, f, paths["lib2"], "lib2")
	// lib, which the change's slice names, is no longer where the workspace lists it.
	if err := os.Rename(paths["lib"], paths["lib"]+"-moved"); err != nil {
		t.Fatal(err)
	}
	// `jhon executions run c --repo lib` answers as on HEAD.
	r := f.Run(t, f.App, "executions", "run", "c", "--repo", "lib")
	lddtest.Equal(t, r.Code, 2, r.Out())
	lddtest.Equal(t, r.Stderr, "jhon executions: workspace member lib ("+paths["lib"]+") has not joined: the owner runs `jhon workspace join "+f.App+"` in it\n", "the run's own answer")
	// The join would not bring the folder back: the words say what does.
	hint := "workspace member lib is listed at " + paths["lib"] + ", and nothing is there: move its folder back to that path, or write the path where it is now as lib's under `workspace:` in ldd/config.yaml; then its change can be read, and until then it owes a RED before GREEN of its own"
	lddtest.Equal(t, primaryRedGreen(t, f) == true, false, "status")
	statusNoteSays(t, f, hint)
	r = f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", "workspace member lib was listed at "+paths["lib"]+", and nothing was there, so its change could not be read"))
}

// T331 (L290 F2): what a member owes for change c is read from its branch
// of c, not from another change's branch it has checked out since.
func TestMemberOnAnotherChangesBranchIsReadForThisChange(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	docsMember(t, f, paths["lib"], "lib")
	redGreenMember(t, f, paths["lib2"], "lib2")
	// lib goes on to change d, with code, from its default branch.
	support.Git(t, paths["lib"], "checkout", "-q", "main")
	support.Git(t, paths["lib"], "checkout", "-q", "-b", "d")
	support.Write(t, paths["lib"], map[string]string{"a/a.go": "package a\n\nconst V = 3\n"})
	lddtest.Commit(t, paths["lib"], "d's code")

	lddtest.Equal(t, primaryRedGreen(t, f), true, "status")
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	lddtest.Equal(t, r.Code, 0, "archive", r.Out())
}

// T331 (L290 F2), the counterpart: lib's branch of c alters behaviour with
// GREEN alone; lib then checks out another branch, d, with nothing on it:
// c's archive still names lib, and lib's own merge check of c holds.
func TestMemberOnAnotherBranchStillOwesForItsChangesBranch(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	greenMember(t, f, paths["lib"], "lib")
	redGreenMember(t, f, paths["lib2"], "lib2")
	r := f.Run(t, paths["lib"], "deliver", "check", "c", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "lib's merge check on c", r.Out())
	support.Git(t, paths["lib"], "checkout", "-q", "main")
	support.Git(t, paths["lib"], "checkout", "-q", "-b", "d")

	lddtest.Equal(t, primaryRedGreen(t, f) == true, false, "status")
	r = f.Run(t, paths["lib"], "deliver", "check", "c", "--action", "merge")
	lddtest.Equal(t, r.Code, 1, "lib's merge check of c from d", r.Out())
	r = f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", libFact))
}

// T331 (L290 F3 ii): a member whose change's base cannot be named (a
// shallow clone that holds no commit its branch shares with the default
// branch) is named with the fetch that brings the base, not with a run.
func TestShallowMemberIsNamedWithTheFetchThatBringsItsBase(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	redGreenMember(t, f, paths["lib2"], "lib2")
	lib := paths["lib"]
	// lib's history: branch c with code off main, and main moved on.
	support.Git(t, lib, "checkout", "-q", "-b", "c")
	support.Write(t, lib, map[string]string{"a/a.go": memberFix, "a/a_test.go": memberTest})
	lddtest.Commit(t, lib, "c")
	support.Git(t, lib, "checkout", "-q", "main")
	support.Write(t, lib, map[string]string{"README.md": "# lib\n"})
	lddtest.Commit(t, lib, "main moves")
	// lib becomes a shallow clone of that history, on c, at the same path
	// (its workspace pointer stays).
	if err := os.Rename(lib, lib+"-src"); err != nil {
		t.Fatal(err)
	}
	support.Git(t, filepath.Dir(lib), "clone", "-q", "--depth", "1", "--no-single-branch", "file://"+lib+"-src", "lib")
	support.Git(t, lib, "checkout", "-q", "c")

	hint := "member lib owes a RED before GREEN of its own, and its change could not be read in " + lib + ": the change's base cannot be named: the repository is shallow, and git sees no commit HEAD and origin/HEAD share, so the change would read as empty: run `git fetch --unshallow origin`, then check again"
	statusNoteSays(t, f, hint)
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", "member lib's change could not be read in "+lib+": the change's base cannot be named: the repository is shallow"))
}

// T331 (L290): outside a workspace a record's repos.<name> entry, left by
// a workspace the repository no longer has, counts for nothing: its own
// GREEN alone is no RED before GREEN (HEAD counted the entry's).
func TestStaleMemberEntryOutsideAWorkspaceCountsForNothing(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "x")
	redGreenMember(t, f, paths["x"], "x")
	support.Write(t, f.App, map[string]string{"ldd/config.yaml": "test_command_override:\n  p: \"true\"\n"})
	lddtest.Commit(t, f.App, "no workspace")
	lddtest.Equal(t, f.Run(t, f.App, "executions", "run", "c").Code, 0, "the primary's GREEN alone")

	lddtest.Equal(t, primaryRedGreen(t, f) == true, false, "status")
	statusNoteSays(t, f, primaryHint+". "+staleSentence)
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", "c had no RED before GREEN of its own; "+staleFact))
}

// staleFact is what the archive's note says of the entry repos.x of a
// member the workspace did not list (T337, L327).
const staleFact = "the record held the runs of x (repos.x), which no workspace here lists"

// statusNoteSays is that, with every task of c checked, `jhon status c`'s
// note names hint, T331's words for what c lacks, still live there.
func statusNoteSays(t *testing.T, f lddtest.WsFixture, hint string) {
	t.Helper()
	support.Write(t, f.App, map[string]string{"ldd/changes/c/tasks.md": strings.ReplaceAll(lddtest.WsTasks, "- [ ]", "- [x]")})
	lddtest.Commit(t, f.App, "tasks done")
	notes, _ := json.Marshal(statusOf(t, f, f.App)["notes"])
	want, _ := json.Marshal("no RED before GREEN on record for c: " + hint)
	lddtest.Match(t, string(notes), regexp.QuoteMeta(string(want)), "the status note")
}

// primaryHint is T331's run of the primary's own RED before GREEN for c
// (RedGreenHint), and staleSentence what it adds for the entry repos.x of a
// member the workspace does not list: the status note's words.
const (
	primaryHint   = "run `jhon executions run c --affected <base>` while its new test fails (RED), a unit's run (`--affected`) between, and `--affected <base>` again once it passes (GREEN), where <base> is the commit the slice started from (with none, a full `jhon executions run c`)"
	staleSentence = "The record also holds the runs of x (repos.x), which no workspace here lists now: once ldd/config.yaml lists x under `workspace:` again, its own runs count."
)

// T331 (L293): a stale entry is named in a workspace too, beside the
// member that lacks its own RED before GREEN.
func TestStaleEntryInAWorkspaceIsNamedWhenTheChangeHasNone(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "x")
	greenMember(t, f, paths["lib"], "lib")
	redGreenMember(t, f, paths["x"], "x")
	support.Write(t, f.App, map[string]string{"ldd/config.yaml": "test_command_override:\n  p: \"true\"\nworkspace:\n  lib: ../lib\n"})
	lddtest.Commit(t, f.App, "x leaves")
	statusNoteSays(t, f, libHint+". "+staleSentence)
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", libFact+"; "+staleFact))
}

// T331 (L293): a member whose folder is there and that has not joined
// keeps the join sentence; it alters behaviour, so its run follows the
// join.
func TestUnjoinedMemberWithItsFolderKeepsTheJoinSentence(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	greenMember(t, f, paths["lib"], "lib")
	redGreenMember(t, f, paths["lib2"], "lib2")
	lddtest.Equal(t, f.Run(t, paths["lib"], "workspace", "leave").Code, 0, "lib leaves")
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", "workspace member lib ("+paths["lib"]+") had not joined; it altered behaviour and had no RED before GREEN of its own"))
}

// T331 (L293, pin): a tag named like the change's branch does not steer
// the reading: lib's branch c is read by refs/heads/c, its code with GREEN
// alone, though a tag c points at main.
func TestTagNamedLikeTheChangesBranchDoesNotSteerTheReading(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	greenMember(t, f, paths["lib"], "lib")
	redGreenMember(t, f, paths["lib2"], "lib2")
	support.Git(t, paths["lib"], "checkout", "-q", "main")
	support.Git(t, paths["lib"], "tag", "c", "main")
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", libFact))
}

// T331 (L293, pin): reading a member's branch of the change never runs the
// member's diff programs (diff.external, a textconv, a diff driver).
func TestMembersDiffProgramsNeverRun(t *testing.T) {
	t.Parallel()
	f, paths := membersFixture(t, "lib", "lib2")
	lib := paths["lib"]
	greenMember(t, f, lib, "lib")
	redGreenMember(t, f, paths["lib2"], "lib2")
	dir := lddtest.Temp(t)
	marker := filepath.Join(dir, "ran")
	script := filepath.Join(dir, "diff.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+marker+"'\ncat \"$1\" 2>/dev/null\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, lib, map[string]string{".gitattributes": "*.go diff=x\n"})
	lddtest.Commit(t, lib, "attributes")
	for _, kv := range [][2]string{{"diff.external", script}, {"diff.x.textconv", script}, {"diff.x.command", script}} {
		support.Git(t, lib, "config", kv[0], kv[1])
	}
	support.Git(t, lib, "checkout", "-q", "main")
	r := f.Run(t, f.App, "archive", "c", "2026-11-18")
	archivedWithNote(t, f, r, archiveNote("c", libFact))
	lddtest.Equal(t, lddtest.Exists(marker), false, "a diff program ran")
}
