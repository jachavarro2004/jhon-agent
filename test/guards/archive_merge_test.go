// P43: the agent merges a change's archive by a slice's path. Once the
// change's code is merged, the branch that archives it (`jhon archive`) is
// ready by `jhon deliver check <change> --action merge` only while its diff
// against the default branch is that archive and nothing else (the change's
// folder moved unchanged into the archive, and the main specs its delta
// specs name) and the change's RED before GREEN is on record; the merge
// gate then lets the merge through as it does a slice's. A branch that
// carries anything else is refused as before.

package guards

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

const (
	amBranch = "docs/archive-" + mgChange
	amDate   = "2026-12-11"
	amFolder = "openspec/changes/archive/" + amDate + "-" + mgChange
)

// archivedMG is mgChange, its scenario named by its test and its RED
// before GREEN on record (its delta specs also hold a note, no spec),
// ready and merged into main; then, on amBranch cut
// from main, its delta spec composed into the main specs and the change
// archived by `jhon archive`, then extra (the paths a branch also carries),
// committed together.
func archivedMG(t *testing.T, extra map[string]string) mgEnv {
	t.Helper()
	return archivedOverMG(t, "", extra)
}

// archivedOverMG is archivedMG; with a base, main also holds base as the
// main spec its delta spec names before amBranch is cut, and the archive
// composes the delta spec into it with `jhon compose`.
func archivedOverMG(t *testing.T, base string, extra map[string]string) mgEnv {
	t.Helper()
	m := newMG(t)
	support.Write(t, m.p, map[string]string{
		"openspec/changes/" + mgChange + "/specs/merge/spec.md":  amSpec,
		"openspec/changes/" + mgChange + "/specs/merge/notes.md": "a note\n",
		"a/a_test.go": "package a\n\n// scenario: Archive merges\n",
	})
	m.commit(t, "spec")
	m.tested(t).check(t, 0)
	support.Git(t, m.p, "fetch", "-q", ".", mgBranch+":main")
	if base != "" {
		support.Git(t, m.p, "checkout", "-q", "main")
		support.Write(t, m.p, map[string]string{amMainSpec: base})
		m.commit(t, "the main spec")
	}
	support.Git(t, m.p, "checkout", "-q", "-b", amBranch, "main")
	if base == "" {
		support.Write(t, m.p, map[string]string{amMainSpec: amSpec})
	} else {
		code(t, support.Jhon(t, m.p, m.env, "compose", amMainSpec, "openspec/changes/"+mgChange+"/specs/merge/spec.md"), 0, "jhon compose")
	}
	code(t, support.Jhon(t, m.p, m.env, "archive", mgChange, amDate), 0, "jhon archive")
	support.Write(t, m.p, extra)
	m.commit(t, "archive")
	return m
}

const amSpec = "## ADDED Requirements\n### Requirement: Archive\nThe agent SHALL merge the archive.\n#### Scenario: Archive merges\n- WHEN archived\n- THEN merged\n"

// amMainSpec is the main spec amSpec composes into; amBase, one main
// already holds; amDelta, amSpec as the archive holds it.
const (
	amMainSpec = "openspec/specs/merge/spec.md"
	amBase     = "# Merge\n\n## Requirements\n\n### Requirement: Existing\n\nThe agent SHALL exist.\n\n#### Scenario: Exists\n\n- THEN it exists\n"
	amDelta    = amFolder + "/specs/merge/spec.md"
)

// amRefused is a branch whose check stays not ready, reason among its
// report: both merge routes, in git and on the host, are refused, and main
// stays where it was.
func (m mgEnv) amRefused(t *testing.T, label, reason string) {
	t.Helper()
	head, main := m.rev(t, "HEAD"), m.rev(t, "main")
	r := m.amCheck(t)
	code(t, r, 1, label+": the check")
	if !strings.HasPrefix(r.Stdout, "merge  not ready\n") || !strings.Contains(r.Stdout, "\n  - "+reason+"\n") {
		t.Errorf("%s: the check's report: %q", label, r.Stdout)
	}
	m.amMergesRefused(t, label, head, main)
}

