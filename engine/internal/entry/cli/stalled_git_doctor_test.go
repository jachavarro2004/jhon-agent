package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
)

// T301: doctor names a FIFO planted where git reads a file of the
// repository (here its HEAD), says what it holds and the command that
// removes it, fails, and runs no git there (git would wait on it).
func TestDoctorNamesAFIFOGitWouldWaitOn(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	head := filepath.Join(dir, ".git", "HEAD")
	if err := os.Remove(head); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(head, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var b strings.Builder
	o := &release.Out{W: &b, E: &b}
	done := make(chan struct{})
	go func() { defer close(done); doctor{o: o}.project() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("doctor's project section did not return in 10s")
	}
	real := filepath.Join(evalDir(t, dir), ".git", "HEAD")
	want := real + " is a FIFO, a socket or a device where git and Jhon's guards read a file: git waits on it forever, and every guarded call from this repository is refused, within 9s — if you did not make it, remove it: rm " + real
	if got := b.String(); !strings.Contains(got, want) || o.Failed != 1 {
		t.Errorf("doctor (failed %d):\n%s\nwant %q", o.Failed, got, want)
	}
}

func evalDir(t *testing.T, d string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(d)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// gitRepoWithCommit is a git repository with one commit in a new folder.
func gitRepoWithCommit(t *testing.T) string {
	t.Helper()
	dir := evalDir(t, t.TempDir())
	for _, args := range [][]string{{"init", "-q", "-b", "main", dir}, {"-C", dir, "-c", "user.email=a@b", "-c", "user.name=n", "commit", "-q", "--allow-empty", "-m", "i"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

// ownProcessEnv names, in a child of the test binary, the test it runs.
const ownProcessEnv = "JHON_CLI_TEST_IN_ITS_OWN_PROCESS"

// inItsOwnProcess runs the calling top-level test again in a child process
// of the test binary, its result the test's, and reports whether this is
// that child, which runs the test's body: a git the body stops at its
// deadline stays in the process's record (project.GitStalls), which every
// later command of the test binary prints on stderr, and dies with the
// child, so the package's tests pass in any order.
func inItsOwnProcess(t *testing.T) bool {
	t.Helper()
	if os.Getenv(ownProcessEnv) == t.Name() {
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), ownProcessEnv+"="+t.Name())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%s in its own process: %v\n%s", t.Name(), err, out)
	}
	return false
}

// doctorProject is doctor's project section run in dir, failing the test
// when it does not return in 15s.
func doctorProject(t *testing.T, dir string) (string, int) {
	t.Helper()
	// The VCS line reads this checkout's vocabulary.
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("JHON_ROOT", root)
	t.Chdir(dir)
	var b strings.Builder
	o := &release.Out{W: &b, E: &b}
	done := make(chan struct{})
	go func() { defer close(done); doctor{o: o}.project() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("doctor's project section did not return in 15s")
	}
	return b.String(), o.Failed
}

// L149 B1: a FIFO doctor does not look for (a .gitignore below the top)
// stops a git read of doctor's own at its deadline; doctor names that git
// and the command that finds the file, fails, and returns.
func TestDoctorNamesAStalledGitAndHowToFindTheFile(t *testing.T) {
	if !inItsOwnProcess(t) {
		return
	}
	dir := gitRepoWithCommit(t)
	sub := filepath.Join(dir, "src")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// git reads the .gitignore of a folder it walks: one it tracks a file in.
	if err := os.WriteFile(filepath.Join(sub, "a.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-C", dir, "add", "src/a.go"}, {"-C", dir, "-c", "user.email=a@b", "-c", "user.name=n", "commit", "-q", "-m", "a"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	fifo := filepath.Join(sub, ".gitignore")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JHON_GIT_READ_MS", "500")
	got, failed := doctorProject(t, dir)
	for _, want := range []string{"did not answer in 500ms and was stopped: git waits on a FIFO, a socket or a device where it reads a file this check does not look at",
		"find it with: find " + dir + ` \( -type p -o -type s -o -type b -o -type c \) -print`} {
		if !strings.Contains(got, want) {
			t.Errorf("doctor lacks %q:\n%s", want, got)
		}
	}
	if failed == 0 {
		t.Errorf("doctor did not fail:\n%s", got)
	}
	out, _ := exec.Command("sh", "-c", "find "+dir+` \( -type p -o -type s -o -type b -o -type c \) -print`).Output()
	if strings.TrimSpace(string(out)) != fifo {
		t.Errorf("the find command printed %q; want %s", out, fifo)
	}
}

// L149 A5: where removing the planted file is not enough (HEAD, config,
// index), doctor's command puts a working one back: run as doctor prints
// it, git reads the repository again.
func TestDoctorsFixForAPlantedGitFileLeavesAWorkingRepository(t *testing.T) {
	for _, name := range []string{"HEAD", "config", "index", "packed-refs"} {
		t.Run(name, func(t *testing.T) {
			dir := gitRepoWithCommit(t)
			p := filepath.Join(dir, ".git", name)
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Fatal(err)
			}
			got, _ := doctorProject(t, dir)
			_, fix, ok := strings.Cut(got, "if you did not make it, remove it: ")
			if !ok {
				t.Fatalf("no fix:\n%s", got)
			}
			fix, _, _ = strings.Cut(strings.SplitN(fix, "\n", 2)[0], " (")
			if out, err := exec.Command("sh", "-c", fix).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", fix, err, out)
			}
			if out, err := exec.Command("git", "-C", dir, "status", "--porcelain").CombinedOutput(); err != nil || len(out) != 0 {
				t.Errorf("after %s: git status: %v %q", fix, err, out)
			}
		})
	}
}

// T301 verifier (B1): the watchdog's refusal sends the owner to `jhon
// doctor` "to find what is slow or blocked", and the docs say doctor names
// each FIFO where git reads a file of the repository. A sandboxed command
// can append an [include] to .git/config (the sandbox lets it write .git)
// and make the included file a FIFO, or make a work-tree .gitignore or
// .gitattributes a FIFO: git then waits forever, every commit/PR (or every)
// guarded call is refused after 9s, and doctor's project section hangs
// (cli.projectLine -> vcs.GitTopLevel; cli.unignoredToolData) and names
// nothing. Doctor must answer and name the file.

func TestVDoctorNamesAGitFIFOOutsideTheGitFolderAndNeverHangs(t *testing.T) {
	for _, c := range []struct {
		name, fifo string
		setup      func(dir, fifo string) error
	}{
		{"an included config file", "inc.fifo", func(dir, fifo string) error {
			f, err := os.OpenFile(filepath.Join(dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.WriteString("[include]\n\tpath = " + fifo + "\n")
			return err
		}},
		{"the work tree's .gitignore", ".gitignore", func(string, string) error { return nil }},
		{"the work tree's .gitattributes", ".gitattributes", func(string, string) error { return nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, args := range [][]string{{"init", "-q", "-b", "main", dir}, {"-C", dir, "-c", "user.email=a@b", "-c", "user.name=n", "commit", "-q", "--allow-empty", "-m", "i"}} {
				if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			fifo := filepath.Join(dir, c.fifo)
			if err := c.setup(dir, fifo); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			// Let a git blocked on the FIFO go when the test ends.
			t.Cleanup(func() {
				for range 20 {
					if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
						f.Close()
					}
					time.Sleep(50 * time.Millisecond)
				}
			})
			t.Chdir(dir)
			var b strings.Builder
			o := &release.Out{W: &b, E: &b}
			done := make(chan struct{})
			go func() { defer close(done); doctor{o: o}.project() }()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Fatalf("%s made a FIFO: doctor's project section did not return in 15s (the refusal sends the owner here)", c.name)
			}
			if real := filepath.Join(evalDir(t, dir), c.fifo); !strings.Contains(b.String(), real) {
				t.Errorf("%s made a FIFO: doctor does not name %s:\n%s", c.name, real, b.String())
			}
		})
	}
}
