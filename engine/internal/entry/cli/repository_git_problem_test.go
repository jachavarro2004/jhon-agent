package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// L1731 N1: a line kept inside because the folder it runs in is a
// repository outside every allowed folder gets the reason repositoryAt
// gives, with its fix, never the fix for a .git entry a sandboxed command
// planted; one run from the second repository while its git works in the
// project says so. A planted link keeps the planted fix.
func TestYRepositoryGitProblemGivesTheFixOfItsReason(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("skipped: no git")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proj, other, work := filepath.Join(base, "project"), filepath.Join(base, "other"), filepath.Join(base, "work")
	b := filepath.Join(work, "b")
	for _, d := range []string{proj, other, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "init", "-q", d).CombinedOutput(); err != nil {
			t.Fatalf("git init %s: %v %s", d, err, out)
		}
	}
	in := func(cwd string) sandbox.Input {
		i := sandbox.Current(cwd, proj)
		i.AllowWrite = []string{work}
		return i
	}
	p := repositoryGitProblem(in(other), "gh pr list", nil, "")
	if p == nil || p.Reason != other+" is neither in the project ("+proj+") nor in a git repository inside a sandbox.allow_write folder" || strings.Contains(p.Fix, ".git") {
		t.Errorf("gh pr list in a repository outside every allowed folder: %+v", p)
	}
	p = repositoryGitProblem(in(b), "git -C "+proj+" fetch origin", nil, "")
	if want := "the line runs in " + b + ", in the repository " + b + " of sandbox.allow_write, while its git works in the project (" + proj + "), and a line runs outside the sandbox in one repository only"; p == nil || p.Reason != want || strings.Contains(p.Fix, ".git") {
		t.Errorf("git -C <project> fetch run in b: %+v; want %q", p, want)
	}
	if err := os.Symlink(filepath.Join(base, "victim"), filepath.Join(proj, ".git", "FETCH_HEAD")); err != nil {
		t.Fatal(err)
	}
	p = repositoryGitProblem(in(proj), "git fetch origin", nil, "")
	if p == nil || !strings.HasSuffix(p.Reason, "FETCH_HEAD in the repository's git folder is a link, which git would write through") || p.Fix != "remove that from the repository (a sandboxed command may have put it there), or run the line yourself in a terminal" {
		t.Errorf("a planted link: %+v", p)
	}
}

// L1732: repositoryGitProblem runs after the registry, so it never asks the
// Stat or Lstat its caller built before it (a remembered Disk): it takes
// its Input through Fresh.
func TestZRepositoryGitProblemReadsTheDiskAnew(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("skipped: no git")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(base, "project")
	if out, err := exec.Command("git", "init", "-q", proj).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	in := sandbox.Current(proj, proj)
	asked := 0
	in.Stat = func(string) (string, bool, bool) { asked++; return "", false, false }
	in.Lstat = func(string) (string, bool, bool) { asked++; return "", false, false }
	if p := repositoryGitProblem(in, "git fetch origin", nil, ""); p != nil {
		t.Errorf("a clean project: %+v", p)
	}
	if asked != 0 {
		t.Errorf("repositoryGitProblem asked its caller's Stat or Lstat %d times; want none (Fresh)", asked)
	}
}

// T249 round-5 verify (studio-integration-v1.md L41), kept as regressions:
// the git folders repositoryGitProblem judges are the ones git uses.

