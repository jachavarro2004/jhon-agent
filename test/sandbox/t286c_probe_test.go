// T286 confirmation round (odd/tasks/phase2-guards.md L104): the
// verifier's end-to-end probes, adapted. Fake programs and FIXTURE strings
// only; no real aws, cdk or sam runs.
package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// rawCall is a Python client, run inside the sandbox, that sends the
// bridge a call it builds itself (any name or value in the environment)
// with its three standard descriptors, and prints the exit it got.
const rawCall = `import json, os, re, socket, struct, sys
shim = open(sys.argv[1]).read()
sock = re.search(r"--socket '([^']*)'", shim).group(1)
env = json.load(open(sys.argv[2]))
args = json.loads(sys.argv[3])
call = json.dumps({"tool": "aws", "args": args, "cwd": os.getcwd(), "env": env}).encode()
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
s.connect(sock)
socket.send_fds(s, [struct.pack(">I", len(call)) + call], [0, 1, 2])
def rd(n):
    b = b""
    while len(b) < n:
        c = s.recv(n - len(b))
        if not c: return b
        b += c
    return b
h = rd(4)
if len(h) < 4: print("raw: no answer"); sys.exit(0)
print("raw: " + rd(struct.unpack(">I", h)[0]).decode())
`

// B1: a call's variables, whatever their names (an option of bubblewrap's,
// a newline, a NUL) or sizes, never become an option of the tool's
// bubblewrap: the tool still runs in its own sandbox, where a write
// outside fails.
func TestT286CHostileVariableNamesNeverBecomeBubblewrapOptions(t *testing.T) {
	b := bridged(t, "aws")
	outside := filepath.Join(b.base, "outside-written")
	support.Write(t, b.proj, map[string]string{"raw.py": rawCall})
	aws, err := exec.LookPath(filepath.Join(b.base, "tools", "aws"))
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{
		"bubblewrap's options": `["PATH=/usr/bin:/bin", "--dev-bind=/", "--bind=/", "--chdir=/", "--args=0", "--unshare-pid=", "--=x", "-=y"]`,
		"a newline and a NUL":  `["PATH=/usr/bin:/bin", "A\nB=c", "N\u0000UL=v", "=empty", "noequals"]`,
		"a 200 KiB value":      `["PATH=/usr/bin:/bin", "BIG=` + strings.Repeat("a", 200<<10) + `"]`,
	}
	many := []string{`"PATH=/usr/bin:/bin"`}
	for i := range 10000 {
		many = append(many, `"V`+strings.Repeat("x", 3)+string(rune('a'+i%26))+strings.Repeat("y", i%7)+"_"+strconv.Itoa(i)+`=v"`)
	}
	rows["10,000 variables"] = "[" + strings.Join(many, ",") + "]"
	names := make([]string, 0, len(rows))
	for n := range rows {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			support.Write(t, b.proj, map[string]string{"env.json": rows[name]})
			r := b.sh(t, b.proj, "", `python3 -I raw.py `+aws+` env.json '["write", "`+outside+`"]'; python3 -I raw.py `+aws+` env.json '["where"]'`)
			t.Logf("stdout %q\nstderr %.600q", r.Stdout, r.Stderr)
			if exists(outside) {
				t.Errorf("the tool wrote outside the sandbox")
			}
			if strings.Contains(r.Stdout, "wrote") || strings.Contains(r.Stdout, "inside= ") || strings.Contains(r.Stdout, "cwd=/\n") {
				t.Errorf("the tool's sandbox changed: %q", r.Stdout)
			}
		})
	}
}

