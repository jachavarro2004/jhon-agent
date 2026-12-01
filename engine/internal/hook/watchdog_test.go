package hook

// T301, backported to 0.4.x (T305): a guard that never answers is refused
// by Jhon itself, in time, and its process ends with what it started.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// watchedRun arms the watchdog for name as a run of it would, with
// exitProcess replaced: exited receives the code it would exit with.
func watchedRun(t *testing.T, name, deadlineMS string, errw *syncBuffer) (exited chan int) {
	t.Helper()
	t.Setenv(DeadlineEnv, deadlineMS)
	exited = make(chan int, 1)
	old := exitProcess
	exitProcess = func(code int) { exited <- code }
	current = nil
	judging.Store("")
	judgingIn.Store([]string(nil))
	t.Cleanup(func() {
		Disarm()
		exitProcess, current = old, nil
		judging.Store("")
		judgingIn.Store([]string(nil))
	})
	Watch(name, errw, nil)
	return exited
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// findIn is the command the refusal names for the folders given.
func findIn(folders ...string) string {
	var q []string
	for _, f := range folders {
		q = append(q, typedQuote(f))
	}
	return "find " + strings.Join(q, " ") + ` \( -type p -o -type s -o -type b -o -type c \) -print`
}

// A guard pre-tool runs that never answers: past the deadline the run is
// refused with exit 2, naming the guard, saying the call is refused, not to
// repeat it, and what the owner runs, in the payload's folder.
func TestWatchRefusesAGateThatNeverAnswersNamingTheGuard(t *testing.T) {
	proj := t.TempDir()
	var errw syncBuffer
	exited := watchedRun(t, "pre-tool", "200", &errw)
	never, done := make(chan struct{}), make(chan struct{})
	saved := preToolGuards
	t.Cleanup(func() { preToolGuards = saved })
	preToolGuards = append([]preGuard(nil), saved...)
	for i := range preToolGuards {
		if preToolGuards[i].name == "safety-guard" {
			preToolGuards[i].handler = func([]string, IO) int { <-never; return 0 }
		}
	}
	go func() {
		defer close(done)
		PreTool([]string{"--agent", "*", "safety-guard"}, IO{strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"ls"},"cwd":` + strconv.Quote(proj) + `}`), &bytes.Buffer{}, &bytes.Buffer{}})
	}()
	select {
	case code := <-exited:
		if code != 2 {
			t.Errorf("exit %d; want 2", code)
		}
	case <-time.After(5 * time.Second):
		t.Error("no refusal 5s after a 200ms deadline")
	}
	// The process would have ended; here the guard is let go and the run
	// finishes before the test does.
	close(never)
	<-done
	want := "jhon: safety-guard (jhon hook pre-tool) did not answer in 200ms; the call is refused, as every call no guard judged is. " +
		"Do not run the same call again: it would wait the same way. " +
		"A file Jhon or git reads for this folder may be a FIFO, a socket or a device that a command made, or the call was too large to judge in time: " +
		"the owner lists such files with `" + findIn(proj) + "`, removes the ones a command made that do not belong there, and runs `jhon doctor`; if it lists none, split the call into smaller ones. " +
		"(The search does not read git's global or system configuration, nor includes past 4 levels or 16 files.)\n"
	if got := errw.String(); got != want {
		t.Errorf("stderr %q;\nwant %q", got, want)
	}
}

// The folders the refusal names: the project's top (the first folder up
// from the call's that holds a `.git`) and the git folder a `.git` file
// names, relative or absolute; a `.git` that is no regular file is never
// read, and a FIFO there holds nothing.
func TestTheRefusalSearchesTheTopAndTheGitFolderAGitFileNames(t *testing.T) {
	top := t.TempDir()
	sub := filepath.Join(top, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	for _, c := range []struct {
		dot  func(string)
		want []string
	}{
		{func(p string) { must(t, os.WriteFile(p, []byte("gitdir: "+other+"/worktrees/w\n"), 0o644)) }, []string{top, other + "/worktrees/w"}},
		{func(p string) { must(t, os.WriteFile(p, []byte("gitdir: ../elsewhere/x\n"), 0o644)) }, []string{top, filepath.Join(filepath.Dir(top), "elsewhere", "x")}},
		{func(p string) { must(t, os.Mkdir(p, 0o755)) }, []string{top}},
		{func(p string) { must(t, syscall.Mkfifo(p, 0o600)) }, []string{top}},
	} {
		dot := filepath.Join(top, ".git")
		_ = os.RemoveAll(dot)
		c.dot(dot)
		done := make(chan []string, 1)
		go func() { done <- BlockingFolders(sub) }()
		select {
		case got := <-done:
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("folders %q; want %q", got, c.want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("BlockingFolders waited on the `.git` entry")
		}
	}
	_ = os.RemoveAll(filepath.Join(top, ".git"))
	if got := BlockingFolders(sub); len(got) != 1 || got[0] != sub {
		t.Errorf("with no .git up the tree: %q; want the call's folder", got)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A run that answers in time is never refused, and a hook that gates no
// call (format-edit, context-notice, announce-stop, return-shape,
// merge-gate) is not watched.
func TestWatchLeavesAnAnsweredRunAndTheHooksThatGateNothing(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "safety-guard", "100", &errw)
	Disarm()
	for _, name := range []string{"format-edit", "context-notice", "announce-stop", "return-shape", "merge-gate", "session-brief"} {
		if Gates(name) {
			t.Errorf("%s is watched; it gates no call", name)
		}
		current = nil
		Watch(name, &errw, nil)
		if current != nil {
			t.Errorf("%s armed a watchdog", name)
		}
	}
	select {
	case code := <-exited:
		t.Errorf("exited %d after the run answered", code)
	case <-time.After(400 * time.Millisecond):
	}
	if errw.String() != "" {
		t.Errorf("stderr %q; want nothing", errw.String())
	}
}

// DeadlineEnv only shortens the deadline: a longer value, zero, a negative
// or a non-number leaves GateDeadline.
func TestTheDeadlineIsOnlyShortened(t *testing.T) {
	for value, want := range map[string]time.Duration{"1500": 1500 * time.Millisecond, "": GateDeadline, "60000": GateDeadline, "9000": GateDeadline, "0": GateDeadline, "-5": GateDeadline, "1s": GateDeadline} {
		t.Setenv(DeadlineEnv, value)
		if got := gateDeadline(); got != want {
			t.Errorf("%s=%q: %v; want %v", DeadlineEnv, value, got, want)
		}
	}
	if GateDeadline >= 10*time.Second {
		t.Errorf("GateDeadline %v is not under pi's 10 s (shell/lib/guards.ts HOOK_TIMEOUT_MS)", GateDeadline)
	}
	// The launch context, the longest legitimate wait of a guard on 0.4.x
	// (the sandbox's probe is bounded at 5 s), fits.
	if codeMapTime+time.Second > GateDeadline || decisionsTime+time.Second > GateDeadline {
		t.Errorf("the launch context (%v, %v) does not fit GateDeadline %v", decisionsTime, codeMapTime, GateDeadline)
	}
}

// agent-hooks gates on PreToolUse only: on any other event it disarms, so
// a slow SessionStart is never refused on time.
func TestAgentHooksDisarmsOffPreToolUse(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "agent-hooks", "150", &errw)
	t.Setenv("HOME", t.TempDir())
	AgentHooks([]string{"jhon-orchestrator"}, IO{strings.NewReader(`{"hook_event_name":"Stop","cwd":"/"}`), &bytes.Buffer{}, &bytes.Buffer{}})
	select {
	case code := <-exited:
		t.Errorf("exited %d on Stop", code)
	case <-time.After(500 * time.Millisecond):
	}
	if errw.String() != "" {
		t.Errorf("stderr %q", errw.String())
	}
}

// standInEnv makes this test binary a hook stand-in that never answers
// (TestWatchdogStandIn); its value is the file it writes its descendants'
// pids to.
const standInEnv = "JHON_TEST_WATCHDOG_STAND_IN"

// The stand-in: a pre-tool run, watched as cli.Run watches it, that starts
// a shell and through it a grandchild, then waits forever. Only the
// watchdog ends it.
func TestWatchdogStandIn(t *testing.T) {
	pids := os.Getenv(standInEnv)
	if pids == "" {
		t.Skip("run only as TestAHookThatNeverAnswersExitsRefusingAndLeavesNoDescendant's stand-in")
	}
	Watch("pre-tool", os.Stderr, nil)
	sh := exec.Command("sh", "-c", `sleep 300 & echo "$$ $!" > "$0"; wait`, pids)
	if err := sh.Start(); err != nil {
		t.Fatal(err)
	}
	select {}
}

// A hook that never answers exits 2 with the refusal on stderr and nothing
// on stdout, within the deadline, and every process it started, a
// grandchild included, has ended with it.
func TestAHookThatNeverAnswersExitsRefusingAndLeavesNoDescendant(t *testing.T) {
	dir := t.TempDir()
	pidsFile := filepath.Join(dir, "pids")
	cmd := exec.Command(os.Args[0], "-test.run=^TestWatchdogStandIn$", "-test.count=1")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), standInEnv+"="+pidsFile, DeadlineEnv+"=300")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Ended by PID in any case: the stand-in, and each descendant it left.
	var left []int
	t.Cleanup(func() {
		_ = syscall.Kill(cmd.Process.Pid, syscall.SIGKILL)
		for _, pid := range left {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	var err error
	select {
	case err = <-waited:
	case <-time.After(60 * time.Second):
		_ = syscall.Kill(cmd.Process.Pid, syscall.SIGKILL)
		<-waited
		t.Fatalf("the stand-in still ran 60s after a 300ms deadline; stderr %q", errb.String())
	}
	took := time.Since(start)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Errorf("exit %v; want 2", err)
	}
	if took < 300*time.Millisecond {
		t.Errorf("ended in %v, before the 300ms deadline", took)
	}
	if !strings.HasPrefix(errb.String(), "jhon: jhon hook pre-tool did not answer in 300ms; the call is refused, as every call no guard judged is. ") ||
		!strings.Contains(errb.String(), "`"+findIn(dir)+"`") || out.String() != "" {
		t.Errorf("stdout %q, stderr %q; want nothing and the refusal", out.String(), errb.String())
	}
	b, rerr := os.ReadFile(pidsFile)
	fields := strings.Fields(string(b))
	if rerr != nil || len(fields) != 2 {
		t.Fatalf("the stand-in wrote no pids: %q %v", b, rerr)
	}
	for _, f := range fields {
		pid, _ := strconv.Atoi(f)
		left = append(left, pid)
	}
	for _, pid := range left {
		if !endedWithin(pid, 10*time.Second) {
			t.Errorf("descendant %d still runs after the stand-in exited", pid)
		}
	}
}

// endedWithin is whether process pid is gone, or a zombie no one reaped
// yet, within d.
func endedWithin(pid int, d time.Duration) bool {
	for end := time.Now().Add(d); ; time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
		if err != nil {
			return true
		}
		if i := bytes.LastIndexByte(b, ')'); i > 0 && i+2 < len(b) && b[i+2] == 'Z' {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// T305 (B1 of L178): git reads files the project does not hold, and the
// refusal's command must list a FIFO there too: the common git folder a
// commondir file names, and the folders of include.path, includeIf.*.path,
// core.excludesFile and core.attributesFile in the git folder's and the
// common folder's config (an include's own includes too), `~` and relative
// paths resolved as git resolves them. A value that cannot be read adds
// nothing, and nothing waits: a config or an include that is a FIFO is
// never opened for a blocking read. A file the configuration names is
// named itself, not its folder (T305, A1 of L183), and only when it exists.
func TestTheRefusalSearchesWhereGitReadsFromOutsideTheProject(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	dir := func(name string) string {
		p := filepath.Join(root, name)
		must(t, os.MkdirAll(p, 0o755))
		return p
	}
	write := func(p, text string) {
		must(t, os.MkdirAll(filepath.Dir(p), 0o755))
		must(t, os.WriteFile(p, []byte(text), 0o644))
	}
	inc, nested, cond, attrs, spaced := dir("inc"), dir("nested"), dir("cond"), dir("attrs"), dir("spa ced'q")
	pipes := dir("pipes")
	must(t, syscall.Mkfifo(filepath.Join(pipes, "inc"), 0o600))

	// A repository whose .git is a folder in the project.
	top := dir("top")
	write(filepath.Join(top, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(filepath.Join(top, ".git", "config"), "[core]\n\tbare = false\n\texcludesFile = ~/ign/x\n\tATTRIBUTESFILE = "+attrs+"/a ; a comment\n"+
		"[include]\n\tpath = "+inc+"/c\n\tpath =\n"+
		"[includeIf \"gitdir:/x/\"]\n\tpath = ../../cond/c\n"+
		"[include]\n\tpath = \""+spaced+"/c\" # quoted\n\tpath = "+pipes+"/inc\n"+
		"[other]\n\tpath = "+dir("not-git")+"/c\n")
	write(filepath.Join(inc, "c"), "[include]\n\tpath = "+nested+"/d\n")
	for _, f := range []string{filepath.Join(home, "ign", "x"), filepath.Join(attrs, "a"), filepath.Join(nested, "d"), filepath.Join(cond, "c"), filepath.Join(spaced, "c")} {
		write(f, "")
	}
	want := []string{top, filepath.Join(home, "ign", "x"), filepath.Join(attrs, "a"), filepath.Join(inc, "c"), filepath.Join(nested, "d"), filepath.Join(cond, "c"), filepath.Join(spaced, "c"), filepath.Join(pipes, "inc")}
	folders(t, filepath.Join(top, "src"), want)

	// A linked worktree: its `.git` file names an admin folder whose
	// commondir names the common folder, whose config is read too; a
	// config that is a FIFO adds nothing and holds nothing.
	proj, elsewhere := dir("proj"), dir("elsewhere")
	admin := filepath.Join(elsewhere, "common", "worktrees", "w")
	write(filepath.Join(proj, ".git"), "gitdir: "+admin+"\n")
	write(filepath.Join(admin, "commondir"), "../..\n")
	must(t, syscall.Mkfifo(filepath.Join(admin, "config"), 0o600))
	common := filepath.Join(elsewhere, "common")
	write(filepath.Join(common, "config"), "[include]\n\tpath = "+inc+"/c\n")
	// The common folder holds the admin folder: one search covers both.
	folders(t, proj, []string{proj, common, filepath.Join(inc, "c"), filepath.Join(nested, "d")})
}

// folders fails t unless BlockingFolders(dir) is want, found without
// waiting.
func folders(t *testing.T, dir string, want []string) {
	t.Helper()
	done := make(chan []string, 1)
	go func() { done <- BlockingFolders(dir) }()
	select {
	case got := <-done:
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("folders from %s:\n%s\nwant:\n%s", dir, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("BlockingFolders(%s) waited", dir)
	}
}

// The command types as it reads, a space and a single quote in a folder's
// name included, and lists the FIFO there.
func TestTheRefusalsFindTypesWithASpaceAndAQuote(t *testing.T) {
	odd := filepath.Join(t.TempDir(), "a b'c")
	must(t, os.MkdirAll(odd, 0o755))
	pipe := filepath.Join(odd, "p")
	must(t, syscall.Mkfifo(pipe, 0o600))
	out, err := exec.Command("sh", "-c", FindBlocking([]string{odd})).Output()
	if err != nil || string(out) != pipe+"\n" {
		t.Errorf("%s: %q, %v; want %q", FindBlocking([]string{odd}), out, err, pipe+"\n")
	}
}

// Where Jhon knows no folder, the refusal says so and names the command to
// run in the folders it could not name, not one that lists nothing.
func TestTheRefusalSaysSoWhenItKnowsNoFolder(t *testing.T) {
	want := "`find . \\( -type p -o -type s -o -type b -o -type c \\) -print` in the project's top folder and in each git folder its `.git` file and git's configuration name (Jhon could not tell the call's folder)"
	if got := FindAdvice(nil); got != want {
		t.Errorf("%q;\nwant %q", got, want)
	}
	if got := FindAdvice([]string{"/p"}); got != "`find '/p' \\( -type p -o -type s -o -type b -o -type c \\) -print`" {
		t.Errorf("%q", got)
	}
}

// T305 (A1 of L178): a hook's answer and the watchdog's refusal never both
// reach the runtime. The answer is held until the watch is disarmed; an
// expiry that comes first leaves stdout empty and the exit 2, and one that
// comes after the disarm prints nothing. Held points: the handler has
// written its answer and waits; the expiry is fired by hand.
func TestAnAnswerAndTheRefusalNeverBothReachTheRuntime(t *testing.T) {
	const answer = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"note"}}`
	// The expiry first, while the handler holds its written answer.
	var errw syncBuffer
	exited := watchedRun(t, "safety-guard", "", &errw)
	wrote, release := make(chan struct{}), make(chan struct{})
	h := func(_ []string, x IO) int { x.Out.Write([]byte(answer)); close(wrote); <-release; return 0 }
	var out syncBuffer
	got := make(chan int, 1)
	go func() { got <- Answer("safety-guard", nil, h, IO{strings.NewReader("{}"), &out, &errw}, nil) }()
	<-wrote
	current.expire()
	close(release)
	if code := <-got; code != 2 || <-exited != 2 || out.String() != "" || !strings.Contains(errw.String(), "did not answer") {
		t.Errorf("expiry first: Answer %d, stdout %q, stderr %q; want 2, nothing and the refusal", code, out.String(), errw.String())
	}

	// The answer first: the expiry after the disarm prints nothing.
	errw = syncBuffer{}
	exited = watchedRun(t, "safety-guard", "", &errw)
	out = syncBuffer{}
	w := current
	if code := Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(answer)); return 0 }, IO{strings.NewReader("{}"), &out, &errw}, nil); code != 0 || out.String() != answer {
		t.Errorf("answer first: %d, %q", code, out.String())
	}
	w.expire()
	select {
	case code := <-exited:
		t.Errorf("exited %d after the answer", code)
	default:
	}
	if errw.String() != "" {
		t.Errorf("answer first: stderr %q", errw.String())
	}

	// Both at once, many times: one winner each time.
	for i := 0; i < 500; i++ {
		errw = syncBuffer{}
		exited = watchedRun(t, "safety-guard", "", &errw)
		out = syncBuffer{}
		w := current
		start := make(chan struct{})
		fired := make(chan struct{})
		go func() { <-start; w.expire(); close(fired) }()
		code := Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(answer)); close(start); return 0 }, IO{strings.NewReader("{}"), &out, &errw}, nil)
		<-fired
		refused := strings.Contains(errw.String(), "did not answer")
		var exit = -1
		select {
		case exit = <-exited:
		default:
		}
		switch {
		case refused && (out.String() != "" || code != 2 || exit != 2):
			t.Fatalf("run %d: the refusal with stdout %q, Answer %d, exit %d", i, out.String(), code, exit)
		case !refused && (out.String() != answer || code != 0 || exit != -1):
			t.Fatalf("run %d: no refusal, stdout %q, Answer %d, exit %d", i, out.String(), code, exit)
		}
	}
}

