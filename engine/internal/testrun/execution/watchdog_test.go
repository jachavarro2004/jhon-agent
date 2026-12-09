package execution

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/suitepriority"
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

// testJhon is a jhon (`<test binary> t-jhon <dir> <mode> <normal|lowered>`) holding
// dir/lock, as a run file's lock, while it runs its command:
//   - late: its watchdog reads its lines only once it is gone (lateWatch);
//     the command says it ran (dir/ran) and starts a child holding the
//     lock, which says its pid (dir/child) and loops until it is ended;
//   - unwritten: the same, but the pipe to its watchdog is full, so it
//     never writes the command's line;
//   - acked: its watchdog keeps every group and never signals one
//     (answeringWatch); the command says it ran and, on SIGTERM, that it
//     got it (dir/got-term).
func testJhon(dir, mode string, lowered bool) int {
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return 1
	}
	command := `touch ran; sh -c 'echo $$ > child; while :; do sleep 0.05; done' & wait`
	switch mode {
	case "acked":
		StartWatchdog(os.Args[0], "t-answer-watch", "+")
		command = `trap 'echo term > got-term; exit 0' TERM; echo $$ > child; touch ran; while :; do sleep 0.05; done`
	case "unwritten":
		StartWatchdog(os.Args[0], "t-late-watch", filepath.Join(dir, "lines"))
		r, w, err := os.Pipe()
		if err != nil {
			return 1
		}
		fd := int(w.Fd())
		syscall.SetNonblock(fd, true)
		for {
			if _, err := syscall.Write(fd, []byte{'\n'}); err != nil {
				break
			}
		}
		syscall.SetNonblock(fd, false)
		watchdog.mu.Lock()
		keep = append(keep, watchdog.w, r)
		watchdog.w = w
		watchdog.mu.Unlock()
	default:
		StartWatchdog(os.Args[0], "t-late-watch", filepath.Join(dir, "lines"))
	}
	var priority *suitepriority.Policy
	if lowered {
		priority = new(suitepriority.Policy)
	}
	RunOne(command, dir, Run{Priority: priority, Deadline: time.Hour, Hold: []*os.File{lock}})
	return 0
}

// keep holds what testJhon must not close.
var keep []*os.File

// lateWatch is the run's watchdog reading its stdin late: it writes each
// line to file as it comes and hands them all to WatchMain only at the
// pipe's end (jhon is gone).
func lateWatch(file string) int {
	in := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		return 1
	}
	os.Stdin = r
	go func() {
		var lines []byte
		for s := bufio.NewScanner(in); s.Scan(); {
			lines = append(lines, s.Text()+"\n"...)
			os.WriteFile(file, lines, 0o644)
		}
		w.Write(lines)
		w.Close()
	}()
	return WatchMain(nil)
}

// answeringWatch is a run's watchdog that answers every group with answer
// ("+" keeps it, "!" refuses it) and never signals one; with "die" it
// leaves at the first group's line; with "silent" it never answers and
// writes nothing, so it outlives no test folder.
func answeringWatch(answer string) int {
	for s := bufio.NewScanner(os.Stdin); s.Scan(); {
		if f := strings.Fields(s.Text()); len(f) == 4 && f[0] == "+" {
			if answer == "die" {
				return 0
			}
			if answer == "silent" {
				continue
			}
			fmt.Printf("%s %s %s\n", answer, f[1], f[2])
		}
	}
	return 0
}

// startJhon starts testJhon in mode in a new folder, ended with whatever
// its command started at the test's end.
func startJhon(t *testing.T, mode, priority string) (dir string, jhon *exec.Cmd) {
	dir = tempDir(t)
	jhon = exec.Command(os.Args[0], "t-jhon", dir, mode, priority)
	if err := jhon.Start(); err != nil {
		t.Fatal(err)
	}
	pid := jhon.Process.Pid
	endPid(t, &pid)
	t.Cleanup(func() { jhon.Process.Kill(); jhon.Wait() })
	var child int
	endPid(t, &child)
	t.Cleanup(func() {
		b, _ := os.ReadFile(filepath.Join(dir, "child"))
		child, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	})
	return dir, jhon
}