// amMergesRefused is both merge routes of head refused, main staying at main.
func (m mgEnv) amMergesRefused(t *testing.T, label, head, main string) {
	t.Helper()
	code(t, m.bash(t, m.p, "git fetch -q . "+amBranch+":main"), 2, label+": the merge in git")
	code(t, m.bash(t, m.p, "gh pr merge 12 --match-head-commit "+head), 2, label+": the merge on the host")
	equalStr(t, m.rev(t, "main"), main, label+": main stays where it was")
}

// amCheck is the archive's merge check on its own line.
func (m mgEnv) amCheck(t *testing.T) support.Result {
	t.Helper()
	return support.Jhon(t, m.p, m.env, "deliver", "check", mgChange, "--action", "merge")
}

// amRefusal is route-guard's refusal of line, which moves main to head,
// ending with advice.
func amRefusal(line, head, advice string) string {
	return "route-guard: `" + line + "` moves the default branch main to " + head[:12] + ", and no ready merge check of that commit is on record (a check on the same line never counts: the guard reads the line before it runs). " + advice + "\n"
}

// The advice of today's refusal of a branch with no change on record.
func amOwners(subject string) string {
	return "Branch " + amBranch + " has no open change on record. If this branch carries implementation work, open its change before requesting a merge check. Otherwise this merge is the owner's: tell the owner the " + subject + " is ready for them to merge."
}

// S3, S4 (a): an archive-only branch: the refusal before its check names
// the check; the check is ready and records its head; the agent's merge,
// on the host or in git, then passes, and main moves to the archive.
func TestArchiveMergeArchiveOnlyBranch(t *testing.T) {
	t.Parallel()
	m := archivedMG(t, nil)
	head := m.rev(t, "HEAD")
	line := "git fetch -q . " + amBranch + ":main"
	r := m.bash(t, m.p, line)
	code(t, r, 2, "before the check")
	equalStr(t, r.Stderr, amRefusal(line, head, "Branch "+amBranch+" archives the change "+mgChange+": run `jhon deliver check "+mgChange+" --action merge` on its own line, fix what it reports, then merge."), "the refusal before the check")
	r = m.amCheck(t)
	code(t, r, 0, "the archive's check")
	if !strings.HasPrefix(r.Stdout, "merge  ready\nhead    "+head+"  tree ") {
		t.Errorf("the check's report: %q", r.Stdout)
	}
	equalStr(t, r.Stderr, "", "the check's stderr")
	matches(t, support.Read(t, m.record()), `"head_commit":\s*"`+head+`"`, "the ready check's record names the head")
	main := m.rev(t, "main")
	gh := "gh pr merge 12 --match-head-commit " + head
	code(t, m.bash(t, m.p, gh), 0, gh)
	code(t, m.bash(t, m.p, line), 0, line)
	support.Git(t, m.p, "fetch", "-q", ".", amBranch+":main")
	equalStr(t, m.rev(t, "main"), head, "main moves to the archive from "+main)
}

