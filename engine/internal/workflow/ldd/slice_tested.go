package ldd

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// Each slice a tested tree, at the merge (T272, D3): a commit that closes a
// slice of a `delivery: change` runs with a note when its tree is not the
// one the change's last run tested, and the merge check holds what the
// commit's refusal held: for each commit of the branch that closed a slice,
// a passing run on record of that commit's tree, by the commit-time rule
// (testedTreeBy: passed, complete, undisturbed, not a unit's, the tree the
// same but for the change's folder), made at any time. The runs read are
// the change's record as each commit of the branch holds it, so a record
// committed after the commit it tests counts, and the record each worktree
// of the repository keeps, so a run made later on that commit, in a
// worktree of its own, repairs a slice with no history rewritten. A slice
// whose commit holds, but for the change's folder, the default branch's
// tree at the change's base (a slice delivered by another PR) owes no run,
// as does one that changes since the slice before, but for the change's
// folder, only documentation no test names (unreadProse, P24).
// A slice that changes a declared data-access path needs, in that run's
// record, a declared real-database test's reach of each such file
// (execution.DataReach); a run that could not read it (no pytest-testmon
// record) is not refused for it, as the commit was not. A run on record
// with no reach (an earlier jhon wrote it) gives way, for such a slice, to a
// later run of the same tree that has it: the repair run the reason names.

// sliceCommit is a commit of the branch that closed slices of a change: the
// slices, and the commit the slice started from (the one before that closed
// a slice, the change's base before the first).
type sliceCommit struct {
	commit, from string
	slices       []string
}

// UntestedSlices are why change's merge in root waits on its slice commits,
// one reason per commit: each names the run that repairs it. None but
// under `delivery: change`, or when every slice commit is tested.
func UntestedSlices(root, change string) []string {
	out, _, _, _ := SliceChecks(root, change)
	return out
}

// SliceChecks is UntestedSlices (held), the notes of the slice commits the
// owner accepted with `jhon accept data-access` (T350 R6), which no longer
// hold it, and the slice commits the data-access line names, accepted or
// not: the ones `jhon accept data-access` takes; applied are the
// acceptances the check relied on.
func SliceChecks(root, change string) (held, accepted, dataAccess []string, applied []grant.Acceptance) {
	if DeliveryUnit(root) != "change" {
		return nil, nil, nil, nil
	}
	g := gitReads(nil)
	base, _, ok := g.baseOf(root, nil)
	if !ok {
		return nil, nil, nil, nil
	}
	commits := g.sliceCommits(root, change, base)
	if len(commits) == 0 {
		return nil, nil, nil, nil
	}
	runs := g.recordedRuns(root, change, base)
	diff := func(a, b string) ([]string, bool) { return vcs.TreeDiff(root, a, b) }
	var out []string
	for _, c := range commits {
		if paths, ok := outsideRecord(root, change, g.asOf(vcs.GitTopLevel(root), base, c.commit), c.commit); ok && len(paths) == 0 {
			continue
		}
		tree, ok := g.git(root, "rev-parse", "--verify", "--quiet", c.commit+"^{tree}")
		if !ok {
			continue
		}
		// The record the slice commit holds first: the run that tested its
		// tree is most often the one committed with it.
		ordered := slices.Clone(runs)
		slices.SortStableFunc(ordered, func(a, b recordedRun) int { return boolRank(b.commit == c.commit) - boolRank(a.commit == c.commit) })
		tests := func(r recordedRun) bool {
			return testedTreeBy(diff, root, change, r.run, strings.TrimSpace(tree)).Why == ""
		}
		first := slices.IndexFunc(ordered, tests)
		if first < 0 {
			if paths, ok := outsideRecord(root, change, c.from, c.commit); ok && unreadProse(vcs.GitTopLevel(root), paths) {
				continue
			}
			out = append(out, sliceRepair(root, change, c, "has no passing run of its tree on record (a run that passed, complete and undisturbed, not a unit's, on that tree: its record committed then or later, or kept in a worktree of it)"))
			continue
		}
		why, unreached := g.sliceReach(root, change, c, ordered[first].run)
		if why != "" && ordered[first].run.DataReach == nil {
			// A run with no reach on record gives way to a later run of the
			// same tree that has it: the repair run the reason names.
			for _, r := range ordered[first+1:] {
				if r.run.DataReach != nil && tests(r) {
					why, unreached = g.sliceReach(root, change, c, r.run)
					break
				}
			}
		}
		if unreached {
			dataAccess = append(dataAccess, c.commit)
			if a, ok := grant.Accepted(root, change, grant.AcceptDataAccess, c.commit); ok {
				applied = append(applied, a)
				accepted = append(accepted, fmt.Sprintf("%s of %s, committed at %s: its data-access files with no real-database test reaching them were accepted with `jhon accept` on %s: %s",
					strings.Join(c.slices, ", "), change, short(c.commit), a.AcceptedAt[:min(10, len(a.AcceptedAt))], a.Reason))
				continue
			}
		}
		if why != "" {
			out = append(out, why)
		}
	}
	return out, accepted, dataAccess, applied
}

