// T273's confirmation round: the verifier's confirm cases, and the closes
// of the round. A folder named like one of git's entries, under worktrees/
// or modules/, keeps the rule of the git folder it names; a chain of links
// is followed to where it leads. The wait lift under `foreground` holds
// only on positive proof: every unbounded wait the detector reports is
// located by the shell reader in the foreground of the line, or of a shell's
// -c string it read, under programs whose names it resolved. `cp
// --preserve` with no value keeps no link.

package guards

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var repositoryFolderIdentityEntries = []string{"logs", "objects", "info", "hooks", "refs", "config", "HEAD", "index", "modules", "worktrees", "description"}

func TestConfirmFoldersNamedLikeGitsEntriesKeepTheirFoldersRule(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, n := range repositoryFolderIdentityEntries {
		for _, folder := range []string{".git/worktrees/" + n, ".git/modules/" + n} {
			refused(t, s, "echo x > "+folder+"/HEAD", "by hand")
			for _, free := range []string{"info/exclude", "index", "description"} {
				allowed(t, s, "echo x > "+folder+"/"+free)
			}
		}
		refused(t, s, "echo x > .git/modules/"+n+"/hooks/pre-commit", "it writes a git hook")
		refused(t, s, "echo x > .git/modules/"+n+"/branches/o", "a remote's definition")
	}
}

func TestConfirmAChainOfLinksIsFollowedToWhereItLeads(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	src := filepath.Join(s.p, "src")
	if err := os.Symlink("../.git/hooks/post-checkout", filepath.Join(src, "c2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("c2", filepath.Join(src, "c1")); err != nil {
		t.Fatal(err)
	}
	refused(t, s, "echo x > src/c1", "it writes a git hook (.git/hooks/post-checkout)")
	refused(t, s, "echo x | tee src/c1", "it writes a git hook (.git/hooks/post-checkout)")
}

// LOOP is an unbounded wait.
const repositoryFolderIdentityLoop = "while ! test -f /tmp/done; do sleep 5; done"

func TestConfirmTheForegroundLiftNeedsProof(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	with := func(marker string) sgEnv {
		e := s
		e.env = append(slices.Clone(s.env), "JHON_LINES_END_WITH_AGENT="+marker)
		return e
	}
	fg, sb := with("foreground"), with("sandbox")
	loop := func(c string) string { return strings.ReplaceAll(c, "LOOP", repositoryFolderIdentityLoop) }
	// The loop lies where the reader does not locate it, or under a program
	// whose name it compares only once resolved: no claim.
	for _, c := range []string{
		`eval 'LOOP &'`,
		`echo 'LOOP &' | bash`,
		`bash <<< 'LOOP &'`,
		`"nohup" bash -c 'LOOP'`,
		`\nohup bash -c 'LOOP'`,
		`'setsid' bash -c 'LOOP'`,
		`script -qc 'LOOP &' /dev/null`,
		`python3 -c 'import os; os.system("LOOP &")'`,
		`$runner bash -c 'LOOP'`,
		`bash -c "$(echo 'LOOP')"`,
	} {
		code(t, fg.bash(t, loop(c), sgOpts{}), 2, "foreground, no proof: "+c)
		sb.code(t, loop(c), sgOpts{}, 0, "sandbox: "+c)
	}
	// Located, in the foreground: the lift holds.
	for _, c := range []string{
		`LOOP`,
		`LOOP; tail -3 /tmp/x.log`,
		`echo hi && LOOP`,
		`bash -c 'LOOP'`,
		`sh -c "LOOP"`,
		`timeout 5 bash -c 'LOOP'`,
	} {
		fg.code(t, loop(c), sgOpts{}, 0, "foreground, located: "+c)
	}
}

func TestConfirmCpPreserveWithNoValueWritesContent(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	allowed(t, s, "cp --preserve /tmp/x .git/description")
	refused(t, s, "cp --preserve=links /tmp/x .git/description", "it places an entry it did not create")
	refused(t, s, "cp --preserve=all /tmp/x .git/description", "it places an entry it did not create")
}