// S3, S4 (b): the same archive branch carrying anything else (code, an
// edit of the archived folder, a main spec its delta specs do not name) is
// not ready, and its merge is refused with today's refusal, after the check
// as before it; main stays where it was.
func TestArchiveMergeBranchWithMoreIsRefused(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		extra  map[string]string
		reason string
	}{
		{"code", map[string]string{"a/b.go": "package a\n\nconst Y = 1\n"},
			"HEAD's diff against the default branch is not only the archive of " + mgChange + ": 1 path(s) besides its folder's move to " + amFolder + "/ and the main specs its delta specs name (a/b.go); deliver them with a change of their own"},
		{"an edit of the archived folder", map[string]string{amFolder + "/tasks.md": "- [x] fix\n- [x] more\n"},
			amFolder + "/ is not the change's folder as the default branch holds it, moved unchanged: an archive branch carries only what `jhon archive` moved"},
		{"another main spec", map[string]string{"openspec/specs/other/spec.md": amSpec},
			"HEAD's diff against the default branch is not only the archive of " + mgChange + ": 1 path(s) besides its folder's move to " + amFolder + "/ and the main specs its delta specs name (openspec/specs/other/spec.md); deliver them with a change of their own"},
		{"a delta file that is no spec", map[string]string{"openspec/specs/merge/notes.md": "a note\n"},
			"HEAD's diff against the default branch is not only the archive of " + mgChange + ": 1 path(s) besides its folder's move to " + amFolder + "/ and the main specs its delta specs name (openspec/specs/merge/notes.md); deliver them with a change of their own"},
	} {
		m := archivedMG(t, c.extra)
		head, main := m.rev(t, "HEAD"), m.rev(t, "main")
		record := support.Read(t, m.record())
		line := "git fetch -q . " + amBranch + ":main"
		gh := "gh pr merge 12 --match-head-commit " + head
		ghRefusal := "route-guard: `" + gh + "` merges a pull request into the default branch main on its host, and no ready merge check of " + head[:12] + " is on record (the merge gate holds the commit it merges to a ready merge check). " + amOwners("pull request") + "\n"
		for _, when := range []string{"before the check", "after the check"} {
			if when == "after the check" {
				r := m.amCheck(t)
				code(t, r, 1, c.name+": the check")
				if !strings.HasPrefix(r.Stdout, "merge  not ready\n") || !strings.Contains(r.Stdout, "\n  - "+c.reason+"\n") {
					t.Errorf("%s: the check's report: %q", c.name, r.Stdout)
				}
				equalStr(t, support.Read(t, m.record()), record, c.name+": a check that is not ready records nothing")
			}
			r := m.bash(t, m.p, line)
			code(t, r, 2, c.name+": "+when)
			equalStr(t, r.Stderr, amRefusal(line, head, amOwners("branch")), c.name+": today's refusal "+when)
			r = m.bash(t, m.p, gh)
			code(t, r, 2, c.name+": gh "+when)
			equalStr(t, r.Stderr, ghRefusal, c.name+": today's host refusal "+when)
		}
		equalStr(t, m.rev(t, "main"), main, c.name+": main stays where it was")
	}
}

// S3: an archive whose change has no RED before GREEN on record is not
// ready: the archived change records nothing more, so the merge stays the
// owner's.
func TestArchiveMergeWithoutRedGreen(t *testing.T) {
	t.Parallel()
	m := newMG(t)
	support.Git(t, m.p, "fetch", "-q", ".", mgBranch+":main")
	support.Git(t, m.p, "checkout", "-q", "-b", amBranch, "main")
	mkdir(t, filepath.Join(m.p, "openspec", "changes", "archive"))
	support.Git(t, m.p, "mv", "openspec/changes/"+mgChange, amFolder)
	m.commit(t, "archive")
	r := m.amCheck(t)
	code(t, r, 1, "the check")
	if !strings.Contains(r.Stdout, "\n  - "+mgChange+" has no RED before GREEN on record in "+amFolder+"/, and an archived change records nothing more: its archive is merged by this check only with one on record; tell the owner the branch is ready for them to merge\n") {
		t.Errorf("the check's report: %q", r.Stdout)
	}
	code(t, m.bash(t, m.p, "git fetch -q . "+amBranch+":main"), 2, "the merge")
}

