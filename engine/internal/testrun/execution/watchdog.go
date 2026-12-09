package execution

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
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
//
// A jhon killed before the watchdog read a group's line would leave that
// group to its shell's parent-death signal alone (L153), so a command does
// nothing until the watchdog acknowledged its group (L157): its group's
// leader is a gate (GateMain, `jhon executions gate`), which waits for
// jhon's go; jhon gives it once the watchdog answered, on its stdout, that
// it keeps the group (`+ <pgid> <start>`; `! <pgid> <start>` when it
// refuses it), the leader's start time telling a group from a later one
// whose leader has the same pid.

// watchdog is the run's watchdog: the pipe to it, nil with none; its gate
// program; the groups told, each awaiting the watchdog's answer.
var watchdog struct {
	mu   sync.Mutex
	w    *os.File
	gate string
	acks map[int]awaited
}

// awaited is a group awaiting the watchdog's answer: its leader's start
// time, and where its answer goes.
type awaited struct {
	start string
	ack   chan bool
}

// StartWatchdog starts the run's watchdog, program and its first arguments
// running WatchMain (`jhon executions watch`), program[0] being each
// command's gate too (`<program[0]> executions gate`); with none started, a
// command has only its shell's parent-death signal.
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
	ar, aw, err := os.Pipe()
	if err != nil {
		r.Close()
		w.Close()
		return
	}
	cmd := exec.Command(program[0], program[1:]...)
	cmd.Stdin, cmd.Stdout = r, aw
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	r.Close()
	aw.Close()
	if err != nil {
		w.Close()
		ar.Close()
		return
	}
	go cmd.Wait()
	acks := map[int]awaited{}
	go readAcks(ar, acks)
	watchdog.w, watchdog.gate, watchdog.acks = w, program[0], acks
}

// readAcks hands each of the watchdog's answers to the command awaiting it;
// once the watchdog is gone, each still awaiting one has a refusal.
func readAcks(r *os.File, acks map[int]awaited) {
	defer r.Close()
	for in := bufio.NewScanner(r); in.Scan(); {
		if f := strings.Fields(in.Text()); len(f) == 3 {
			pgid, _ := strconv.Atoi(f[1])
			watchdog.mu.Lock()
			if a, ok := acks[pgid]; ok && a.start == f[2] {
				a.ack <- f[0] == "+"
				delete(acks, pgid)
			}
			watchdog.mu.Unlock()
		}
	}
	watchdog.mu.Lock()
	defer watchdog.mu.Unlock()
	for pgid, a := range acks {
		a.ack <- false
		delete(acks, pgid)
	}
}

// watchdogGate is the run's gate program, "" with no watchdog.
func watchdogGate() string {
	watchdog.mu.Lock()
	defer watchdog.mu.Unlock()
	if watchdog.w == nil {
		return ""
	}
	return watchdog.gate
}

// watch tells the watchdog the group pgid, whose leader just started, runs
// with grace; acked has its answer (false at once with none to ask),
// abandon stops awaiting it (before its leader is reaped, so no later
// group with its pid is awaited yet), and ended tells the watchdog the
// group ended.
func watch(pgid int, grace time.Duration) (acked <-chan bool, abandon, ended func()) {
	watchdog.mu.Lock()
	defer watchdog.mu.Unlock()
	ack := make(chan bool, 1)
	_, start, ok := procStat(pgid)
	if watchdog.w == nil || !ok {
		ack <- false
		return ack, func() {}, func() {}
	}
	acks := watchdog.acks
	acks[pgid] = awaited{start, ack}
	abandon = func() {
		watchdog.mu.Lock()
		defer watchdog.mu.Unlock()
		if acks[pgid].ack == ack {
			delete(acks, pgid)
		}
	}
	if _, err := fmt.Fprintf(watchdog.w, "+ %d %s %d\n", pgid, start, grace.Milliseconds()); err != nil {
		delete(acks, pgid)
		ack <- false
	}
	return ack, abandon, func() {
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
// then SIGKILL past the longest grace, and leaves. It answers each `+`
// line on its stdout: `+ <pgid>` kept, `! <pgid>` refused. Exit 0, 2 with
// arguments.
func WatchMain(args []string) int {
	if len(args) != 0 {
		return 2
	}
	// An answer a dead jhon no longer reads never ends the watchdog.
	signal.Ignore(syscall.SIGPIPE)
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
			answer := "!"
			if ppid, start, ok := procStat(pgid); err1 == nil && err2 == nil && pgid > 1 && ok && ppid == parent && start == f[2] {
				groups[pgid] = group{f[2], time.Duration(ms) * time.Millisecond}
				answer = "+"
			}
			if err1 == nil {
				fmt.Printf("%s %d %s\n", answer, pgid, f[2])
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

// GateMain is `jhon executions gate <fd> <path> <argv>...`, a command's
// group leader under the run's watchdog (RunOne): it waits for jhon's go on
// fd, then becomes the command (path run with argv) in place, the same
// process in the same group, its parent-death signal kept. With no go
// (jhon refused it, or died, its parent-death signal ending it too) the
// command never runs. Exit 1 with no go, 2 with too few arguments, 127
// when the command cannot run.
func GateMain(args []string) int {
	if len(args) < 3 {
		return 2
	}
	fd, err := strconv.Atoi(args[0])
	if err != nil || fd < 3 {
		return 2
	}
	go1 := os.NewFile(uintptr(fd), "go")
	n, _ := go1.Read(make([]byte, 1))
	go1.Close()
	if n != 1 {
		return 1
	}
	err = syscall.Exec(args[1], args[2:], os.Environ())
	fmt.Fprintln(os.Stderr, "jhon executions gate:", err)
	return 127
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
