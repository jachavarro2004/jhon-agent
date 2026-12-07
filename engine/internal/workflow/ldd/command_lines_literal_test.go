//go:build !windows

package ldd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// T308: a change's name comes from a folder or a branch a project (or a
// sandboxed command) chooses. Every command line ldd prints with it, typed
// in fish, bash, zsh or sh, hands jhon (or git) exactly that name and runs
// nothing else. <base> and pass|fail are the reader's to fill in: the test
// fills them before typing.

// typedCallsJhon types line and wants it to call jhon once with args.
func typedCallsJhon(t *testing.T, line string, args ...string) {
	t.Helper()
	shells.Literal(t, line, [][]string{append([]string{"jhon"}, args...)}, shells.Options{Stubs: []string{"jhon", "git"}})
}

// textBetween is the text of msg between the last from and the first to
// after it (to "" for the end).
func textBetween(t *testing.T, msg, from, to string) string {
	t.Helper()
	i := strings.LastIndex(msg, from)
	if i < 0 {
		t.Fatalf("%q is not in %q", from, msg)
	}
	rest := msg[i+len(from):]
	if to == "" {
		return rest
	}
	j := strings.LastIndex(rest, to)
	if j < 0 {
		t.Fatalf("%q does not follow %q in %q", to, from, msg)
	}
	return rest[:j]
}

func TestTheRedGreenHintSmallNoteAndArchiveRefusalAreLiteral(t *testing.T) {
	for _, n := range shells.Hostile {
		hint := RedGreenHint(n)
		typedCallsJhon(t, strings.Replace(shells.Cut(t, hint, "jhon executions run ", "` while its new test fails"), "<base>", "main", 1), "executions", "run", n, "--affected", "main")
		typedCallsJhon(t, textBetween(t, hint, "a full `", "`)"), "executions", "run", n)
		typedCallsJhon(t, textBetween(t, SmallChangeNote(n), "then `", "`, with no re-run"), "deliver", "check", n)
		typedCallsJhon(t, textBetween(t, NoRedGreenRefusal(t.TempDir(), n), "in `", "` is not true"), "status", n, "--json")
	}
}

func TestAMembersCheckLineIsLiteral(t *testing.T) {
	for _, n := range shells.Hostile {
		m := MemberDelivery{Name: "web", Path: "/home/owner/web", Reasons: []string{}}
		typedCallsJhon(t, textBetween(t, m.Next(n), "run `", "` in /home/owner/web"), "deliver", "check", n)
		typedCallsJhon(t, shells.Cut(t, MembersLine(n, []MemberDelivery{m}), "jhon deliver check ", "` in a member says why"), "deliver", "check", n)
	}
}

// The commands that remove an archived change's worktree and branch name
// the worktree's folder and the branch as git lists them.
func TestTheCleanupCommandsAreLiteral(t *testing.T) {
	for _, n := range shells.Hostile {
		w, b := "/home/owner/app-worktrees/"+n, "feat/"+n
		cmds := Cleanup{Change: n, Worktree: &w, Branch: &b, Merged: true}.commands()
		if len(cmds) != 2 {
			t.Fatalf("commands = %q", cmds)
		}
		shells.Literal(t, cmds[0], [][]string{{"git", "worktree", "remove", w}}, shells.Options{Stubs: []string{"git"}})
		shells.Literal(t, cmds[1], [][]string{{"git", "branch", "-D", b}}, shells.Options{Stubs: []string{"git"}})
	}
}

// The repair of an untested slice commit: a worktree beside the
// repository, named for the change, and the change's run in it.
func TestTheSliceRepairLinesAreLiteral(t *testing.T) {
	for _, n := range shells.Hostile {
		base, _ := filepath.EvalSymlinks(t.TempDir())
		top := filepath.Join(base, "app")
		if err := os.MkdirAll(top, 0o755); err != nil {
			t.Fatal(err)
		}
		gitT(t, top, "init", "-q")
		c := sliceCommit{commit: strings.Repeat("a", 40), from: strings.Repeat("b", 40), slices: []string{"slice 1"}}
		msg := sliceRepair(top, n, c, "its tree has no passing run")
		wt := filepath.Join(base, "app-worktrees", n+"-aaaaaaa")
		if err := os.MkdirAll(wt, 0o755); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(textBetween(t, msg, "with no history rewritten:\n  ", "\nKeep that worktree"), "\n  ")
		if len(lines) < 2 {
			t.Fatalf("no two lines in %q", msg)
		}
		add := lines[0]
		run := strings.Join(lines[1:], "\n  ") // a name with a newline is one quoted word
		shells.Literal(t, add, [][]string{{"git", "worktree", "add", "--detach", wt, c.commit}}, shells.Options{Stubs: []string{"git"}})
		shells.Literal(t, run, [][]string{{"jhon", "executions", "run", n, "--affected", c.from}}, shells.Options{Stubs: []string{"jhon"}})
		shells.Literal(t, textBetween(t, msg, "then remove it: `", "`. If those tests fail"), [][]string{{"git", "worktree", "remove", wt}}, shells.Options{Stubs: []string{"git"}})
		typedCallsJhon(t, textBetween(t, msg, "Keep that worktree until `", "` is ready"), "deliver", "check", n, "--action", "merge")
	}
}