// sliceCommits are the commits of base..HEAD at root that closed slices of
// change in its tasks.md, oldest first. The first started from the change's
// base as of its commit (asOf), which a later merge of the default branch
// into the change's branch moves past it (T346).
func (g gitReads) sliceCommits(root, change, base string) []sliceCommit {
	top := vcs.GitTopLevel(root)
	lay := layout.For(root)
	rel := lay.Artifact(change, lay.Tasks())
	if under, err := filepath.Rel(top, root); err == nil && under != "." && !strings.HasPrefix(under, "..") {
		rel = path.Join(filepath.ToSlash(under), rel)
	}
	log, _ := g.git(top, "log", "--reverse", "--format=%H", base+"..HEAD", "--", rel)
	var out []sliceCommit
	from := base
	for _, c := range nonEmpty(log) {
		after, _ := g.git(top, "show", c+":"+rel)
		before, _ := g.git(top, "show", c+"^:"+rel)
		if closed := newlyClosed(lay, before, after); len(closed) > 0 {
			if len(out) == 0 {
				from = g.asOf(top, base, c)
			}
			out = append(out, sliceCommit{c, from, closed})
			from = c
		}
	}
	return out
}

// recordedRun is a run on record and the commit whose tree holds its
// record ("" for one a worktree keeps).
type recordedRun struct {
	commit string
	run    *execution.LastRun
}

// recordedRuns are change's runs on record at root: its execution record as
// each commit of base..HEAD holds it, and as each worktree of the
// repository keeps it, each read once.
func (g gitReads) recordedRuns(root, change, base string) []recordedRun {
	top := vcs.GitTopLevel(root)
	rel := path.Join(execution.ChangeDirInRepo(root, change), filepath.Base(execution.RecordFile(root, change)))
	seen := map[string]bool{}
	var out []recordedRun
	add := func(commit, b string) {
		if b == "" || seen[b] {
			return
		}
		seen[b] = true
		if r, err := execution.ParseLastRun([]byte(b)); err == nil && r != nil {
			out = append(out, recordedRun{commit, r})
		}
	}
	log, _ := g.git(top, "log", "--format=%H", base+"..HEAD", "--", rel)
	for _, c := range nonEmpty(log) {
		b, _ := g.git(top, "show", c+":"+rel)
		add(c, b)
	}
	list, _ := g.git(top, "worktree", "list", "--porcelain")
	for _, l := range strings.Split(list, "\n") {
		if wt, ok := strings.CutPrefix(l, "worktree "); ok {
			if b, err := boundedfile.ReadFile(filepath.Join(wt, filepath.FromSlash(rel))); err == nil {
				add("", string(b))
			}
		}
	}
	return out
}

// unreadProse is whether paths, relative to the git top level top, are
// some and all documentation (execution.Prose: .md .mdx .rst .adoc) that no
// other tracked file of the repository reads, in any language
// (docsNamed): what a run would test nothing for, so a slice that changes
// only them owes no run.
func unreadProse(top string, paths []string) bool {
	if len(paths) == 0 || slices.ContainsFunc(paths, func(p string) bool { return !execution.Prose(p) }) {
		return false
	}
	return !docsNamed(top, paths)
}

// Bounds of docsNamed: past them a document counts as read.
const (
	maxNamingFiles     = 20000
	maxNamingFileBytes = 8 << 20
	maxNamingBytes     = 64 << 20
)

// docGlob is a glob over documentation (`*.md`, `**/*.rst`, `*.{md,txt}`):
// a doctest glob, an embed or a packaging pattern reads every document.
var docGlob = lazyregexp.New(`(?i)\*\.(?:md|mdx|rst|adoc)\b|\*\.\{[^}]*\b(?:md|mdx|rst|adoc)\b`)

