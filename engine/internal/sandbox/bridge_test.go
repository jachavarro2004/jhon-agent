//go:build linux

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// T286 S1: the bridge carries a deploy tool's file that a line of its own
// would run outside the sandbox, and nothing else: one installed first on
// PATH where no sandboxed command may write. A tool not installed, or
// found first in a folder a sandboxed command may write, is not carried;
// with deploy_tools empty, nothing is.
func TestTheBridgeCarriesTheFileALineOfItsOwnRuns(t *testing.T) {
	d := with(machine, disk{
		"/usr/bin": "dir", "/usr/bin/bash": "file", "/usr/bin/aws": "file", "/usr/bin/cdk": "-> /usr/lib/node/cdk",
		"/usr/lib/node": "dir", "/usr/lib/node/cdk": "file",
		"/home/u/project/node_modules/.bin": "dir", "/home/u/project/node_modules/.bin/sam": "file",
	})
	h := host("linux", d, nil)
	in := sample(d)
	in.Path = []string{"/home/u/project/node_modules/.bin", "/usr/bin"}
	in.DeployTools = []string{"aws", "cdk", "sam", "terraform"}
	want := []BridgeTool{{"aws", "/usr/bin/aws", "/usr/bin/aws"}, {"cdk", "/usr/bin/cdk", "/usr/lib/node/cdk"}}
	if got := BridgeTools(h, in); !slices.Equal(got, want) {
		t.Errorf("BridgeTools = %+v; want %+v (sam only in a writable folder, terraform not installed)", got, want)
	}
	in.DeployTools = nil
	if got := BridgeTools(h, in); got != nil {
		t.Errorf("deploy_tools empty: BridgeTools = %+v; want nil", got)
	}
	in.DeployTools, in.Path = []string{"aws"}, []string{"bin", "/usr/bin"}
	if got := BridgeTools(h, in); got != nil {
		t.Errorf("a relative PATH folder: BridgeTools = %+v; want nil, as a line of its own runs inside then", got)
	}
}

// T286 S1: a sandbox with no bridge has the arguments it had before the
// bridge; one with a bridge shows its folder read-only and the shim over
// each tool's real file, after every other mount.
func TestTheBridgesBindsComeLastAndOnlyWithABridge(t *testing.T) {
	d := with(machine, disk{"/usr/bin": "dir", "/usr/bin/aws": "file"})
	in := sample(d)
	before := Args(in)
	in.DeployTools = []string{"aws"}
	if got := Args(in); !slices.Equal(got, before) {
		t.Fatalf("deploy_tools alone changed the arguments:\n%q\nwant\n%q", got, before)
	}
	in.Bridge = &BridgeView{Folder: "/run/user/1000/jhon-bridge/7-9", Tools: []BridgeTool{{"aws", "/usr/bin/aws", "/usr/bin/aws"}}}
	got := Args(in)
	binds := []string{"--ro-bind", "/run/user/1000/jhon-bridge/7-9", "/run/user/1000/jhon-bridge/7-9", "--ro-bind", "/run/user/1000/jhon-bridge/7-9/bin/aws", "/usr/bin/aws"}
	// The environment's options open with the first --unsetenv or --setenv.
	env := func(args []string) int {
		return slices.IndexFunc(args, func(a string) bool { return a == "--unsetenv" || a == "--setenv" })
	}
	if i := env(before); i < 0 || len(got) != len(before)+len(binds) || !slices.Equal(got[:i], before[:i]) || !slices.Equal(got[i:i+len(binds)], binds) || !slices.Equal(got[i+len(binds):], before[i:]) {
		t.Errorf("with a bridge:\n%q\nwant the arguments before it with\n%q\nbefore the environment", got, binds)
	}
}

func TestTheShimHandsTheCallToTheBridge(t *testing.T) {
	got := BridgeShim("/opt/it's/jhon", "/run/user/1000/jhon-bridge/7-9/sock", "aws")
	want := "#!/bin/sh\nexec '/opt/it'\\''s/jhon' sandbox bridge-call --socket '/run/user/1000/jhon-bridge/7-9/sock' -- 'aws' \"$@\"\n"
	if got != want {
		t.Errorf("BridgeShim = %q; want %q", got, want)
	}
}