// A hook that gates nothing answers as it writes: its output is not held.
func TestAnAnswerOfAHookThatGatesNothingIsNotHeld(t *testing.T) {
	var out bytes.Buffer
	if code := Answer("format-edit", nil, func(_ []string, x IO) int { x.Out.Write([]byte("x")); return 3 }, IO{strings.NewReader(""), &out, &bytes.Buffer{}}, nil); code != 3 || out.String() != "x" {
		t.Errorf("%d %q", code, out.String())
	}
}

// T305, A2 of L183: a `.git` that is a link names its target too, found
// without opening anything (a link to a folder, to a `.git` file, to a
// FIFO); a config saved with a byte order mark is read; an include that
// does not exist names nothing.
func TestTheRefusalFollowsALinkedGitAndAConfigWithABOM(t *testing.T) {
	root := t.TempDir()
	write := func(p, text string) {
		must(t, os.MkdirAll(filepath.Dir(p), 0o755))
		must(t, os.WriteFile(p, []byte(text), 0o644))
	}
	inc := filepath.Join(root, "inc", "c")
	write(inc, "")
	// A link to a git folder outside the project, whose config has a BOM.
	real := filepath.Join(root, "real.git")
	write(filepath.Join(real, "config"), "\ufeff[include]\n\tpath = "+inc+"\n\tpath = "+filepath.Join(root, "absent")+"\n")
	a := filepath.Join(root, "a")
	must(t, os.MkdirAll(a, 0o755))
	must(t, os.Symlink(real, filepath.Join(a, ".git")))
	folders(t, a, []string{a, real, inc})
	// A link to a `.git` file elsewhere, naming a git folder by a path
	// relative to the project (as git reads it).
	b := filepath.Join(root, "b")
	must(t, os.MkdirAll(b, 0o755))
	dotfile := filepath.Join(root, "files", "dotgit")
	write(dotfile, "gitdir: ../gd\n")
	must(t, os.Symlink(dotfile, filepath.Join(b, ".git")))
	folders(t, b, []string{b, dotfile, filepath.Join(root, "gd")})
	// A link to a FIFO: named, never opened.
	c := filepath.Join(root, "c")
	must(t, os.MkdirAll(c, 0o755))
	pipe := filepath.Join(root, "pipe")
	must(t, syscall.Mkfifo(pipe, 0o600))
	must(t, os.Symlink(pipe, filepath.Join(c, ".git")))
	folders(t, c, []string{c, pipe})
}