// S3: a main spec the archive carries must be what its delta composes,
// a regular file: arbitrary content or a symlink is not ready, and the
// merge stays refused.
func TestArchiveMergeMainSpecContentIsTheComposition(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		edit func(m mgEnv)
	}{
		{"arbitrary content", func(m mgEnv) {
			support.Write(t, m.p, map[string]string{"openspec/specs/merge/spec.md": "package main\n\nfunc main() {}\n"})
		}},
		{"a symlink to code", func(m mgEnv) {
			p := filepath.Join(m.p, "openspec", "specs", "merge", "spec.md")
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../../../a/a.go", p); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		m := archivedMG(t, nil)
		c.edit(m)
		m.commit(t, c.name)
		main := m.rev(t, "main")
		code(t, m.amCheck(t), 1, c.name+": the check")
		code(t, m.bash(t, m.p, "git fetch -q . "+amBranch+":main"), 2, c.name+": the merge")
		code(t, m.bash(t, m.p, "gh pr merge 12 --match-head-commit "+m.rev(t, "HEAD")), 2, c.name+": the host merge")
		equalStr(t, m.rev(t, "main"), main, c.name+": main stays")
	}
}

// S3: an archive branch carrying anything else is not ready.
func TestArchiveMergeMoreAttemptsNotReady(t *testing.T) {
	t.Parallel()
	for name, extra := range map[string]map[string]string{
		"code changed":              {"a/a.go": "package a\n\nconst X = 9\n"},
		"file added in the archive": {amFolder + "/new.md": "x\n"},
		"another archived change":   {"openspec/changes/archive/2026-12-11-other/tasks.md": "- [x] o\n"},
		"code under specs":          {"openspec/specs/merge/evil.go": "package merge\n"},
		"nested spec, no delta":     {"openspec/specs/merge/sub/spec.md": amSpec},
	} {
		m := archivedMG(t, extra)
		code(t, m.amCheck(t), 1, name)
		code(t, m.bash(t, m.p, "git fetch -q . "+amBranch+":main"), 2, name+": the merge")
	}
}

// S3 (L5 B1): a main spec its delta spec names is the archive's only while
// it holds what composing the delta spec gives: the check's reason names
// the main spec, for arbitrary content and for a symlink to code.
func TestArchiveMergeMainSpecReasonsNameThePath(t *testing.T) {
	t.Parallel()
	m := archivedMG(t, map[string]string{amMainSpec: "anything at all\n"})
	m.amRefused(t, "arbitrary content", amMainSpec+" at HEAD is not its delta spec "+amDelta+": with no main spec on the default branch, an archive copies the delta spec as it is")
	m = archivedMG(t, nil)
	spec := filepath.Join(m.p, amMainSpec)
	if err := os.Remove(spec); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../a/a.go", spec); err != nil {
		t.Fatal(err)
	}
	m.commit(t, "a symlink")
	m.amRefused(t, "a symlink", amMainSpec+" at HEAD is not a regular file of mode 100644: an archive composes its delta spec "+amDelta+" into one")
}

// S3 (L5 B1): more ways a main spec is not the composition: a truncated or
// extended delta, an executable file, the delta copied over a main spec the
// default branch holds instead of composed into it.
func TestArchiveMergeMainSpecNotTheComposition(t *testing.T) {
	t.Parallel()
	notCopied := amMainSpec + " at HEAD is not its delta spec " + amDelta + ": with no main spec on the default branch, an archive copies the delta spec as it is"
	for _, c := range []struct {
		name, base, spec, reason string
	}{
		{"truncated", "", amSpec[:20], notCopied},
		{"extended", "", amSpec + "- AND more\n", notCopied},
		{"copied over the main spec", amBase, amSpec, amMainSpec + " at HEAD is not its delta spec " + amDelta + " composed into the default branch's (`jhon compose`)"},
	} {
		m := archivedOverMG(t, c.base, map[string]string{amMainSpec: c.spec})
		m.amRefused(t, c.name, c.reason)
	}
	m := archivedMG(t, nil)
	if err := os.Chmod(filepath.Join(m.p, amMainSpec), 0o755); err != nil {
		t.Fatal(err)
	}
	m.commit(t, "executable")
	if mode := support.Git(t, m.p, "ls-tree", "HEAD", "--", amMainSpec); !strings.HasPrefix(mode, "100755 ") {
		t.Fatalf("the main spec is not committed executable: %q", mode)
	}
	m.amRefused(t, "executable", amMainSpec+" at HEAD is not a regular file of mode 100644: an archive composes its delta spec "+amDelta+" into one")
}