func TestACallerMustDescendFromTheRunsBubblewrap(t *testing.T) {
	parents := map[int]int{40: 30, 30: 20, 20: 10, 10: 1, 50: 1}
	parent := func(p int) (int, bool) { q, ok := parents[p]; return q, ok }
	for _, c := range []struct {
		pid, root int
		want      bool
	}{
		{40, 20, true}, {30, 20, true}, {20, 20, false}, {50, 20, false}, {40, 1, false}, {99, 20, false}, {10, 20, false},
	} {
		if got := descends(c.pid, c.root, parent); got != c.want {
			t.Errorf("descends(%d, %d) = %v; want %v", c.pid, c.root, got, c.want)
		}
	}
}

func TestTheBridgesNoteSaysWhatRanAndWhatWasRefused(t *testing.T) {
	const deploy = "aws ran in the sandbox, not outside it: the line also runs tail, and aws runs outside the sandbox only on a line of its own; fix: run it alone, as in aws s3 ls"
	for _, c := range []struct {
		name   string
		end    BridgeEnd
		deploy string
		want   string
	}{
		{"nothing", BridgeEnd{}, "", ""},
		{"the deploy note alone", BridgeEnd{}, deploy, deploy},
		{"a script, two tools", BridgeEnd{Ran: []string{"aws", "cdk"}, Counts: map[string]int{"aws": 3, "cdk": 1}}, "",
			"aws and cdk ran in the sandbox, not outside it (through Jhon's bridge: aws 3 calls and cdk 1 call, each in a sandbox of its own, without the owner's cloud credentials): a script or program the line runs called them, and aws and cdk run outside the sandbox only on a line of their own; fix: run the script in your own terminal, or each of its aws and cdk lines alone"},
		{"one note with the line's", BridgeEnd{Ran: []string{"aws"}, Counts: map[string]int{"aws": 1}, Refused: []string{"terraform plan: no; fix: x"}}, deploy,
			"aws ran in the sandbox, not outside it (through Jhon's bridge: 1 call, in a sandbox of its own, without the owner's cloud credentials): the line also runs tail, and aws runs outside the sandbox only on a line of its own; fix: run it alone, as in aws s3 ls; the bridge refused 1 call: terraform plan: no; fix: x"},
		{"another tool than the line's", BridgeEnd{Ran: []string{"cdk"}, Counts: map[string]int{"cdk": 2}}, deploy,
			"aws ran in the sandbox, not outside it (through Jhon's bridge: cdk 2 calls, each in a sandbox of its own, without the owner's cloud credentials): the line also runs tail, and aws runs outside the sandbox only on a line of its own; fix: run it alone, as in aws s3 ls"},
		{"covered, noted", BridgeEnd{Ran: []string{"aws"}, Counts: map[string]int{"aws": 1}, Covered: []string{"aws s3 rm (the owner's yes to the line)"}, Noted: []string{"note (not a refusal; the call ran): allowed by yolo"}}, deploy,
			"aws ran in the sandbox, not outside it (through Jhon's bridge: 1 call, in a sandbox of its own, without the owner's cloud credentials): the line also runs tail, and aws runs outside the sandbox only on a line of its own; fix: run it alone, as in aws s3 ls; the line's own judgement covers aws s3 rm (the owner's yes to the line); the guards' notes on those calls: allowed by yolo"},
		{"refused only", BridgeEnd{Refused: []string{"a: b; fix: c", "d: e; fix: f"}}, "", "the bridge refused 2 calls: a: b; fix: c; d: e; fix: f"},
	} {
		if got := BridgeNote(c.end, c.deploy); got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", c.name, got, c.want)
		}
	}
}

// T286 S2 item 3: what the record keeps of a call is its subcommand (two
// words for aws, az and gcloud, one for the rest) and its options' names:
// never an argument after them, which may hold a value.
func TestTheBridgesRecordKeepsTheSubcommandAndTheOptionsNames(t *testing.T) {
	for _, c := range []struct {
		tool string
		args []string
		want string
	}{
		{"aws", []string{"s3", "cp", "a", "s3://b/", "--profile", "p"}, "s3 cp --profile"},
		{"aws", []string{"--region", "x", "s3", "ls"}, "--region"},
		{"cdk", []string{"deploy", "prod-stack", "--require-approval", "never"}, "deploy --require-approval"},
		{"sam", []string{"deploy", "--stack-name=s"}, "deploy --stack-name"},
		{"terraform", []string{"apply", "plan.out", "--", "-x"}, "apply"},
		{"aws", []string{"s3", "/home/u/secret", "--x"}, "s3 --x"},
		{"cdk", []string{"Deploy"}, ""},
	} {
		if got := strings.Join(BridgeAuditWords(c.tool, c.args), " "); got != c.want {
			t.Errorf("%s %q: %q; want %q", c.tool, c.args, got, c.want)
		}
	}
}

