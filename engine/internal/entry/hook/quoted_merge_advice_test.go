//go:build !windows

package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// T308: the guards' refusals and notes name a change (from a folder or a
// branch), a workspace member's path or a folder a sandboxed command wrote
// to; every line they tell the owner or the agent to type, typed in fish,
// bash, zsh or sh, hands the program exactly those values.

func quotedMergeAdviceJhon(t *testing.T, line string, args ...string) {
	t.Helper()
	shells.Literal(t, line, [][]string{append([]string{"jhon"}, args...)}, shells.Options{Stubs: []string{"jhon", "git"}})
}

func TestTheMergeGatesCheckLineIsLiteral(t *testing.T) {
	for _, n := range shells.Hostile {
		quotedMergeAdviceJhon(t, shells.Cut(t, s4Instruction(n), "jhon deliver check ", "` on its own line"), "deliver", "check", n, "--action", "merge")
		w := &mergeWalk{}
		msg := w.refusal("git merge x", "main", strings.Repeat("a", 40), n)
		quotedMergeAdviceJhon(t, shells.Cut(t, msg, "jhon deliver check ", "` on its own line"), "deliver", "check", n, "--action", "merge")
		note := lightVerifyNote(n)
		line := shells.Cut(t, note, "jhon executions verify ", " --verdict pass|fail`")
		quotedMergeAdviceJhon(t, line+" --verdict pass", "executions", "verify", n, "--verdict", "pass")
	}
	if got := s4Instruction("<change>"); got != "run `jhon deliver check <change> --action merge` on its own line, fix what it reports, then merge." {
		t.Errorf("the placeholder is quoted: %q", got)
	}
}

// A branch's name is the change's the merge refusal names (a slash a
// dash): git takes a quote, `;`, `&`, `|`, `>`, `(`, `%`, `=`, `{`, `#`
// and a double quote in it (and route-guard names no change for one with
// `$` or a backtick).
func TestAMergeOfANamedBranchNamesItsChangeLiterally(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	if out, err := exec.Command("git", "-c", "init.defaultBranch=main", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if out, err := exec.Command("git", "-C", root, "-c", "user.email=a@b", "-c", "user.name=n", "commit", "-q", "--allow-empty", "-m", "i").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v %s", err, out)
	}
	for _, n := range []string{"qu'ote", `dq"uote`, "x;>MARK4", "a&&>MARK5", "x|>MARK6", "%self", "=true", "{a,b}", "#hash", "(>MARK7)", "x'>MARK8'y", "x>MARK9"} {
		branch := "feat/" + n
		if out, err := exec.Command("git", "-C", root, "branch", branch).CombinedOutput(); err != nil {
			t.Fatalf("git branch %q: %v %s", branch, err, out)
		}
		msg := (&mergeWalk{}).unknown(root, "git merge x", "main", "it names no commit", "refs/heads/"+branch)
		quotedMergeAdviceJhon(t, shells.Cut(t, msg, "jhon deliver check ", "` on its own line"), "deliver", "check", "feat-"+n, "--action", "merge")
	}
}

// A member's check that ran out of time names the member's change.
func TestALateMembersCheckLineIsLiteral(t *testing.T) {
	for _, n := range shells.Hostile {
		msg := lateNote(n, []workspace.Listed{{Name: "web", Path: "/home/owner/web"}})
		quotedMergeAdviceJhon(t, shells.Cut(t, msg, "jhon deliver check ", "` in /home/owner/web"), "deliver", "check", n)
	}
}

// The refusal of a write no grant covers names the folder the sandboxed
// command wrote to in the setting that opens it always.
func TestTheOpenRefusalsSettingLineIsLiteral(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("JHON_SETTINGS", filepath.Join(base, "settings.toml"))
	if err := os.WriteFile(filepath.Join(base, "settings.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, n := range shells.Hostile {
		folder := filepath.Join(base, "out", n)
		msg := openRefusal(base, []string{"a write"}, []string{folder})
		shells.Literal(t, shells.Cut(t, msg, "jhon settings set sandbox.allow_write ", "` (always)"),
			[][]string{{"jhon", "settings", "set", "sandbox.allow_write", folder}}, shells.Options{Stubs: []string{"jhon"}})
	}
}

// T308 PRESERVE: for an ordinary name the lines read as before T308.
func TestTheGuardsLinesForAnOrdinaryNameAreUnchanged(t *testing.T) {
	if got, want := s4Instruction("add-login"), "run `jhon deliver check add-login --action merge` on its own line, fix what it reports, then merge."; got != want {
		t.Errorf("s4Instruction = %q", got)
	}
	if got := lightVerifyNote("add-login"); !strings.HasSuffix(got, "records one with `jhon executions verify add-login --verdict pass|fail`") {
		t.Errorf("lightVerifyNote = %q", got)
	}
	if got := lateNote("add-login", []workspace.Listed{{Name: "web", Path: "/home/owner/web"}}); !strings.Contains(got, "run `jhon deliver check add-login` in /home/owner/web, which says") {
		t.Errorf("lateNote = %q", got)
	}
}

// B3 of the T308 round: the placeholder <change> stays bare in the light
// verify note (route-guard passes it when the branch names no change).
func TestTheLightVerifyPlaceholderStaysBare(t *testing.T) {
	if got := lightVerifyNote("<change>"); !strings.HasSuffix(got, "records one with `jhon executions verify <change> --verdict pass|fail`") {
		t.Errorf("lightVerifyNote(<change>) = %q", got)
	}
}

// A3 of the T308 round: a merge through the host's API names the default
// branch (`-f base=<it>`, `-f ref=refs/heads/<it>`) in a line the agent's
// bash runs; quoted for a POSIX shell, as the rest of that line is, bash,
// zsh and sh each hand gh exactly that branch. (A base with `$` or a
// backtick is not read from the line: the default branch stands for it.)
func TestTheAPIMergeLinesQuoteTheDefaultBranch(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"sp ace", "qu'ote", "x;>MARK4", "a&&>MARK5", "x|>MARK6", "(>MARK7)", "{a,b}", "gl*ob", "#hash"} {
		for kind, want := range map[string][]string{
			ghMerges: {"gh", "api", "-X", "POST", "repos/o/r/merges", "-f", "base=" + n, "-f", "head=<sha>"},
			ghRefs:   {"gh", "api", "-X", "POST", "repos/o/r/git/refs", "-f", "ref=refs/heads/" + n, "-f", "sha=<sha>"},
		} {
			endpoint := "repos/o/r/merges"
			if kind == ghRefs {
				endpoint = "repos/o/r/git/refs"
			}
			w := &mergeWalk{defaults: map[string][]string{root: {"main"}}}
			msg := w.ghRefusal(ghMerge{api: true, kind: kind, endpoint: endpoint, base: n}, "gh api", root, "")
			line := shells.Cut(t, msg, "gh api -X POST ", "`, <sha> that branch's HEAD")
			line = strings.Replace(line, "sha=<sha>", "sha='<sha>'", 1)
			shells.Literal(t, line, [][]string{want}, shells.Options{Stubs: []string{"gh"}, Shells: []string{"bash", "zsh", "sh"}})
		}
	}
}