// B1, the loader vectors: what the outside bubblewrap starts with is the
// run's fixed environment; none of the call's loader, gconv or shell
// function variables reach it, and an LD_AUDIT library's constructor never
// runs outside.
func TestT286CLoaderVariablesNeverReachTheToolsBubblewrap(t *testing.T) {
	real, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("no bwrap")
	}
	for _, row := range b1Rows {
		t.Run(row.name, func(t *testing.T) {
			b := row.setup(t)
			bin, log := filepath.Join(b.base, "bwrap-bin"), filepath.Join(b.base, "bwrap-env")
			support.Write(t, bin, map[string]string{"bwrap": "#!/bin/sh\nenv >> " + log + "\necho --- >> " + log + "\nexec " + real + " \"$@\"\n"})
			os.Chmod(filepath.Join(bin, "bwrap"), 0o755)
			for i, kv := range b.env {
				if path, ok := strings.CutPrefix(kv, "PATH="); ok {
					b.env[i] = "PATH=" + bin + ":" + path
				}
			}
			so := buildEvil(t, b.proj)
			proof := filepath.Join(b.base, "outside-ran")
			// A TMPDIR of the script's: a folder outside the worktree that
			// is never made (only the variable's value is checked).
			hostile := filepath.Join(b.base, "hostile-tmp")
			os.MkdirAll(filepath.Join(b.proj, "gconv"), 0o755)
			script := "export PROBE_OUT=" + proof + "; LD_AUDIT=" + so + " LD_LIBRARY_PATH=$PWD GCONV_PATH=$PWD/gconv LOCPATH=$PWD MALLOC_CHECK_=3 TMPDIR=" + hostile + " " +
				"env 'BASH_FUNC_probefn%%=() { echo fn; }' " + row.line + " >/dev/null 2>&1; echo rc=$?"
			r := b.sh(t, b.proj, "", script)
			data, _ := os.ReadFile(log)
			// The first block is the run's own bubblewrap (the agent's
			// environment); every later one is a tool's.
			blocks := strings.Split(string(data), "---\n")
			for i, blk := range blocks[min(1, len(blocks)):] {
				for _, v := range []string{"LD_AUDIT=", "LD_LIBRARY_PATH=", "GCONV_PATH=", "LOCPATH=", "MALLOC_CHECK_=", "BASH_FUNC_", "PROBE_OUT=", "TMPDIR=" + hostile} {
					if strings.Contains(blk, v) {
						t.Errorf("tool bubblewrap %d started outside with %s: %q", i+1, v, blk)
					}
				}
			}
			if got, _ := os.ReadFile(proof); len(got) > 0 && strings.Contains(string(got), "inside=unset") {
				t.Errorf("the LD_AUDIT library ran outside: %q", got)
			}
			t.Logf("rc %q, %d bubblewrap starts, proof %q", r.Stdout, len(blocks)-1, func() string { g, _ := os.ReadFile(proof); return string(g) }())
		})
	}
}

// B5 through an abbreviated global option between the service and the
// operation: the CLI reads `--out` as --output anywhere, and the
// operation is still assume-role. Such a call must not run with prod's
// credentials.
func TestT286CMintingCallBehindAnAbbreviatedOptionGetsNoCredentials(t *testing.T) {
	b, _ := brokerBox(t)
	for _, line := range []string{
		"aws sts --out json assume-role --role-arn r --role-session-name s --profile prod",
		"aws iam --outp json create-access-key --profile prod",
		"aws sts assume-root --target-principal 1 --task-policy-arn arn=x --profile prod",
		"aws s3control get-data-access --account-id 1 --target s3://b/x --permission READ --profile prod",
		"aws location create-key --key-name k --profile prod",
	} {
		os.Remove(filepath.Join(b.proj, "ran.log"))
		r := b.sh(t, b.proj, "", line+"; echo \"rc=$?\"")
		ran, _ := os.ReadFile(filepath.Join(b.proj, "ran.log"))
		if strings.Contains(string(ran), "key=FIXTURE") {
			t.Errorf("%s ran with prod's credentials: %q (stdout %q)", line, ran, r.Stdout)
		}
	}
}