// T286 S2 item 1: the calls a line writes are its calls of a tool by its
// name (or its absolute path), every word passed as written; a word the
// shell changes, a wrapper and a script are not the line's.
func TestTheCallsALineWrites(t *testing.T) {
	tools := []string{"aws", "cdk"}
	got := WrittenCalls(`cd infra && cdk deploy 'my stack' | cat; x=$(aws sts get-caller-identity); /usr/bin/aws s3 rm "s3://b/x" --recursive; aws s3 ls $B; aws s3 ls x*; aws s3 ls ~/x; aws s3 ls {a,b}; aws s3 ls a\ b; command aws s3 ls; sh deploy.sh; terraform plan`, tools)
	want := [][]string{{"cdk", "deploy", "my stack"}, {"aws", "sts", "get-caller-identity"}, {"aws", "s3", "rm", "s3://b/x", "--recursive"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("WrittenCalls = %q; want %q", got, want)
	}
	if !Written(BridgeCall{Tool: "aws", Args: []string{"s3", "rm", "s3://b/x", "--recursive"}}, got) || Written(BridgeCall{Tool: "aws", Args: []string{"s3", "rm", "s3://b/y", "--recursive"}}, got) {
		t.Error("Written does not match a call by its tool and its arguments")
	}
	if WrittenCalls("aws s3 ls", nil) != nil || WrittenCalls("aws 's3", tools) != nil {
		t.Error("no tools, or a line that does not parse, writes no call")
	}
}

// S11: every refusal of the bridge's own names its fix.
func TestEveryRefusalOfTheBridgeNamesItsFix(t *testing.T) {
	tools := []BridgeTool{{"aws", "/usr/bin/aws", "/usr/bin/aws"}}
	for _, why := range []string{callProblem(BridgeCall{Tool: "terraform", Cwd: "/x"}, tools), callProblem(BridgeCall{Tool: "aws", Cwd: "x"}, tools)} {
		if !strings.Contains(why, "; fix: ") {
			t.Errorf("%q names no fix", why)
		}
	}
}

// bridgeBox is a bridge served in a scratch runtime dir that starts each
// call's tool directly, with no bubblewrap: the channel's rules hold the
// same on a machine where the sandbox cannot run. ran records each call
// started.
type bridgeBox struct {
	b    *Bridge
	tool string
	ran  chan BridgeCall
}

// newBridgeBox is the box of a bridge whose run's bubblewrap is root. Its
// callers, this test's own processes, are taken for processes of another
// PID namespace than the bridge's, as a sandbox's are (fakeNamespaces).
func newBridgeBox(t *testing.T, root int) bridgeBox {
	t.Helper()
	return newBridgeBoxIn(t, root, fakeNamespaces)
}

// fakeNamespaces gives this process one PID namespace and every other
// process another one.
func fakeNamespaces(pid int) (uint64, bool) {
	if pid == os.Getpid() {
		return 1, true
	}
	return 2, true
}

// newBridgeBoxIn is newBridgeBox with the PID namespaces read by ns.
func newBridgeBoxIn(t *testing.T, root int, ns func(pid int) (uint64, bool)) bridgeBox {
	t.Helper()
	// A short folder: a socket's path holds at most 107 bytes.
	dir, err := os.MkdirTemp("/tmp", "jb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	tool := filepath.Join(dir, "aws")
	script := "#!/bin/sh\ncase \"$1\" in\nexit) exit \"$2\" ;;\ncat) cat ;;\nboth) printf out; printf err >&2 ;;\nterm) kill -TERM $$ ;;\nsleep) echo $$ > \"$2\"; exec sleep 30 ;;\nwhere) pwd ;;\nesac\n"
	if err := os.WriteFile(tool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	runtime := filepath.Join(dir, "run")
	if err := os.Mkdir(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	in := Input{RuntimeDir: runtime}
	ran := make(chan BridgeCall, 8)
	start := func(call BridgeCall) (*exec.Cmd, func(), string) {
		ran <- call
		cmd := exec.Command(call.File, call.Args...)
		cmd.Dir, cmd.Env = call.Cwd, call.Env
		return cmd, func() {}, ""
	}
	b, err := NewBridge(in, []BridgeTool{{"aws", tool, tool}}, "/unused", start, nil)
	if err != nil || b == nil {
		t.Fatalf("NewBridge: %v, %v", b, err)
	}
	t.Cleanup(b.Close)
	// Before SetRoot, which every call waits for.
	b.pidNamespace = ns
	b.SetRoot(root)
	return bridgeBox{b, tool, ran}
}

// T286 S1 (L49: the peer is checked by its pidfd and its PID namespace): a
// process the run's bubblewrap started lives in the sandbox's PID
// namespace; a caller in the run's own namespace is no process of its
// sandbox, though it descends from the root, and is refused, nothing run.
func TestACallerInTheRunsOwnPIDNamespaceIsRefused(t *testing.T) {
	x := newBridgeBoxIn(t, os.Getpid(), pidNamespace)
	cmd, out, errs := x.call(t, t.TempDir(), "", "aws", "exit", "0")
	code, _ := exitOf(cmd.Run())
	if want := "jhon sandbox: the bridge refused aws exit: it came from a process outside this run's sandbox (its PID namespace is the run's own); fix: call aws from the command this run started\n"; code != 126 || out.String() != "" || errs.String() != want {
		t.Errorf("a caller in the run's namespace: exit %d, stdout %q, stderr %q; want 126 and %q", code, out, errs, want)
	}
	select {
	case c := <-x.ran:
		t.Errorf("its call ran: %s %q", c.Tool, c.Args)
	default:
	}
	if a, ok := pidNamespace(os.Getpid()); !ok || a == 0 {
		t.Errorf("this process's PID namespace cannot be read: %d, %v", a, ok)
	}
}

// T286 S1 with T287's rule (L64, L74): a call's own sandbox is the run's
// view: the files the cloud tools' *_FILE variables name are hidden there
// as in the run's, a relative one read from the run's folder though the
// call runs in another; it shows no bridge; and it unsets no variable, as
// its program gets the call's environment, the script's, from which the
// run's sandbox already unset the owner's credentials: a value the script
// sets itself (a local endpoint's test key) reaches the tool as it would
// a tool run in the script's sandbox. The run's Input is left as it was.
func TestTheToolsSandboxIsTheRunsViewInTheCallsFolder(t *testing.T) {
	in := sample(with(machine, disk{"/home/u/project/aws.conf": "file", "/home/u/project/sub": "dir", "/home/u/keys": "dir", "/home/u/keys/team.ini": "file", "/usr/bin": "dir", "/usr/bin/aws": "file"}))
	in.Env["AWS_CONFIG_FILE"] = "aws.conf"
	in.Env["AWS_SHARED_CREDENTIALS_FILE"] = "/home/u/keys/team.ini"
	in.Env["AWS_SECRET_ACCESS_KEY"] = "FAKE-example"
	in.DeployTools = []string{"aws"}
	in.Bridge = &BridgeView{Folder: "/run/user/1000/jhon-bridge/7-9", Tools: []BridgeTool{{"aws", "/usr/bin/aws", "/usr/bin/aws"}}}
	run := strings.Join(Args(in), " ")
	tool := toolInput(in, BridgeCall{Tool: "aws", Cwd: "/home/u/project/sub"})
	got := Args(tool)
	// What it must equal: the run's view with no bridge, in the call's
	// folder, the relative file named as the run read it, and no --unsetenv.
	want := in
	want.Bridge, want.Cwd, want.Env = nil, "/home/u/project/sub", map[string]string{}
	for k, v := range in.Env {
		want.Env[k] = v
	}
	want.Env["AWS_CONFIG_FILE"] = "/home/u/project/aws.conf"
	var same []string
	for i, args := 0, Args(want); i < len(args); i++ {
		if args[i] == "--unsetenv" {
			i++
			continue
		}
		same = append(same, args[i])
	}
	if !slices.Equal(got, same) {
		t.Errorf("the tool's sandbox:\n%q\nwant the run's view in the call's folder:\n%q", got, same)
	}
	for _, f := range []string{"/home/u/project/aws.conf", "/home/u/keys/team.ini"} {
		if s := strings.Join(got, " "); !strings.Contains(s, " --ro-bind /dev/null "+f+" ") || !strings.Contains(run, " --ro-bind /dev/null "+f+" ") {
			t.Errorf("%s is not hidden in both sandboxes:\nrun: %s\ntool: %s", f, run, s)
		}
	}
	if !strings.Contains(run, " --unsetenv AWS_SECRET_ACCESS_KEY ") {
		t.Errorf("the run's sandbox no longer unsets the owner's key:\n%s", run)
	}
	if in.Env["AWS_CONFIG_FILE"] != "aws.conf" || in.Bridge == nil || in.Cwd != "/home/u/project" {
		t.Errorf("the run's Input changed: AWS_CONFIG_FILE %q, bridge %v, cwd %q", in.Env["AWS_CONFIG_FILE"], in.Bridge, in.Cwd)
	}
}

// T286 S1 with T287's rule: the bridge's judge refuses, in every mode, an
// argument that reaches a file a cloud tool's *_FILE variable of the
// owner's names (the file the sandbox hides), by its path as the run reads
// it (a relative value from the run's folder), from the call's folder,
// through a link, after an option's = and behind file://, fileb:// or @.
// The folder that holds it passes: the tool's sandbox shows the file
// empty, as the script's does.
func TestTheBridgeRefusesAFileACloudVariableNames(t *testing.T) {
	in := sample(with(machine, disk{"/home/u/project/aws.conf": "file", "/home/u/project/sub": "dir", "/home/u/keys": "dir", "/home/u/keys/team.ini": "file",
		"/home/u/project/team-link": "-> /home/u/keys/team.ini", "/home/u/project/dist": "dir", "/home/u/project/dist/index.html": "file"}))
	in.Env["AWS_CONFIG_FILE"] = "aws.conf"
	in.Env["AWS_SHARED_CREDENTIALS_FILE"] = "/home/u/keys/team.ini"
	for _, c := range []struct {
		cwd, arg, file, variable string
	}{
		{"/home/u/project", "aws.conf", "/home/u/project/aws.conf", "AWS_CONFIG_FILE"},
		{"/home/u/project/sub", "../aws.conf", "/home/u/project/aws.conf", "AWS_CONFIG_FILE"},
		{"/home/u/project/sub", "/home/u/project/aws.conf", "/home/u/project/aws.conf", "AWS_CONFIG_FILE"},
		{"/home/u/project", "/home/u/keys/team.ini", "/home/u/keys/team.ini", "AWS_SHARED_CREDENTIALS_FILE"},
		{"/home/u/project", "team-link", "/home/u/project/team-link", "AWS_SHARED_CREDENTIALS_FILE"},
		{"/home/u/project", "--cli-input-json=file:///home/u/keys/team.ini", "/home/u/keys/team.ini", "AWS_SHARED_CREDENTIALS_FILE"},
		{"/home/u/project", "fileb://team-link", "/home/u/project/team-link", "AWS_SHARED_CREDENTIALS_FILE"},
		{"/home/u/project/sub", "@../aws.conf", "/home/u/project/aws.conf", "AWS_CONFIG_FILE"},
	} {
		call := BridgeCall{Tool: "aws", Args: []string{"s3", "cp", c.arg, "s3://bucket/"}, Cwd: c.cwd}
		want := "its argument " + strconv.Quote(c.arg) + " reaches " + c.file + ", the file " + c.variable + " names, which holds credentials and the sandbox hides: the owner's alone, no call through the bridge reads it, in any mode; fix: leave that file out of the call; if the work needs a value from it, ask the owner"
		if got := BridgeCredentialsReach(in, call); got != want {
			t.Errorf("%s in %s:\n%q\nwant\n%q", c.arg, c.cwd, got, want)
		}
	}
	for _, arg := range []string{"dist/index.html", "/home/u/keys", "aws.conf.bak", "s3://bucket/aws.conf"} {
		if got := BridgeCredentialsReach(in, BridgeCall{Tool: "aws", Args: []string{"s3", "cp", arg, "s3://bucket/"}, Cwd: "/home/u/project"}); got != "" {
			t.Errorf("%s: %q; want it passed", arg, got)
		}
	}
}

// call runs `jhon sandbox bridge-call` for tool and args as a process of
// this test's (TestMain), in dir, with stdin, as inside the sandbox.
func (x bridgeBox) call(t *testing.T, dir, stdin, tool string, args ...string) (*exec.Cmd, *strings.Builder, *strings.Builder) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, append([]string{"sandbox", "bridge-call", "--socket", x.b.View().Socket(), "--", tool}, args...)...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), InsideVariable+"=1")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	return cmd, &out, &errs
}

func exitOf(err error) (code int, signal syscall.Signal) {
	if e, ok := err.(*exec.ExitError); ok {
		if ws, ok := e.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return -1, ws.Signal()
		}
		return e.ExitCode(), 0
	}
	return 0, 0
}