// waitFor waits until ok, failing the test past 30 s.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no " + what)
		}
	}
}

// startLateJhon starts testJhon's late mode, and returns once it told its
// watchdog the command's group; then it waits up to a second for the
// command to say it ran.
func startLateJhon(t *testing.T, priority string) (dir string, jhon *exec.Cmd) {
	dir, jhon = startJhon(t, "late", priority)
	waitFor(t, "group told the watchdog", func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, "lines"))
		return strings.HasPrefix(string(b), "+ ")
	})
	for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "child")); err == nil {
			break
		}
	}
	return dir, jhon
}

// killedLeavesNoLock kills jhon, and checks that dir/lock is free within
// the grace and the command never ran.
func killedLeavesNoLock(t *testing.T, dir string, jhon *exec.Cmd) {
	t.Helper()
	jhon.Process.Kill()
	jhon.Wait()
	lock, err := os.Open(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	free := false
	for end := time.Now().Add(grace); !free && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		free = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	}
	if !free {
		t.Error("the killed jhon's command still holds the lock past the grace")
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Error("the command ran")
	}
}

// L157: a command does nothing until the run's watchdog acknowledged its
// group: while the watchdog has not read jhon's line, the command has not
// run.
func TestACommandDoesNotRunBeforeTheWatchdogAcknowledgesItsGroup(t *testing.T) {
	dir, _ := startLateJhon(t, "normal")
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Error("the command ran before the watchdog acknowledged its group")
	}
}

// L153, L157: a jhon killed after it told the watchdog a command's group,
// before the watchdog read that line, leaves nothing running: the command
// never ran, and the lock it would have held is free within the grace.
func TestAJhonKilledBeforeTheWatchdogReadsItsGroupLeavesNoLockHeld(t *testing.T) {
	for _, priority := range []string{"normal", "lowered"} {
		t.Run(priority, func(t *testing.T) {
			dir, jhon := startLateJhon(t, priority)
			killedLeavesNoLock(t, dir, jhon)
		})
	}
}

// A jhon killed once the command's gate started, before it wrote the
// group's line to its watchdog, leaves nothing running either.
func TestAJhonKilledBeforeItTellsTheWatchdogItsGroupLeavesNoLockHeld(t *testing.T) {
	for _, priority := range []string{"normal", "lowered"} {
		t.Run(priority, func(t *testing.T) {
			dir, jhon := startJhon(t, "unwritten", priority)
			waitFor(t, "gate", func() bool {
				ents, _ := os.ReadDir("/proc")
				for _, e := range ents {
					pid, err := strconv.Atoi(e.Name())
					b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
					if ppid, _, ok := procStat(pid); err == nil && ok && ppid == jhon.Process.Pid && strings.Contains(string(b), "executions\x00gate") {
						return true
					}
				}
				return false
			})
			killedLeavesNoLock(t, dir, jhon)
			if b, _ := os.ReadFile(filepath.Join(dir, "lines")); len(b) != 0 {
				t.Errorf("jhon told its watchdog %q", b)
			}
		})
	}
}

// The command the gate became keeps its parent-death signal: a jhon killed
// while it runs gives it SIGTERM, here under a watchdog that signals no
// group.
func TestTheCommandKeepsItsParentDeathSignalPastTheGate(t *testing.T) {
	for _, priority := range []string{"normal", "lowered"} {
		t.Run(priority, func(t *testing.T) {
			dir, jhon := startJhon(t, "acked", priority)
			waitFor(t, "run", func() bool { _, err := os.Stat(filepath.Join(dir, "ran")); return err == nil })
			jhon.Process.Kill()
			jhon.Wait()
			got := false
			for end := time.Now().Add(grace); !got && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				_, err := os.Stat(filepath.Join(dir, "got-term"))
				got = err == nil
			}
			if !got {
				t.Error("the command got no SIGTERM when jhon died")
			}
		})
	}
}