// deliver check's reasons for a change with no run, an empty run, a unit's
// run and a run with no working tree at its end name the run to make.
func TestDeliverChecksRunLinesAreLiteral(t *testing.T) {
	for _, n := range shells.Hostile {
		root := deliverRepo(t)
		dir := filepath.Join("openspec", "changes", n)
		write(t, filepath.Join(root, dir, "tasks.md"), "- [x] done\n")
		deliverCommit(t, root)
		check := func() DeliverCheck {
			t.Helper()
			c, err := CheckDelivery(root, n, "merge", nil)
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		reason := func(c DeliverCheck, prefix string) string {
			t.Helper()
			for _, r := range c.Reasons {
				if strings.HasPrefix(r, prefix) {
					return r
				}
			}
			t.Fatalf("no reason starting %q in %q", prefix, c.Reasons)
			return ""
		}
		r := reason(check(), "no recorded test run: run ")
		typedCallsJhon(t, textBetween(t, r, "no recorded test run: run ", " ("+filepath.Join(dir, "execution-record.json")+")"), "executions", "run", n)

		record := func(extra, executions string) {
			rec := `{"complete": true, "scope": "full", "dirty": false, "working_tree_clean": true, ` +
				`"candidate_commit": "` + deliverGit(t, root, "rev-parse", "HEAD") + `", "candidate_tree": "` + deliverGit(t, root, "rev-parse", "HEAD^{tree}") + `", ` +
				extra + `"executions": ` + executions + `}`
			write(t, filepath.Join(root, dir, "execution-record.json"), rec)
			deliverCommit(t, root)
		}
		record("", "[]")
		r = reason(check(), "the last test run did not pass: it ran no project")
		typedCallsJhon(t, textBetween(t, r, "run `", "` (the full run)"), "executions", "run", n)

		record(`"unit": true, `, `[{"project": "a", "status": "pass"}]`)
		r = reason(check(), "the last test run was a unit's")
		typedCallsJhon(t, strings.Replace(textBetween(t, r, "run `", "` for the whole change"), "<base>", "main", 1), "executions", "run", n, "--affected", "main")

		record(`"working_tree_clean": false, "working_tree": "`+strings.Repeat("c", 40)+`", `, `[{"project": "a", "status": "pass"}]`)
		r = reason(check(), "the last test run recorded no working tree at its end")
		typedCallsJhon(t, strings.Replace(textBetween(t, r, "run the tests again, `", "`, then `jhon deliver check`"), "<base>", "main", 1), "executions", "run", n, "--affected", "main")
	}
}

// T308 PRESERVE: for an ordinary name every line reads as before T308.
func TestLddsLinesForAnOrdinaryNameAreUnchanged(t *testing.T) {
	if got, want := RedGreenHint("add-login"), "run `jhon executions run add-login --affected <base>` while its new test fails (RED), a unit's run (`--affected`) between, and `--affected <base>` again once it passes (GREEN), where <base> is the commit the slice started from (with none, a full `jhon executions run add-login`)"; got != want {
		t.Errorf("RedGreenHint = %q", got)
	}
	if got := SmallChangeNote("fix-x"); !strings.HasSuffix(got, "commit the tree it tested, then `jhon deliver check fix-x`, with no re-run") {
		t.Errorf("SmallChangeNote = %q", got)
	}
	m := MemberDelivery{Name: "web", Path: "/home/owner/web", Reasons: []string{}}
	if got, want := m.Next("add-login"), "run `jhon deliver check add-login` in /home/owner/web"; got != want {
		t.Errorf("Next = %q", got)
	}
	w, b := "/home/owner/app-worktrees/add-login", "feat/add-login"
	if got := (Cleanup{Change: "add-login", Worktree: &w, Branch: &b, Merged: true}).commands(); strings.Join(got, "|") != "git worktree remove /home/owner/app-worktrees/add-login|git branch -D feat/add-login" {
		t.Errorf("commands = %q", got)
	}
}

// A1 of the T308 round: a change's name with a control or format
// character (a carriage return would draw the rest over the line) is
// never put in a line: the note names it in words, escaped, instead.
func TestNoLineNamesAChangeThatCannotBeTypedSafely(t *testing.T) {
	for _, v := range shells.Untypable {
		for name, msg := range map[string]string{
			"SmallChangeNote": SmallChangeNote(v),
			"RedGreenHint":    RedGreenHint(v),
			"Next":            MemberDelivery{Name: "web", Path: "/home/owner/web"}.Next(v),
		} {
			if strings.Contains(msg, v) || !strings.Contains(msg, typed.Untypable(v)) {
				t.Errorf("%s(%q) = %q: it puts the value in a line, or does not say why there is none", name, v, msg)
			}
		}
	}
}

// B3 of the T308 round: the placeholder <change> stays bare in a hint.
func TestTheChangePlaceholderStaysBare(t *testing.T) {
	if got := RedGreenHint("<change>"); !strings.Contains(got, "`jhon executions run <change> --affected <base>`") || !strings.Contains(got, "a full `jhon executions run <change>`") {
		t.Errorf("RedGreenHint(<change>) = %q", got)
	}
}