// T286 S1, with no bubblewrap: a call's exit code, its output on stdout
// and stderr, its input and its folder pass through; a tool a signal ends
// ends the shim with the same signal.
func TestTheBridgeCarriesACallWithoutBubblewrap(t *testing.T) {
	x := newBridgeBox(t, os.Getpid())
	dir := t.TempDir()
	for _, c := range []struct {
		args            []string
		stdin, out, err string
		code            int
	}{
		{[]string{"exit", "0"}, "", "", "", 0},
		{[]string{"exit", "3"}, "", "", "", 3},
		{[]string{"exit", "255"}, "", "", "", 255},
		{[]string{"both"}, "", "out", "err", 0},
		{[]string{"cat"}, "piped\n", "piped\n", "", 0},
		{[]string{"where"}, "", dir + "\n", "", 0},
	} {
		cmd, out, errs := x.call(t, dir, c.stdin, "aws", c.args...)
		code, _ := exitOf(cmd.Run())
		if code != c.code || out.String() != c.out || errs.String() != c.err {
			t.Errorf("aws %q: exit %d, stdout %q, stderr %q; want %d, %q, %q", c.args, code, out, errs, c.code, c.out, c.err)
		}
	}
	cmd, _, errs := x.call(t, dir, "", "aws", "term")
	if code, sig := exitOf(cmd.Run()); sig != syscall.SIGTERM {
		t.Errorf("a tool SIGTERM ended: the shim exited %d, signal %v, stderr %q; want it ended by SIGTERM", code, sig, errs)
	}
	if got := x.b.Note(); !strings.HasPrefix(got, "aws ran in the sandbox, not outside it (through Jhon's bridge: 7 calls, each in a sandbox of its own") {
		t.Errorf("note %q; want 7 calls", got)
	}
	// A run whose own line ends with its deploy note (T285) ends with one
	// note, the two as one.
	if got, want := x.b.EndNote(""), x.b.Note(); got != want {
		t.Errorf("EndNote(\"\") %q; want Note's %q", got, want)
	}
	if got, want := x.b.EndNote("aws ran in the sandbox, not outside it: x; fix: y"), "aws ran in the sandbox, not outside it (through Jhon's bridge: 7 calls, each in a sandbox of its own, without the owner's cloud credentials): x; fix: y"; got != want {
		t.Errorf("EndNote with the line's note %q; want %q", got, want)
	}
}