// B3: the call's folder is quoted into the judged line; no folder name
// makes the guards read another line than the one that runs.
func TestT286CAFoldersNameNeverChangesTheJudgedLine(t *testing.T) {
	b := bridged(t, "aws")
	for _, name := range []string{"a' && aws s3 ls && echo '", "b\n# x", "c$(echo x)`echo y`", "d\\'\\", "e'; aws s3 ls; '", "f\"g"} {
		dir := filepath.Join(b.proj, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		support.Write(t, b.proj, map[string]string{"dir.txt": dir})
		r := b.sh(t, b.proj, "", `cd "$(cat dir.txt)" && aws where; aws cloudformation delete-stack --stack-name prod; echo "rc=$?"`)
		if !strings.Contains(r.Stdout, "cwd=") || !strings.HasSuffix(r.Stdout, "rc=126\n") {
			t.Errorf("folder %q: stdout %q, stderr %q; want aws where to run there and delete-stack refused", name, r.Stdout, r.Stderr)
		}
	}
}

// Residual 2: the trusted PATH of a brokered aws keeps a HOME-local bin
// folder the sandbox leaves read-only, and drops one it leaves writable
// (the temporary folder, and ~/.local once sandbox.allow_write opens it);
// a sandboxed command cannot write into the folder it keeps.
func TestT286CTheTrustedPathHoldsNoFolderTheScriptMayWrite(t *testing.T) {
	for _, allow := range []string{"", "allow_write = [\"~/.local\"]\n"} {
		b, _ := brokerBox(t)
		local, tmpbin := filepath.Join(b.home, ".local", "bin"), filepath.Join(b.tmp, "bin")
		os.MkdirAll(local, 0o755)
		os.MkdirAll(tmpbin, 0o755)
		for i, kv := range b.env {
			if path, ok := strings.CutPrefix(kv, "PATH="); ok {
				b.env[i] = "PATH=" + tmpbin + ":" + local + ":" + path
			}
		}
		tool := filepath.Join(b.base, "tools", "aws")
		orig := support.Read(t, tool)
		os.WriteFile(tool, []byte("#!/bin/sh\nif [ \"$1 $2\" = \"s3 path\" ]; then echo \"path=$PATH\"; exit 0; fi\n"+strings.TrimPrefix(orig, "#!/bin/sh\n")), 0o755)
		b.settings(t, "schema = 1\n\n[sandbox]\ndeploy_tools = [\"aws\"]\ndeploy_profiles = [\"prod\"]\n"+allow)
		r := b.sh(t, b.proj, "", "aws s3 path --profile prod; ( : > "+local+"/planted ) 2>/dev/null && echo planted || echo not-planted")
		t.Logf("allow %q: stdout %q stderr %.300q", allow, r.Stdout, r.Stderr)
		path := ""
		for _, l := range strings.Split(r.Stdout, "\n") {
			if p, ok := strings.CutPrefix(l, "path="); ok {
				path = p
			}
		}
		dirs := strings.Split(path, ":")
		if path == "" || slices.Contains(dirs, tmpbin) {
			t.Errorf("allow %q: the trusted PATH %q holds the writable %s", allow, path, tmpbin)
		}
		if strings.Contains(r.Stdout, "planted\n") && !strings.Contains(r.Stdout, "not-planted") && slices.Contains(dirs, local) {
			t.Errorf("allow %q: %s is writable inside and on the trusted PATH %q", allow, local, path)
		}
	}
}

// Residual 3 and advisory (c): an aws installed in the user site (pip
// install --user) cannot load in a brokered call, which runs it with
// PYTHONNOUSERSITE=1 and a private HOME: the run's note says why and what
// the owner does. With the script's own keys (no broker) it loads.
func TestT286CAUserSiteAwsSaysWhatBroke(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("skipped: no python3")
	}
	b, _ := brokerBox(t)
	ver, err := exec.Command(py, "-I", "-c", "import sys;print('%d.%d'%sys.version_info[:2])").Output()
	if err != nil {
		t.Fatal(err)
	}
	site := filepath.Join(b.home, ".local", "lib", "python"+strings.TrimSpace(string(ver)), "site-packages")
	support.Write(t, site, map[string]string{"fakeawscli.py": "def main():\n    print('fake aws ran')\n    return 0\n"})
	tool := filepath.Join(b.base, "tools", "aws")
	orig := support.Read(t, tool)
	wrapper := "#!/bin/sh\nif [ \"$1 $2\" = \"s3 usersite\" ]; then exec " + py + " -c 'import fakeawscli,sys;sys.exit(fakeawscli.main())'; fi\n"
	if err := os.WriteFile(tool, []byte(wrapper+strings.TrimPrefix(orig, "#!/bin/sh\n")), 0o755); err != nil {
		t.Fatal(err)
	}
	line := "a brokered aws stopped on ModuleNotFoundError: it runs with a private home and no user site, so an AWS CLI installed with pip install --user cannot load there; fix: the owner installs the AWS CLI system-wide or with its bundled installer"
	r := b.sh(t, b.proj, "", "aws s3 usersite --profile prod; echo rc=$?")
	if r.Stdout != "rc=1\n" || !strings.Contains(r.Stderr, "ModuleNotFoundError") || !strings.Contains(bridgeNoteOf(r.Stderr), line) {
		t.Errorf("brokered: stdout %q, stderr %q; want rc=1 and the note's line\n%q", r.Stdout, r.Stderr, line)
	}
	r = b.sh(t, b.proj, "", "AWS_ACCESS_KEY_ID=local AWS_SECRET_ACCESS_KEY=x aws s3 usersite; echo rc=$?")
	if r.Stdout != "fake aws ran\nrc=0\n" || strings.Contains(r.Stderr, "ModuleNotFoundError") {
		t.Errorf("the script's own keys: stdout %q, stderr %q; want the user site's module to load", r.Stdout, r.Stderr)
	}
}