// docsNamed is whether a tracked file of the repository at top that is not
// documentation names one of docs by its file name or one of its folders
// (a test, code that embeds or opens it or reads its folder, a
// configuration that lists it) or holds a glob over documentation,
// whatever its language. On doubt it is true: git or a file
// cannot be read, or the repository is past the bounds read here.
func docsNamed(top string, docs []string) bool {
	out, ok := project.ReadGit(top, "ls-files", "-z")
	if !ok {
		return true
	}
	files := strings.Split(strings.Trim(out, "\x00"), "\x00")
	if len(files) > maxNamingFiles {
		return true
	}
	names := make([]string, 0, len(docs))
	for _, d := range docs {
		names = append(names, path.Base(d))
		for dir := path.Dir(d); dir != "." && dir != "/"; dir = path.Dir(dir) {
			names = append(names, dir)
		}
	}
	named := func(s string) bool {
		return docGlob.MatchString(s) || slices.ContainsFunc(names, func(n string) bool { return strings.Contains(s, n) })
	}
	total := int64(0)
	for _, f := range files {
		if f == "" || execution.Prose(f) {
			continue
		}
		p := filepath.Join(top, filepath.FromSlash(f))
		info, err := os.Lstat(p)
		switch {
		case os.IsNotExist(err):
			continue
		case err != nil:
			return true
		case info.Mode()&os.ModeSymlink != 0:
			if t, err := os.Readlink(p); err != nil || named(t) {
				return true
			}
			continue
		case !info.Mode().IsRegular():
			continue
		case info.Size() > maxNamingFileBytes:
			return true
		}
		if total += info.Size(); total > maxNamingBytes {
			return true
		}
		b, err := os.ReadFile(p)
		if err != nil || named(string(b)) {
			return true
		}
	}
	return false
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sliceReach is why slice commit c's data-access files hold its merge: a
// file under a declared data-access path the slice changes that the run
// which tested its tree records no declared real-database test reaching;
// unreached when it is that line, the one the owner may accept.
func (g gitReads) sliceReach(root, change string, c sliceCommit, run *execution.LastRun) (why string, held bool) {
	config, err := project.ReadLddConfig(root)
	if err != nil {
		return "", false
	}
	access := contract.InlineList(contract.Scalar(config, "executions_data_access"))
	if len(access) == 0 {
		return "", false
	}
	top := vcs.GitTopLevel(root)
	changed, _ := g.git(top, "diff", "--name-only", "--no-renames", c.from, c.commit, "--")
	var touched []string
	for _, f := range g.notMerged(top, c.from, c.commit, outsideFolder(root, change, nonEmpty(changed))) {
		if _, there := g.git(top, "cat-file", "-e", c.commit+":"+f); there && matchesAny(access, f) {
			touched = append(touched, f)
		}
	}
	switch {
	case len(touched) == 0:
		return "", false
	case run.DataReach == nil:
		return sliceRepair(root, change, c, "changes "+strings.Join(touched, ", ")+" under a declared data-access path (executions_data_access), and the run that tested its tree records no real-database reach (an earlier jhon ran it)"), false
	case !run.DataReach.Checked:
		// As at the commit: whether it was reached could not be read.
		return "", false
	}
	var unreached []string
	for _, f := range touched {
		if !slices.Contains(run.DataReach.Reached, f) {
			unreached = append(unreached, f)
		}
	}
	if len(unreached) == 0 {
		return "", false
	}
	return fmt.Sprintf("%s of %s, committed at %s, changes %s under a declared data-access path (executions_data_access), and no test declared as real-database (executions_database_tests) reached it in the run that tested its tree: a run of that tree cannot reach it without a new test, so it is the owner's to decide: the owner accepts it with `jhon accept data-access %s --change %s --reason \"<why>\"` (an agent cannot), or a new test declared as real-database reaches it; never rewrite the branch for it.",
		strings.Join(c.slices, ", "), change, short(c.commit), strings.Join(unreached, ", "), short(c.commit), change), true
}

// sliceRepair is the reason slice commit c of change holds the merge, with
// the run that repairs it: the change's tests on that commit, in a worktree
// of its own, kept until the ready merge check; only when they fail on
// that tree is the slice the owner's.
func sliceRepair(root, change string, c sliceCommit, why string) string {
	top := vcs.GitTopLevel(root)
	dir := filepath.Join(filepath.Dir(top), filepath.Base(top)+"-worktrees", change+"-"+short(c.commit)[:7])
	if rel, err := filepath.Rel(top, root); err == nil && rel != "." {
		dir = filepath.Join(dir, rel)
	}
	wt := filepath.Join(filepath.Dir(top), filepath.Base(top)+"-worktrees", change+"-"+short(c.commit)[:7])
	if v, bad := typed.Unfit(wt, dir, change); bad {
		return fmt.Sprintf("%s of %s, committed at %s, %s. Run the change's tests on that commit, with no history rewritten, in a worktree of its own, kept until the merge check is ready: %s. If those tests fail on that tree, the slice is the owner's to decide: tell the owner, and never rewrite the branch for it.",
			strings.Join(c.slices, ", "), change, short(c.commit), why, typed.Untypable(v))
	}
	return fmt.Sprintf("%s of %s, committed at %s, %s. Run the change's tests on that commit, with no history rewritten:\n  git worktree add --detach %s %s\n  cd %s && jhon executions run %s --affected %s\nKeep that worktree until `jhon deliver check %s --action merge` is ready, then remove it: `git worktree remove %s`. If those tests fail on that tree, the slice is the owner's to decide: tell the owner, and never rewrite the branch for it.",
		strings.Join(c.slices, ", "), change, short(c.commit), why, typed.Word(wt), c.commit, typed.Word(dir), typed.Change(change), c.from, typed.Change(change), typed.Word(wt))
}

func short(sha string) string { return sha[:min(12, len(sha))] }