// git keeps white space at the end of .git/commondir's path (it strips only
// the newline), and rev-parse prints it: a sandboxed command that names
// "<project>/c " as the common dir, with a decoy "<project>/c" beside it,
// must not have the decoy walked in its place.
func TestRepositoryGitProblemWalksTheCommonDirGitPrints(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for name, tail := range map[string]string{"space": " ", "tab": "\t", "no-break space": "\u00a0"} {
		t.Run(name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			for _, k := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"} {
				t.Setenv(k, "")
				os.Unsetenv(k)
			}
			proj := filepath.Join(home, "project")
			run := func(args ...string) {
				t.Helper()
				c := exec.Command(args[0], args[1:]...)
				c.Dir = proj
				if out, err := c.CombinedOutput(); err != nil {
					t.Fatalf("%v: %v %s", args, err, out)
				}
			}
			if err := os.MkdirAll(proj, 0o755); err != nil {
				t.Fatal(err)
			}
			run("git", "init", "-q", "-b", "main", ".")
			run("git", "-c", "user.name=a", "-c", "user.email=a@example.invalid", "commit", "-q", "--allow-empty", "-m", "i")
			common := filepath.Join(proj, "c"+tail)
			run("cp", "-a", filepath.Join(proj, ".git"), common)
			for _, d := range []string{"c/objects", "c/refs", "c" + tail + "/logs/refs/remotes/origin"} {
				if err := os.MkdirAll(filepath.Join(proj, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(proj, ".git", "commondir"), []byte(common+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(common, "logs", "refs", "remotes", "origin", "main")
			if err := os.Symlink(filepath.Join(home, ".bashrc"), link); err != nil {
				t.Fatal(err)
			}
			// git itself uses the folder with the trailing white space.
			out, err := exec.Command("git", "-C", proj, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
			if err != nil || string(out) != common+"\n" {
				t.Fatalf("git names the common dir %q (%v); want %q", out, err, common+"\n")
			}
			in := sandbox.Current(proj, proj)
			if why := repositoryGitProblem(in, "git fetch origin", nil, ""); why == nil {
				t.Errorf("an outside fetch may run although %s, in the common dir git uses (%q), is a link out of the project", link, common)
			}
		})
	}
}

// L41: the git folder names rev-parse prints are taken as git uses them:
// only the final newline dropped, two lines, absolute, no white space
// around a name.
func TestGitFolderNamesAreTakenAsGitPrintsThem(t *testing.T) {
	if names, why := gitFolderNames("/p/.git\n/p/.git\n"); why != "" || len(names) != 2 || names[0] != "/p/.git" || names[1] != "/p/.git" {
		t.Errorf("a plain answer: %q, %q", names, why)
	}
	for _, out := range []string{
		"/p/.git\n/p/c \n", "/p/.git\n/p/c\t\n", "/p/.git\n/p/c\u00a0\n", "/p/.git\n /p/c\n", "/p/.git \n/p/.git\n",
		"/p/.git\n/p/.git", "/p/.git\n", "/p/.git\n/p/.git\n/p/x\n", "/p/.git\n\n", "/p/.git\nrel\n", "", "\n",
		"/p/.git\n/p/.git\n\n",
	} {
		if names, why := gitFolderNames(out); why == "" {
			t.Errorf("%q gives %q with no problem", out, names)
		}
	}
}

// T249 round-6 verify (L41, fbe8741), item 1: gitFolderNames.

func TestGitFolderNamesRefuseOtherWhiteSpaceAndKeepSpacesInside(t *testing.T) {
	for _, out := range []string{
		"/p/.git\n/p/c \n", "/p/.git\n/p/c　\n", "/p/.git\n/p/c\u0085\n", "/p/.git\n/p/c\r\n",
		"/p/.git\n/p/c\v\n", "/p/.git\n/p/c\f\n", "/p/.git\r\n/p/.git\n", "/p/.git\n/p/.git\r\n",
		"/p/.git\n/p/.git\n\n\n", "/p/.git\n/p/\nx\n",
	} {
		if names, why := gitFolderNames(out); why == "" {
			t.Errorf("%q gives %q with no problem", out, names)
		}
	}
	for _, out := range []string{"/p/c x/.git\n/p/c x\n", "/p/ c\n/p/ c\n"} {
		if names, why := gitFolderNames(out); why != "" || len(names) != 2 {
			t.Errorf("%q: %q, %q (white space inside a name is the folder git uses)", out, names, why)
		}
	}
}
