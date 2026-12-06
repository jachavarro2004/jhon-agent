package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t273Sleep is the line's program, by an argument no other process has.
const sessionProcessLifetimeSleep = "273.5"

// sleepers are the pids of the processes running `sleep 273.5`.
func sleepers() []int {
	var out []int
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if args := strings.Split(strings.TrimRight(string(data), "\x00"), "\x00"); len(args) == 2 && filepath.Base(args[0]) == "sleep" && args[1] == sessionProcessLifetimeSleep {
			out = append(out, pid)
		}
	}
	return out
}

// T273: `jhon sandbox run` ends with the process that started it, killed or
// not (the kernel's parent-death signal), and bubblewrap's
// --die-with-parent and PID namespace end the line with it: a pi child
// stopped mid-command leaves no wait loop sleeping, with the sandbox on.
func TestARunEndsWithItsParent(t *testing.T) {
	b := newBox(t)
	pidFile := filepath.Join(b.base, "jhon-pid")
	parent := exec.Command("/bin/sh", "-c", `"$0" sandbox run --project "$1" -- /bin/sh -c "sleep `+sessionProcessLifetimeSleep+`" & echo $! > "$2"; wait`,
		support.Bin(t), b.proj, pidFile)
	parent.Dir, parent.Env = b.proj, b.env
	// A file, not a pipe: the line would hold a pipe open, and Wait with it.
	errFile, err := os.Create(filepath.Join(b.base, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer errFile.Close()
	parent.Stderr = errFile
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	jhon := 0
	t.Cleanup(func() {
		if jhon != 0 {
			_ = syscall.Kill(jhon, syscall.SIGKILL)
		}
		for _, p := range sleepers() {
			_ = syscall.Kill(p, syscall.SIGKILL)
		}
	})
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline) && (jhon == 0 || len(sleepers()) == 0); time.Sleep(20 * time.Millisecond) {
		if data, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(data), "\n") {
			jhon, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
	}
	if jhon == 0 || len(sleepers()) == 0 {
		_ = parent.Process.Kill()
		_ = parent.Wait()
		said, _ := os.ReadFile(errFile.Name())
		t.Fatalf("the line never started: jhon %d, stderr %q", jhon, said)
	}
	_ = parent.Process.Signal(syscall.SIGKILL)
	_ = parent.Wait()
	alive := true
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && alive; time.Sleep(20 * time.Millisecond) {
		alive = syscall.Kill(jhon, 0) == nil && !zombie(jhon) || len(sleepers()) > 0
	}
	if alive {
		t.Errorf("after its parent was killed, jhon sandbox run (pid %d) or its line (%v) still runs", jhon, sleepers())
	}
}

// T273: a session in no repository with the sandbox on runs its commands
// with no project (`jhon sandbox run --no-project`): the machine as always,
// read-only, the credentials hidden, and nothing writable but the scratch
// roots, the caches and sandbox.allow_write. So the owner's agent reads in
// such a folder, and a write there stops with the sandbox's note. Pinned as
// none, a repository the command starts in is no project either.
func TestARunInNoProjectReadsAndWritesOnlyScratch(t *testing.T) {
	b := newBox(t)
	bare := filepath.Join(b.home, "notes")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, bare, map[string]string{"m.md": "remembered\n"})
	run := func(dir, script string, flags ...string) support.Result {
		t.Helper()
		return support.Jhon(t, dir, b.env, append(append([]string{"sandbox", "run"}, flags...), "--", "sh", "-c", script)...)
	}
	r := run(bare, "cat m.md && ls", "--no-project")
	if r.Code != 0 || !strings.Contains(r.Stdout, "remembered") {
		t.Fatalf("a read in no project: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	r = run(bare, "echo x >> m.md", "--no-project")
	if r.Code == 0 || !strings.Contains(r.Stderr, "Read-only file system") || !strings.Contains(r.Stderr, "the sandbox refused a write to") {
		t.Errorf("a write in no project: %d %q", r.Code, r.Stderr)
	}
	if got, _ := os.ReadFile(filepath.Join(bare, "m.md")); string(got) != "remembered\n" {
		t.Errorf("the file changed: %q", got)
	}
	if r = run(bare, "echo x > \"$TMPDIR/scratch.txt\" && cat \"$TMPDIR/scratch.txt\"", "--no-project"); r.Code != 0 {
		t.Errorf("a write to the scratch root in no project: %d %q", r.Code, r.Stderr)
	}
	// Pinned as none, the repository it starts in is no project.
	if r = run(b.proj, "echo x > pinned-none.txt", "--no-project"); r.Code == 0 || exists(filepath.Join(b.proj, "pinned-none.txt")) {
		t.Errorf("a write in a repository a run pinned to none: %d %q", r.Code, r.Stderr)
	}
	// It runs only the work profile, and never with a project.
	for _, flags := range [][]string{{"--no-project", "--project", b.proj}, {"--no-project", "--profile", "unsandboxed"}} {
		if r = run(bare, "true", flags...); r.Code != 2 || !strings.Contains(r.Stderr, "--no-project") {
			t.Errorf("%v: %d %q", flags, r.Code, r.Stderr)
		}
	}
}
