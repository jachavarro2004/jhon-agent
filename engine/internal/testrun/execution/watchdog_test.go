package execution

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// alive is whether pid is a process that has not ended (a zombie has).
func alive(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	return err == nil && !strings.Contains(string(b), ") Z ")
}

// waitPid is the pid a file holds once a process wrote it.
func waitPid(t *testing.T, file string) int {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(file)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 1 {
			return pid
		}
	}
	t.Fatal("no pid in " + file)
	return 0
}

// endPid ends pid at the test's end, whatever its outcome.
func endPid(t *testing.T, pid *int) {
	t.Cleanup(func() {
		if *pid > 1 && alive(*pid) {
			syscall.Kill(*pid, syscall.SIGKILL)
		}
	})
}

// L144: when the run's jhon dies (here: its end of the watchdog's pipe
// closes), the watchdog ends the whole group of each command still running,
// a child the command's shell forked included, whatever the shell; one that
// ended (its `-` line) is not signalled.
func TestTheWatchdogEndsARunningCommandsGroupWhenJhonDies(t *testing.T) {
	dir := tempDir(t)
	t.Setenv("T299_WATCH_MAIN", "1")
	StartWatchdog(os.Args[0])
	defer func() { watchdog.w = nil }()
	if watchdog.w == nil {
		t.Fatal("no watchdog")
	}
	// A command that ends first: dropped from the watchdog.
	if o := RunOne("true", dir, Run{Stdout: os.Stderr, Deadline: time.Minute}); o.Code == nil || *o.Code != 0 {
		t.Fatalf("%+v", o)
	}
	childFile := filepath.Join(dir, "child")
	var child int
	endPid(t, &child)
	done := make(chan Outcome, 1)
	go func() {
		// The child loops until the test ends it; the shell waits for it.
		done <- RunOne(`sh -c 'echo $$ > child; while :; do sleep 0.05; done' & wait`, dir, Run{Stdout: os.Stderr, Deadline: time.Hour})
	}()
	child = waitPid(t, childFile)
	// jhon's death, as the watchdog sees it.
	watchdog.mu.Lock()
	watchdog.w.Close()
	watchdog.mu.Unlock()
	select {
	case o := <-done:
		if o.Code == nil || *o.Code != 128+int(syscall.SIGTERM) {
			t.Errorf("the command ended %+v, want SIGTERM's 143", o)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the command's group was not ended")
	}
	for end := time.Now().Add(30 * time.Second); alive(child) && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
	}
	if alive(child) {
		t.Error("the command's child outlived jhon")
	}
}

// The watchdog only signals a group whose leader is its sibling: a group a
// line names that is not one of its parent's children (here a process in a
// session of its own, its parent gone) is left alone, so `jhon executions
// watch` is no way to signal another's processes.
func TestTheWatchdogLeavesAGroupThatIsNotItsSiblings(t *testing.T) {
	dir := tempDir(t)
	start := exec.Command("sh", "-c", "setsid sh -c 'echo $$ > other; while :; do sleep 0.05; done' > /dev/null 2>&1 < /dev/null &")
	start.Dir = dir
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	var other int
	endPid(t, &other)
	other = waitPid(t, filepath.Join(dir, "other"))
	_, began, ok := procStat(other)
	if !ok {
		t.Fatal("the other process is gone")
	}
	w := exec.Command(os.Args[0])
	w.Env = append(os.Environ(), "T299_WATCH_MAIN=1")
	w.Stdin = strings.NewReader(fmt.Sprintf("+ %d %s 100\n", other, began))
	if out, err := w.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if !alive(other) {
		t.Error("the watchdog signalled a group that is not its sibling's")
	}
}