// The cost of a bridged call (median of 20) with the binary JHON_TEST_BIN
// names: run before and after the fix, behind its switch.
func TestT286CCostOfABridgedCall(t *testing.T) {
	if os.Getenv("T286C_COST") == "" {
		t.Skip("set T286C_COST=1")
	}
	b, _ := brokerBox(t)
	var plain, brokered []time.Duration
	for range 20 {
		s := time.Now()
		b.sh(t, b.proj, "", "aws where")
		plain = append(plain, time.Since(s))
		s = time.Now()
		b.sh(t, b.proj, "", "aws s3 ls --profile prod")
		brokered = append(brokered, time.Since(s))
	}
	med := func(d []time.Duration) time.Duration {
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		return (d[9] + d[10]) / 2
	}
	t.Logf("COST bin=%s plain-run median %v, brokered-run median %v", os.Getenv("JHON_TEST_BIN"), med(plain), med(brokered))
}

// The runtime dir as a symlink: the bridge works, and the script sees no
// bridge folder at the link's target.
func TestT286CASymlinkedRuntimeDir(t *testing.T) {
	b, _ := brokerBox(t)
	target := filepath.Join(b.home, "rt")
	os.Mkdir(target, 0o700)
	link := filepath.Join(b.base, "rtlink")
	os.Symlink(target, link)
	for i, kv := range b.env {
		if strings.HasPrefix(kv, "XDG_RUNTIME_DIR=") {
			b.env[i] = "XDG_RUNTIME_DIR=" + link
		}
	}
	r := b.sh(t, b.proj, "", "aws s3 ls --profile prod; echo rc=$?; ls -a "+target+" "+target+"/jhon-bridge-calls 2>&1 | head; cat ran.log")
	t.Logf("stdout %q stderr %.400q", r.Stdout, r.Stderr)
	if strings.Contains(r.Stdout, "jhon-bridge-calls:\n1") || strings.Contains(r.Stdout, "\nsock") {
		t.Errorf("the script sees the bridge's calls folder through the link's target: %q", r.Stdout)
	}
	if !strings.HasPrefix(r.Stdout, "rc=0\n") || !strings.Contains(r.Stdout, "ran s3 ls --profile prod key=FIXTURE-SESSION-KEY-ID") {
		t.Errorf("XDG_RUNTIME_DIR a link: stdout %q, stderr %.400q; want the bridged call to run with prod's session", r.Stdout, r.Stderr)
	}
}

// The run with a symlinked runtime dir, with and without a bridge: does
// every sandboxed line still run? (JHON_TEST_BIN picks the binary.)
func TestT286CASymlinkedRuntimeDirStillRunsALine(t *testing.T) {
	for _, tools := range []string{"aws", ""} {
		b := bridged(t, tools)
		target := filepath.Join(b.base, "rt")
		os.Mkdir(target, 0o700)
		link := filepath.Join(b.base, "rtlink")
		os.Symlink(target, link)
		for i, kv := range b.env {
			if strings.HasPrefix(kv, "XDG_RUNTIME_DIR=") {
				b.env[i] = "XDG_RUNTIME_DIR=" + link
			}
		}
		r := b.sh(t, b.proj, "", "echo ok")
		if r.Code != 0 || r.Stdout != "ok\n" {
			t.Errorf("XDG_RUNTIME_DIR a link, deploy_tools=%q: exit %d, stdout %q, stderr %.300q; want the line to run, as on main", tools, r.Code, r.Stdout, r.Stderr)
		}
	}
}

// Advisory (d): no test can reach the machine's own aws, cdk or sam: every
// box has stand-ins for them first on its PATH (a fake a test adds comes
// before them), each of which says what it is and fails.
func TestT286CEveryBoxHasStandInsForTheDeployTools(t *testing.T) {
	b := newBox(t)
	path := ""
	for _, kv := range b.env {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = p
		}
	}
	for _, tool := range []string{"aws", "cdk", "sam"} {
		found := ""
		for _, d := range filepath.SplitList(path) {
			if fi, err := os.Stat(filepath.Join(d, tool)); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				found = filepath.Join(d, tool)
				break
			}
		}
		if !strings.HasPrefix(found, b.base+"/") {
			t.Errorf("%s on the box's PATH is %q; want the box's stand-in", tool, found)
			continue
		}
		cmd := exec.Command(found, "deploy")
		cmd.Env = b.env
		out, err := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); err == nil || code != 127 || !strings.Contains(string(out), "is the test's stand-in") {
			t.Errorf("the %s stand-in: exit %d, output %q; want 127 and that it is a stand-in", tool, code, out)
		}
	}
}