// T305, A1 and A3 of L183: `/` and the home folder are never searched whole,
// and a path whose name holds a control character or a backtick never goes
// into the line (it could not be typed as shown, nor framed in
// backquotes): its nearest folder with a plain name stands for it, or the
// advice says, in words, what it left out.
func TestTheAdviceLeavesOutTheRootTheHomeAndUnusualNames(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	odd := filepath.Join(root, "p", "a\nb`c", "inc")
	cases := []struct {
		paths []string
		want  string
	}{
		{[]string{"/x", "/"}, "`find '/x' " + findTypes + "` (it leaves out `/`, which it would search whole)"},
		{[]string{root, home}, "`find '" + root + "' " + findTypes + "` (it leaves out the home folder, which it would search whole)"},
		{[]string{root + "/q", odd}, "`find '" + root + "/q' '" + root + "/p' " + findTypes + "` (it leaves out a path with a name holding a control character or a backtick, searched through '" + root + "/p')"},
		{[]string{filepath.Join(home, "x\ry")}, "`find . " + findTypes + "` in the project's top folder and in each git folder its `.git` file and git's configuration name (Jhon left out a path with a name holding a control character or a backtick, under the home folder, which it would search whole: look there by hand)"},
		{[]string{home}, "`find . " + findTypes + "` in the project's top folder and in each git folder its `.git` file and git's configuration name (Jhon left out the home folder, which it would search whole)"},
	}
	for _, c := range cases {
		got := FindAdvice(c.paths)
		if got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.paths, got, c.want)
		}
		// The framing: exactly one backquoted command, then words.
		if strings.Count(got, "`")%2 != 0 || strings.ContainsAny(got, "\n\r") {
			t.Errorf("%q: the framing is broken: %q", c.paths, got)
		}
	}
}
