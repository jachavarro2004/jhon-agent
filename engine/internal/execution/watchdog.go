package execution

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// A killed jhon's command (L144). The shell jhon starts a command with gets
// SIGTERM when jhon dies (the parent-death signal), and nothing else does:
// where sh execs the command's last simple command (bash), that is the
// command; where it forks it and waits (dash, Ubuntu's sh), or the command
// starts children of its own, they live on, pytest holding the run file's
// lock and never writing its last batch. The watchdog ends each running
// command's whole process group instead: one process of jhon's own per run,
// started when the run starts (StartWatchdog), in a session of its own (a
// job's stop kills jhon's group, never it), whose stdin is a pipe only jhon
// holds the other end of. RunOne tells it each command's group as it starts
// (`+ <pgid> <leader's start time> <grace ms>`) and as it ends (`- <pgid>`);
// when jhon dies the watchdog reads the pipe's end and gives every group
// still running SIGTERM, then SIGKILL past its grace, as a deadline does.
// It runs no command: it only signals groups whose leader is its sibling,
// jhon's child, checked as it reads each.

// watchdog is the run's watchdog: the pipe to it, nil with none.
var watchdog struct {
	mu sync.Mutex
	w  *os.File
}

// StartWatchdog starts the run's watchdog, program and its first arguments
// running WatchMain (`jhon executions watch`); with none started, a command
// has only its shell's parent-death signal.
func StartWatchdog(program ...string) {
	watchdog.mu.Lock()
	defer watchdog.mu.Unlock()
	if watchdog.w != nil || len(program) == 0 {
		return
	}
	r, w, err := os.Pipe()
	if err != nil {
		return
	}
	cmd := exec.Command(program[0], program[1:]...)
	cmd.Stdin = r
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return
	}
	r.Close()
	go cmd.Wait()
	watchdog.w = w
}

// watch tells the watchdog the group pgid, whose leader just started, runs
// with grace; the returned func tells it the group ended.
func watch(pgid int, grace time.Duration) (ended func()) {
	watchdog.mu.Lock()
	defer watchdog.mu.Unlock()
	_, start, ok := procStat(pgid)
	if watchdog.w == nil || !ok {
		return func() {}
	}
	fmt.Fprintf(watchdog.w, "+ %d %s %d\n", pgid, start, grace.Milliseconds())
	return func() {
		watchdog.mu.Lock()
		defer watchdog.mu.Unlock()
		fmt.Fprintf(watchdog.w, "- %d\n", pgid)
	}
}

// procStat is a process's parent and start time (/proc/<pid>/stat's fields
// 4 and 22); ok is false when it is gone.
func procStat(pid int) (ppid int, start string, ok bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, "", false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, "", false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return 0, "", false
	}
	ppid, err = strconv.Atoi(f[1])
	return ppid, f[19], err == nil
}

// WatchMain is `jhon executions watch`, the run's watchdog (StartWatchdog):
// it reads its stdin, keeping each group a `+` line names whose leader is
// its sibling started when the line says, and dropping it on its `-` line;
// at the pipe's end (jhon is gone) it gives every group it keeps SIGTERM,
// then SIGKILL past the longest grace, and leaves. Exit 0, 2 with
// arguments.
func WatchMain(args []string) int {
	if len(args) != 0 {
		return 2
	}
	type group struct {
		start string
		grace time.Duration
	}
	groups := map[int]group{}
	parent := os.Getppid()
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		f := strings.Fields(in.Text())
		switch {
		case len(f) == 4 && f[0] == "+":
			pgid, err1 := strconv.Atoi(f[1])
			ms, err2 := strconv.ParseInt(f[3], 10, 64)
			if ppid, start, ok := procStat(pgid); err1 == nil && err2 == nil && pgid > 1 && ok && ppid == parent && start == f[2] {
				groups[pgid] = group{f[2], time.Duration(ms) * time.Millisecond}
			}
		case len(f) == 2 && f[0] == "-":
			if pgid, err := strconv.Atoi(f[1]); err == nil {
				delete(groups, pgid)
			}
		}
	}
	end := time.Now()
	var live []int
	for pgid, g := range groups {
		// A leader still there is the one it kept, never a group reusing its
		// number; one gone (the shell its parent-death signal ended) leaves
		// the group to its members.
		if _, start, ok := procStat(pgid); ok && start != g.start {
			continue
		}
		if groupAlive(pgid) {
			signalGroup(pgid, syscall.SIGTERM)
			live = append(live, pgid)
			end = later(end, time.Now().Add(g.grace))
		}
	}
	for _, pgid := range live {
		awaitGroup(pgid, end, nil)
	}
	return 0
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