// T286 S1, with no bubblewrap: a tool the bridge does not carry, and a
// caller that its run did not start, are refused with why, and nothing
// runs; outside the sandbox the shim runs nothing.
func TestTheBridgeRefusesWhatItDoesNotCarry(t *testing.T) {
	x := newBridgeBox(t, os.Getpid())
	cmd, out, errs := x.call(t, t.TempDir(), "", "terraform", "plan")
	code, _ := exitOf(cmd.Run())
	if want := "jhon sandbox: the bridge refused terraform plan: \"terraform\" is not one of the deploy tools this bridge carries (aws); fix: run terraform itself: only the tools of sandbox.deploy_tools go through the bridge\n"; code != 126 || out.String() != "" || errs.String() != want {
		t.Errorf("terraform: exit %d, stdout %q, stderr %q; want 126 and %q", code, out, errs, want)
	}
	sleeper := exec.Command("sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	defer sleeper.Process.Kill()
	other := newBridgeBox(t, sleeper.Process.Pid)
	cmd, out, errs = other.call(t, t.TempDir(), "", "aws", "exit", "0")
	code, _ = exitOf(cmd.Run())
	if want := "jhon sandbox: the bridge refused aws exit: it came from a process outside this run's sandbox; fix: call aws from the command this run started\n"; code != 126 || out.String() != "" || errs.String() != want {
		t.Errorf("an outsider: exit %d, stdout %q, stderr %q; want 126 and %q", code, out, errs, want)
	}
	select {
	case c := <-other.ran:
		t.Errorf("an outsider's call ran: %+v", c)
	default:
	}
	if got := other.b.Note(); !strings.Contains(got, "the bridge refused 1 call: aws exit: it came from a process outside this run's sandbox; fix: ") {
		t.Errorf("note %q; want the refusal", got)
	}
	cmd, _, errs = x.call(t, t.TempDir(), "", "aws", "exit", "0")
	cmd.Env = slices.DeleteFunc(cmd.Env, func(kv string) bool { return strings.HasPrefix(kv, InsideVariable+"=") })
	code, _ = exitOf(cmd.Run())
	if want := "jhon sandbox: the bridge did not run aws: bridge-call runs only inside Jhon's sandbox, where it carries a deploy tool's call; fix: outside it, run aws itself\n"; code != 126 || errs.String() != want {
		t.Errorf("outside the sandbox: exit %d, stderr %q; want 126 and %q", code, errs, want)
	}
}

// T286 S1, with no bubblewrap: the shim ended ends its tool, a signal it
// gets reaches the tool, and the bridge closed kills what still runs and
// leaves no folder.
func TestTheBridgesToolEndsWithItsShimAndItsRun(t *testing.T) {
	x := newBridgeBox(t, os.Getpid())
	gone := func(pidFile string) bool {
		var pid int
		for range 100 {
			if data, err := os.ReadFile(pidFile); err == nil && len(data) > 0 {
				pid = atoi(strings.TrimSpace(string(data)))
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if pid == 0 {
			t.Fatalf("the tool never started (%s)", pidFile)
		}
		for range 100 {
			if syscall.Kill(pid, 0) != nil {
				return true
			}
			time.Sleep(20 * time.Millisecond)
		}
		return false
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		pidFile := filepath.Join(t.TempDir(), "pid")
		cmd, _, _ := x.call(t, t.TempDir(), "", "aws", "sleep", pidFile)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() {
			for range 100 {
				if _, err := os.Stat(pidFile); err == nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			cmd.Process.Signal(sig)
		}()
		_, got := exitOf(cmd.Wait())
		if got != sig || !gone(pidFile) {
			t.Errorf("the shim given %v: ended by %v, tool gone %v; want %v and gone", sig, got, gone(pidFile), sig)
		}
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd, _, _ := x.call(t, t.TempDir(), "", "aws", "sleep", pidFile)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if _, err := os.Stat(pidFile); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	x.b.Close()
	cmd.Wait()
	if !gone(pidFile) {
		t.Error("the bridge closed: its tool still runs")
	}
	if _, err := os.Stat(x.b.View().Folder); !os.IsNotExist(err) {
		t.Errorf("the bridge closed: its folder is still there (%v)", err)
	}
}

// T286 S1: a run's bridge folder that its run left (killed before its
// end) is removed by the next bridge; a live one's is not.
func TestABridgeRemovesTheFoldersOfGoneRuns(t *testing.T) {
	runtime := t.TempDir()
	root := filepath.Join(runtime, "jhon-bridge")
	gone := filepath.Join(root, "999999999-1")
	live := filepath.Join(root, itoa(os.Getpid())+"-"+uitoa(processStart(os.Getpid())))
	for _, d := range []string{gone, live + "-x", filepath.Join(live, "bin")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	removeGoneBridges(root)
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Errorf("a gone run's folder is still there (%v)", err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Errorf("a live run's folder was removed (%v)", err)
	}
}

// T286 S1: no tool, or no runtime dir, sets up nothing.
func TestNoToolMakesNoBridge(t *testing.T) {
	runtime := t.TempDir()
	if b, err := NewBridge(Input{RuntimeDir: runtime}, nil, "/unused", nil, nil); b != nil || err != nil {
		t.Errorf("no tool: %v, %v; want none", b, err)
	}
	if b, err := NewBridge(Input{RuntimeDir: filepath.Join(runtime, "none")}, []BridgeTool{{"aws", "/x", "/x"}}, "/unused", nil, nil); b != nil || err != nil {
		t.Errorf("no runtime dir: %v, %v; want none", b, err)
	}
	if entries, _ := os.ReadDir(runtime); len(entries) != 0 {
		t.Errorf("the runtime dir holds %d entries; want none", len(entries))
	}
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func itoa(n int) string { return uitoa(uint64(n)) }

func uitoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