// L157: a group the watchdog refuses, or does not answer for within the
// command's deadline, fails closed: the command never runs, and the run
// says why.
func TestACommandTheWatchdogDoesNotKeepNeverRuns(t *testing.T) {
	for name, c := range map[string]struct {
		watch    []string
		deadline time.Duration
		why      string
	}{
		"refused":   {[]string{"t-answer-watch", "!"}, time.Hour, "the run's watchdog did not keep its process group"},
		"no answer": {[]string{"t-answer-watch", "silent"}, 300 * time.Millisecond, "the run's watchdog did not answer within its deadline"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := tempDir(t)
			StartWatchdog(append([]string{os.Args[0]}, c.watch...)...)
			defer func() {
				watchdog.w.Close()
				watchdog.w = nil
			}()
			o := RunOne("touch ran", dir, Run{Stdout: os.Stderr, Deadline: c.deadline})
			if o.StartError != c.why || o.Code != nil {
				t.Errorf("%+v, want the start error %q", o, c.why)
			}
			if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
				t.Error("the command ran")
			}
		})
	}
}

// A run whose watchdog died fails closed: the command it was telling the
// watchdog and every later one never run, each refused.
func TestARunWhoseWatchdogDiedRunsNoCommand(t *testing.T) {
	dir := tempDir(t)
	StartWatchdog(os.Args[0], "t-answer-watch", "die")
	defer func() {
		watchdog.w.Close()
		watchdog.w = nil
	}()
	for range 2 {
		o := RunOne("touch ran", dir, Run{Stdout: os.Stderr, Deadline: time.Hour})
		if want := "the run's watchdog did not keep its process group"; o.StartError != want || o.Code != nil {
			t.Errorf("%+v, want the start error %q", o, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Error("the command ran")
	}
}

// fakeWatchdog makes this process's run have a watchdog the test plays: the
// lines jhon writes it, and the pipe its answers come on.
func fakeWatchdog(t *testing.T) (lines *bufio.Reader, answers *os.File) {
	lr, lw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	ar, aw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	acks := map[int]awaited{}
	watchdog.mu.Lock()
	watchdog.w, watchdog.gate, watchdog.acks = lw, os.Args[0], acks
	watchdog.mu.Unlock()
	go readAcks(ar, acks)
	t.Cleanup(func() {
		watchdog.mu.Lock()
		watchdog.w = nil
		watchdog.mu.Unlock()
		lw.Close()
		aw.Close()
		lr.Close()
	})
	return bufio.NewReader(lr), aw
}

// A group jhon stopped awaiting (here past its deadline) is no longer
// awaited: the watchdog's late answer for it is never taken for a later
// group whose leader has the same pid.
func TestAnAbandonedGroupsLateAnswerIsNotTakenForALaterOne(t *testing.T) {
	lines, answers := fakeWatchdog(t)
	o := RunOne("touch ran", tempDir(t), Run{Stdout: os.Stderr, Deadline: 300 * time.Millisecond})
	if o.StartError != "the run's watchdog did not answer within its deadline" {
		t.Fatalf("%+v", o)
	}
	line, _ := lines.ReadString('\n')
	f := strings.Fields(line)
	pgid, _ := strconv.Atoi(f[1])
	watchdog.mu.Lock()
	left := len(watchdog.acks)
	// A later group with the same pid, and another the test answers last.
	later, last := make(chan bool, 1), make(chan bool, 1)
	watchdog.acks[pgid], watchdog.acks[-1] = awaited{"later", later}, awaited{"last", last}
	watchdog.mu.Unlock()
	if left != 0 {
		t.Errorf("%d groups still awaited, want none", left)
	}
	fmt.Fprintf(answers, "+ %d %s\n+ -1 last\n", pgid, f[2])
	select {
	case <-last:
	case <-time.After(30 * time.Second):
		t.Fatal("no answer read")
	}
	select {
	case <-later:
		t.Error("the abandoned group's answer was taken for a later group")
	default:
	}
}
