// T286 S1 (odd/tasks/phase2-guards.md L48-L50): inside the sandbox each
// program of sandbox.deploy_tools that a line of its own runs outside is
// Jhon's bridge, which runs it in a sandbox of its own with the same view.
// These tests never run a real aws: the one on PATH is a fake, in a folder
// outside every folder a sandboxed command may write, as a line of its own
// requires.
package sandbox

import (
	"bufio"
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

// bridgeAWS is a fake aws for the bridge: where it runs, what it got, and
// what it is asked to do.
const bridgeAWS = `#!/bin/sh
case "$1" in
where) echo "pidns=$(readlink /proc/self/ns/pid) inside=$JHON_IN_SANDBOX cwd=$(pwd)" ;;
exit) exit "$2" ;;
cat) cat ;;
both) printf to-out; printf to-err >&2 ;;
write) ( : > "$2" ) 2>/dev/null && echo wrote || echo write-refused ;;
beat) while :; do date +%s%N > "$2"; sleep 0.1; done ;;
s3|cloudformation|ec2) [ "$2" = ls ] || [ "$2" = describe-stacks ] || echo "ran $*" >> ran.log ;;
var) eval "echo \${$2-none}" ;;
peek) cat "$PEEK" | wc -c ;;
esac
`

// bridged is a box whose sandbox.deploy_tools lists tools, with the fake
// aws first on PATH.
func bridged(t *testing.T, tools string) box {
	t.Helper()
	b := newBox(t)
	bin := filepath.Join(b.base, "tools")
	support.Write(t, bin, map[string]string{"aws": bridgeAWS})
	if err := os.Chmod(filepath.Join(bin, "aws"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, kv := range b.env {
		if path, ok := strings.CutPrefix(kv, "PATH="); ok {
			b.env[i] = "PATH=" + bin + ":" + path
		}
	}
	list := ""
	for _, name := range strings.Split(tools, ",") {
		if name != "" {
			list += strconv.Quote(name) + ", "
		}
	}
	b.settings(t, "schema = 1\n\n[sandbox]\ndeploy_tools = ["+strings.TrimSuffix(list, ", ")+"]\n")
	return b
}

// bridgeNoteOf is the run's end note that says what went through the
// bridge (S2: one note with the line's deploy note), "" when there is none;
// a call's own refusal, `jhon sandbox: the bridge refused …`, is not it.
func bridgeNoteOf(stderr string) string {
	for _, l := range strings.Split(stderr, "\n") {
		if !strings.HasPrefix(l, "jhon sandbox: ") && (strings.Contains(l, "through Jhon's bridge") || strings.Contains(l, "the bridge refused ")) {
			return l
		}
	}
	return ""
}

// T286 S1: a script's aws runs through the bridge, called by its name, by
// its path, from Python's subprocess and from node's spawn: in a sandbox of
// its own (another PID namespace, inside Jhon's sandbox, where a write
// outside fails), in the script's folder, with its exit code, output and
// input; the run ends with the bridge's note.
func TestAScriptsDeployToolRunsThroughTheBridge(t *testing.T) {
	b := bridged(t, "aws")
	outside := filepath.Join(b.base, "outside.txt")
	script := `echo "script pidns=$(readlink /proc/self/ns/pid)"
aws where
aws exit 3; echo "rc=$?"
aws exit 255; echo "rc=$?"
echo piped | aws cat
aws both 2>&1; echo
"$(command -v aws)" where
aws write ` + outside + `
python3 -I -c 'import subprocess,sys; sys.exit(subprocess.run(["aws","exit","4"]).returncode)'; echo "python rc=$?"
`
	// A script of the project's, as the owner's deploy script: the line
	// that runs it names no deploy tool, so it has no deploy note of its own.
	support.Write(t, b.proj, map[string]string{"deploy.sh": script})
	r := b.sh(t, b.proj, "", "sh deploy.sh")
	lines := strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
	if r.Code != 0 || len(lines) != 9 {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 0 and 9 lines", r.Code, r.Stdout, r.Stderr)
	}
	script0, _ := strings.CutPrefix(lines[0], "script ")
	want := []string{"", "rc=3", "rc=255", "piped", "to-outto-err", "", "write-refused", "python rc=4"}
	for i, w := range want {
		l := lines[i+1]
		switch i {
		case 0, 5:
			if !strings.HasPrefix(l, "pidns=") || strings.Contains(l, script0) || !strings.HasSuffix(l, " inside=1 cwd="+b.proj) {
				t.Errorf("line %d %q; want aws in another PID namespace than the script's (%s), inside Jhon's sandbox, in %s", i+2, l, script0, b.proj)
			}
		default:
			if l != w {
				t.Errorf("line %d %q; want %q", i+2, l, w)
			}
		}
	}
	if exists(outside) {
		t.Error("aws wrote outside the sandbox's writable folders")
	}
	if got := bridgeNoteOf(r.Stderr); !strings.HasPrefix(got, "aws ran in the sandbox, not outside it (through Jhon's bridge: 8 calls, each in a sandbox of its own") || strings.Count(r.Stderr, "through Jhon's bridge") != 1 {
		t.Errorf("stderr %q; want one bridge note, 8 runs", r.Stderr)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Log("node is not on PATH: its spawn is not checked")
		return
	}
	r = b.sh(t, b.proj, "", node+` -e 'process.exit(require("child_process").spawnSync("aws",["exit","5"],{stdio:"inherit"}).status)'; echo "node rc=$?"`)
	if r.Stdout != "node rc=5\n" {
		t.Errorf("node's spawn: stdout %q, stderr %q; want node rc=5", r.Stdout, r.Stderr)
	}
}

// T286 S1: a run with no tool the bridge carries sets up nothing: with
// deploy_tools empty, and with a listed tool that is not installed,
// bubblewrap gets the same arguments, none of them the bridge's, and no
// bridge folder is made.
func TestNoToolToCarrySetsUpNoBridge(t *testing.T) {
	logged := func(tools string) []string {
		b := bridged(t, tools)
		real, err := exec.LookPath("bwrap")
		if err != nil {
			t.Skip("skipped: no bwrap on PATH")
		}
		bin := filepath.Join(b.base, "bwrap-bin")
		log := filepath.Join(b.base, "bwrap.log")
		support.Write(t, bin, map[string]string{"bwrap": "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done >> " + log + "\necho --end-- >> " + log + "\nexec " + real + " \"$@\"\n"})
		if err := os.Chmod(filepath.Join(bin, "bwrap"), 0o755); err != nil {
			t.Fatal(err)
		}
		env := append([]string{}, b.env...)
		for i, kv := range env {
			if path, ok := strings.CutPrefix(kv, "PATH="); ok {
				env[i] = "PATH=" + bin + ":" + path
			}
		}
		r := support.Jhon(t, b.proj, env, "sandbox", "run", "--", "sh", "-c", "grep -c jhon-brid[g]e /proc/self/mountinfo; true")
		if r.Code != 0 || r.Stdout != "0\n" {
			t.Errorf("deploy_tools %q: exit %d, stdout %q, stderr %q; want no bridge mount", tools, r.Code, r.Stdout, r.Stderr)
		}
		data, _ := os.ReadFile(log)
		var run []string
		for _, call := range strings.Split(string(data), "--end--\n") {
			if strings.Contains(call, "\nenter\n") {
				run = strings.Split(strings.ReplaceAll(call, b.base, "<base>"), "\n")
			}
		}
		if run == nil || strings.Contains(strings.Join(run, " "), "jhon-bridge") {
			t.Errorf("deploy_tools %q: bubblewrap's arguments %q; want a run with no bridge", tools, run)
		}
		return run
	}
	empty, absent := logged(""), logged("jhon-test-absent-tool")
	if strings.Join(empty, "\n") != strings.Join(absent, "\n") {
		t.Errorf("a listed tool that is not installed changed bubblewrap's arguments:\n%q\nwant\n%q", absent, empty)
	}
}

// T286 S1: a run started by hand on a terminal becomes bubblewrap, as
// before, and has no bridge.
func TestARunOnATerminalHasNoBridge(t *testing.T) {
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("skipped: no script(1) on PATH to give the run a terminal")
	}
	b := bridged(t, "aws")
	cmd := exec.Command(script, "-qec", support.Bin(t)+" sandbox run -- sh -c 'grep -c jhon-brid[g]e /proc/self/mountinfo; aws where'", "/dev/null")
	cmd.Dir, cmd.Env = b.proj, b.env
	out, _ := cmd.CombinedOutput()
	got := strings.ReplaceAll(string(out), "\r", "")
	first, rest, _ := strings.Cut(got, "\n")
	if first != "0" || !strings.Contains(rest, "pidns=") || strings.Contains(rest, "through Jhon's bridge") {
		t.Errorf("on a terminal: %q; want no bridge mount and no bridge note", got)
	}
}

// T286 S1: the tool ends with its shim, by a signal the shim gets or by
// the shim killed, and the script sees the signal.
func TestTheBridgesToolEndsWithItsShim(t *testing.T) {
	b := bridged(t, "aws")
	for _, sig := range []string{"TERM", "KILL"} {
		script := `aws beat hb & p=$!
for i in $(seq 1 50); do [ -s hb ] && break; sleep 0.1; done
kill -` + sig + ` $p; wait $p; echo "rc=$?"
sleep 0.3; s1=$(cat hb); sleep 0.5; s2=$(cat hb)
[ "$s1" = "$s2" ] && echo stopped || echo still-beating
`
		r := b.sh(t, b.proj, "", script)
		code := "143"
		if sig == "KILL" {
			code = "137"
		}
		if r.Stdout != "rc="+code+"\nstopped\n" {
			t.Errorf("SIGTERM the shim: stdout %q, stderr %q; want rc=%s and the tool stopped", r.Stdout, r.Stderr, code)
		}
		os.Remove(filepath.Join(b.proj, "hb"))
	}
}

// T286 S1: a run killed leaves no tool running, and the next run removes
// the folder it left.
func TestAKilledRunLeavesNoBridgedToolRunning(t *testing.T) {
	b := bridged(t, "aws")
	hb := filepath.Join(b.proj, "hb")
	cmd := exec.Command(support.Bin(t), "sandbox", "run", "--", "sh", "-c", "aws beat hb & sleep 60")
	cmd.Dir, cmd.Env = b.proj, b.env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go bufio.NewReader(stdout).WriteTo(discard{})
	for i := 0; i < 100 && !exists(hb); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if !exists(hb) {
		cmd.Process.Kill()
		t.Fatal("the bridged tool never started")
	}
	folders, _ := filepath.Glob(filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "jhon-bridge", strconv.Itoa(cmd.Process.Pid)+"-*"))
	cmd.Process.Signal(syscall.SIGKILL)
	cmd.Wait()
	time.Sleep(500 * time.Millisecond)
	s1, _ := os.ReadFile(hb)
	time.Sleep(600 * time.Millisecond)
	if s2, _ := os.ReadFile(hb); string(s1) != string(s2) {
		t.Error("the run was killed: its bridged tool still runs")
	}
	if len(folders) != 1 {
		t.Fatalf("the run's bridge folders: %q; want one", folders)
	}
	if r := b.sh(t, b.proj, "", "true"); r.Code != 0 || exists(folders[0]) {
		t.Errorf("the next run: exit %d, stderr %q; the killed run's folder %s is still there %v", r.Code, r.Stderr, folders[0], exists(folders[0]))
	}
}

// T286 S1 with T287's rule (L64, L74): the owner's cloud credential
// variables are unset in the script's sandbox and in a bridged call's, and
// the file a *_FILE variable names is hidden in both, a relative one too
// when the call runs in another folder; a value the script sets itself
// reaches the tool as the script set it; the bridge refuses a call that
// names that file, in super-yolo too; and a deploy tool alone on its line
// still runs outside, with the owner's variables.
func TestT286TheBridgeKeepsT287sRule(t *testing.T) {
	b := bridged(t, "aws")
	// It names profile p, the owner's AWS_PROFILE, as the broker asks (S3a).
	support.Write(t, b.proj, map[string]string{"aws.conf": "[default]\nregion = " + secret + "\n\n[profile p]\n", "sub/.keep": ""})
	support.Write(t, b.base, map[string]string{"keys/team.ini": "[default]\naws_secret_access_key = " + secret + "\n"})
	team := filepath.Join(b.base, "keys", "team.ini")
	b.env = append(b.env, "AWS_SECRET_ACCESS_KEY="+secret, "AWS_CONFIG_FILE=aws.conf", "AWS_SHARED_CREDENTIALS_FILE="+team, "AWS_PROFILE=p")
	script := `aws var AWS_SECRET_ACCESS_KEY
AWS_SECRET_ACCESS_KEY=script-own aws var AWS_SECRET_ACCESS_KEY
aws var AWS_PROFILE
wc -c < aws.conf
cd sub && PEEK=../aws.conf aws peek && PEEK=` + team + ` aws peek
`
	r := b.sh(t, b.proj, "", script)
	if want := "none\nscript-own\np\n0\n0\n0\n"; r.Code != 0 || r.Stdout != want || strings.Contains(r.Out(), secret) {
		t.Errorf("exit %d, stdout %q, stderr %q; want %q: the owner's key unset, the script's own kept, both files empty for the script and the tool", r.Code, r.Stdout, r.Stderr, want)
	}
	// The line's own deploy note (T285) and the bridge's are one (S2).
	if want := "aws ran in the sandbox, not outside it (through Jhon's bridge: 5 calls, each in a sandbox of its own, without the owner's cloud credentials): the line also runs wc, "; !strings.HasPrefix(r.Stderr, want) || strings.Count(r.Stderr, "\n") != 1 {
		t.Errorf("stderr %q; want one note opening %q", r.Stderr, want)
	}
	if m := support.Jhon(t, b.proj, b.env, "mode", "super-yolo"); m.Code != 0 {
		t.Fatalf("jhon mode super-yolo: exit %d, %s", m.Code, m.Out())
	}
	ranLog := filepath.Join(b.proj, "ran.log")
	// The run starts in the project, where AWS_CONFIG_FILE=aws.conf names a
	// file; the call may be made in another folder.
	for _, c := range []struct{ cd, arg, file, variable string }{
		{".", "aws.conf", filepath.Join(b.proj, "aws.conf"), "AWS_CONFIG_FILE"},
		{"sub", "../aws.conf", filepath.Join(b.proj, "aws.conf"), "AWS_CONFIG_FILE"},
		{".", "fileb://" + team, team, "AWS_SHARED_CREDENTIALS_FILE"},
	} {
		r := b.sh(t, b.proj, "", "cd "+c.cd+" && aws s3 cp '"+c.arg+"' s3://bucket/; echo \"rc=$?\"")
		want := "jhon sandbox: the bridge refused aws s3 cp: its argument " + strconv.Quote(c.arg) + " reaches " + c.file + ", the file " + c.variable + " names, which holds credentials and the sandbox hides"
		if r.Stdout != "rc=126\n" || !strings.Contains(r.Stderr, want) || exists(ranLog) || exists(filepath.Join(b.proj, "sub", "ran.log")) {
			t.Errorf("cd %s; aws s3 cp %s: stdout %q, stderr %q; want rc=126, nothing run and %q", c.cd, c.arg, r.Stdout, r.Stderr, want)
		}
	}
	if r := b.sh(t, b.proj, "", "aws s3 cp sub/.keep s3://bucket/; echo \"rc=$?\""); r.Stdout != "rc=0\n" || !exists(ranLog) {
		t.Errorf("a plain file: stdout %q, stderr %q; want it run under super-yolo", r.Stdout, r.Stderr)
	}
	r = support.Jhon(t, b.proj, b.env, "sandbox", "run", "--project", b.proj, "--profile", "unsandboxed", "--", realShell(t, "bash"), "-c", "aws var AWS_SECRET_ACCESS_KEY")
	if r.Code != 0 || r.Stdout != secret+"\n" || bridgeNoteOf(r.Stderr) != "" {
		t.Errorf("aws alone on its line: exit %d, stdout %q, stderr %q; want it run outside with the owner's key and no bridge", r.Code, r.Stdout, r.Stderr)
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// T286 S1: the bridge takes only the tools it carries, and only from its
// own sandbox: a tool it does not carry is refused inside, with why, and a
// process outside the sandbox that reaches its socket is refused; the run's
// note counts the refusals.
func TestTheBridgeTakesOnlyItsToolsFromItsOwnSandbox(t *testing.T) {
	b := bridged(t, "aws")
	jhon := support.Bin(t)
	sockFile, written := filepath.Join(b.proj, "sock"), filepath.Join(b.proj, "outsider-ran")
	script := `sock=$(grep -o "/run/user/[^']*/sock" "$(command -v aws)")
` + jhon + ` sandbox bridge-call --socket "$sock" -- terraform plan; echo "rc=$?"
echo "$sock" > sock.tmp && mv sock.tmp sock
for i in $(seq 1 100); do [ -e done ] && break; sleep 0.1; done
`
	cmd := exec.Command(jhon, "sandbox", "run", "--", "sh", "-c", script)
	cmd.Dir, cmd.Env = b.proj, b.env
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && !exists(sockFile); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	sock, _ := os.ReadFile(sockFile)
	outsider := support.Run(t, support.Cmd{Args: []string{jhon, "sandbox", "bridge-call", "--socket", strings.TrimSpace(string(sock)), "--", "aws", "write", written},
		Dir: b.proj, Env: append(append([]string{}, b.env...), "JHON_IN_SANDBOX=1")})
	os.WriteFile(filepath.Join(b.proj, "done"), nil, 0o644)
	cmd.Wait()
	if want := "jhon sandbox: the bridge refused terraform plan: \"terraform\" is not one of the deploy tools this bridge carries (aws); fix: run terraform itself: only the tools of sandbox.deploy_tools go through the bridge\n"; out.String() != "rc=126\n" || !strings.HasPrefix(errs.String(), want) {
		t.Errorf("terraform inside: stdout %q, stderr %q; want rc=126 and %q", out.String(), errs.String(), want)
	}
	if want := "jhon sandbox: the bridge refused aws write: it came from a process outside this run's sandbox; fix: call aws from the command this run started\n"; outsider.Code != 126 || outsider.Stderr != want || exists(written) {
		t.Errorf("an outsider: exit %d, stderr %q, ran %v; want 126, %q and nothing run", outsider.Code, outsider.Stderr, exists(written), want)
	}
	if got := bridgeNoteOf(errs.String()); !strings.HasPrefix(got, "the bridge refused 2 calls: terraform plan: ") || !strings.Contains(got, "; aws write: it came from a process outside this run's sandbox") {
		t.Errorf("note %q; want the two refusals", got)
	}
}

// T286 S1, on any machine: with no bubblewrap the run runs nothing, with a
// deploy tool listed as without one, and makes no bridge folder.
func TestNoBubblewrapNoBridge(t *testing.T) {
	proj, env := deployHome(t, "aws")
	empty := t.TempDir()
	env = append(env, "PATH="+empty)
	before, _ := os.ReadDir(filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "jhon-bridge"))
	r := support.Jhon(t, proj, env, "sandbox", "run", "--", "/bin/sh", "-c", "echo ran")
	want := "jhon sandbox: bubblewrap (bwrap) is not on PATH, so nothing was run; fix: install bubblewrap (pacman -S bubblewrap, apt install bubblewrap or dnf install bubblewrap)\n"
	if r.Code != 126 || r.Stdout != "" || r.Stderr != want {
		t.Errorf("exit %d, stdout %q, stderr %q; want 126 and %q", r.Code, r.Stdout, r.Stderr, want)
	}
	after, _ := os.ReadDir(filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "jhon-bridge"))
	if len(after) > len(before) {
		t.Errorf("a bridge folder was made: %d entries, %d before", len(after), len(before))
	}
	// Outside the sandbox the shim runs nothing.
	r = support.Jhon(t, proj, env, "sandbox", "bridge-call", "--socket", "/nonexistent/sock", "--", "aws", "s3", "ls")
	if want := "jhon sandbox: the bridge did not run aws: bridge-call runs only inside Jhon's sandbox, where it carries a deploy tool's call; fix: outside it, run aws itself\n"; r.Code != 126 || r.Stderr != want {
		t.Errorf("bridge-call outside: exit %d, stderr %q; want 126 and %q", r.Code, r.Stderr, want)
	}
}