// S3: a main spec the default branch holds, deleted by the archive branch,
// is not ready.
func TestArchiveMergeMainSpecDeletedNotReady(t *testing.T) {
	t.Parallel()
	m := archivedOverMG(t, amBase, nil)
	support.Git(t, m.p, "rm", "-q", amMainSpec)
	m.commit(t, "delete the main spec")
	m.amRefused(t, "deleted", amMainSpec+" is deleted at HEAD: an archive composes its delta spec "+amDelta+" into it")
}

// S3, S4 (a): the delta spec composed by `jhon compose` into the main spec
// the default branch holds is the archive: ready, and merged.
func TestArchiveMergeComposedOverAMainSpec(t *testing.T) {
	t.Parallel()
	m := archivedOverMG(t, amBase, nil)
	head := m.rev(t, "HEAD")
	code(t, m.amCheck(t), 0, "the archive's check")
	gh := "gh pr merge 12 --match-head-commit " + head
	line := "git fetch -q . " + amBranch + ":main"
	code(t, m.bash(t, m.p, gh), 0, gh)
	code(t, m.bash(t, m.p, line), 0, line)
	support.Git(t, m.p, "fetch", "-q", ".", amBranch+":main")
	equalStr(t, m.rev(t, "main"), head, "main moves to the archive")
}

// S3 (L5 A2): the archive's ready check covers its exact head: a later
// commit that adds a file under the change's old folder is not covered,
// though a slice's check leaves its own folder out (the preserve is
// TestMergeGateRecordCommittedAfterTheCheck, and in ldd
// TestMergeCheckedVerdictsAreUnchanged).
func TestArchiveMergeOldFolderAfterTheCheckRefused(t *testing.T) {
	t.Parallel()
	m := archivedMG(t, nil)
	code(t, m.amCheck(t), 0, "the archive's check")
	main := m.rev(t, "main")
	support.Write(t, m.p, map[string]string{"openspec/changes/" + mgChange + "/x.go": "package x\n"})
	m.commit(t, "after the check")
	m.amMergesRefused(t, "a file in the old folder after the check", m.rev(t, "HEAD"), main)
}

// S2 (R3-002): `jhon deliver check <change>` with no --action on an
// archive branch is its merge check: the same report, ready, recorded.
func TestArchiveMergeBareCheckIsTheMergeCheck(t *testing.T) {
	t.Parallel()
	m := archivedMG(t, nil)
	head := m.rev(t, "HEAD")
	bare := support.Jhon(t, m.p, m.env, "deliver", "check", mgChange)
	code(t, bare, 0, "the bare check")
	matches(t, support.Read(t, m.record()), `"head_commit":\s*"`+head+`"`, "the bare check's record names the head")
	merge := m.amCheck(t)
	code(t, merge, 0, "the merge check")
	equalStr(t, bare.Stdout, merge.Stdout, "the bare check's report")
	equalStr(t, bare.Stderr, merge.Stderr, "the bare check's stderr")
}

// Preserve: a change neither active nor archived on the branch, and an
// archived change's check of another action, are refused as before.
func TestArchiveMergeOtherChecksAsBefore(t *testing.T) {
	t.Parallel()
	m := archivedMG(t, nil)
	missing := "jhon deliver: openspec/changes/%s/ does not exist or is not an active change under " + m.p + "\n"
	for _, c := range []struct {
		change string
		args   []string
	}{
		{"nosuch", []string{"--action", "merge"}},
		{mgChange, []string{"--action", "deploy", "--artifact", "app@sha256:" + strings.Repeat("a", 64)}},
	} {
		r := support.Jhon(t, m.p, m.env, append([]string{"deliver", "check", c.change}, c.args...)...)
		code(t, r, 2, c.change)
		equalStr(t, r.Stderr, strings.Replace(missing, "%s", c.change, 1), c.change+": the refusal")
	}
}
