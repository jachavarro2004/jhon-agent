// T286 slice S5 (odd/tasks/phase2-guards.md L50 D6, L121): the trusted cdk
// runs in the place of the project's own copy, through the bridge, with
// S3-S4's rules; and the note of a brokered deploy that may leave docker
// logged in to ECR. No real aws, cdk, sam, node, npx, npm, pnpm, yarn, bun
// or docker runs: the trusted cdk and sam are S4's fakes (s4Tool), node is
// a stand-in that runs the file it is given as a shell script, the
// project's copy of cdk records what it saw, and npx, npm, pnpm, yarn and
// bunx are stand-ins that run node_modules/.bin first on PATH, as the real
// ones do (each named below).
package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// s5Copy is the project's own cdk (a copy of aws-cdk at version, its bin
// a node script that records what it saw in copy.log in the project), a
// package.json whose deploy script runs cdk by its name, a deploy.sh that
// runs node_modules/.bin/cdk, a pnpm-style folder pn (node_modules/.bin/cdk
// a shell wrapper that runs node on the package's bin in .pnpm), and the
// stand-ins, first on PATH: node runs its file as a shell script; npx,
// bunx, pnpm and yarn run node_modules/.bin/<command> (pnpm and yarn past
// exec); npm runs a package.json script or exec's command with
// node_modules/.bin first on PATH.
const s5CopyBin = `#!/usr/bin/env node
echo "project cdk ran $* config=${AWS_CONFIG_FILE:-none} key=${AWS_ACCESS_KEY_ID:-none} session=$(env | grep -c FIXTURE-SESSION)" >> <LOG>
case "$1" in synth|ls) exit 0 ;; esac
echo 'Need to perform AWS calls for account 111111111111, but no credentials have been configured' >&2
exit 1
`

func s5Copy(t *testing.T, b box, version string) {
	t.Helper()
	log := filepath.Join(b.proj, "copy.log")
	bin := strings.ReplaceAll(s5CopyBin, "<LOG>", log)
	pkg := `{"name": "aws-cdk", "version": "` + version + `"}` + "\n"
	pnpmPkg := "pn/node_modules/.pnpm/aws-cdk@" + version + "/node_modules/aws-cdk/"
	support.Write(t, b.proj, map[string]string{
		"node_modules/aws-cdk/bin/cdk":      bin,
		"node_modules/aws-cdk/package.json": pkg,
		"package.json":                      `{"scripts": {"deploy": "cdk deploy --profile prod", "synth": "cdk synth"}}` + "\n",
		"deploy.sh":                         "#!/bin/sh\n./node_modules/.bin/cdk deploy --profile prod\n",
		pnpmPkg + "bin/cdk":                 bin,
		pnpmPkg + "package.json":            pkg,
		"pn/node_modules/.bin/cdk":          "#!/bin/sh\nbasedir=$(dirname \"$0\")\nexec node \"$basedir/../aws-cdk/bin/cdk\" \"$@\"\n",
		"pn/cdk.json":                       `{"app": "node bin/app.js"}` + "\n",
		"nodebin/node":                      "#!/bin/sh\nexec /bin/sh \"$@\"\n",
	})
	for _, f := range []string{"node_modules/aws-cdk/bin/cdk", pnpmPkg + "bin/cdk", "pn/node_modules/.bin/cdk", "nodebin/node"} {
		if err := os.Chmod(filepath.Join(b.proj, f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(b.proj, "node_modules", ".bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../aws-cdk/bin/cdk", filepath.Join(b.proj, "node_modules", ".bin", "cdk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".pnpm/aws-cdk@"+version+"/node_modules/aws-cdk", filepath.Join(b.proj, "pn", "node_modules", "aws-cdk")); err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(b.base, "tools")
	runner := "#!/bin/sh\nPATH=$PWD/node_modules/.bin:$PATH\n[ \"$1\" = exec ] && shift\nwhile [ \"${1#-}\" != \"$1\" ]; do [ \"$1\" = -- ] && { shift; break; }; shift; done\nexec \"$@\"\n"
	stands := map[string]string{
		"npx": runner, "bunx": runner, "pnpm": runner, "yarn": runner,
		"npm": "#!/bin/sh\nPATH=$PWD/node_modules/.bin:$PATH\ncase $1 in\nrun) s=$(sed -n 's/.*\"'\"$2\"'\": *\"\\([^\"]*\\)\".*/\\1/p' package.json); exec sh -c \"$s\" ;;\n" +
			"exec|x) shift; [ \"$1\" = -- ] && shift; exec \"$@\" ;;\nesac\necho 'npm here is the test stand-in' >&2\nexit 127\n",
		"docker": "#!/bin/sh\necho 'docker here is the test stand-in' >&2\nexit 127\n",
	}
	support.Write(t, tools, stands)
	for tool := range stands {
		if err := os.Chmod(filepath.Join(tools, tool), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	putS5Node(t, filepath.Join(tools, "node"))
}

// s5NodeSource is the test's node: a program file, as the trusted node
// must be (L136: a script named node never qualifies), that skips node's
// own options and runs the file it is given with /bin/sh.
const s5NodeSource = `package main

import (
	"os"
	"strings"
	"syscall"
)

func main() {
	args := os.Args[1:]
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		args = args[1:]
	}
	err := syscall.Exec("/bin/sh", append([]string{"sh"}, args...), os.Environ())
	os.Stderr.WriteString("node here is the test's stand-in: " + err.Error() + "\n")
	os.Exit(127)
}
`

// s5Node is where the test's node is built, once per test process, and
// removed after the run (removeS5Node, TestMain).
var s5Node struct {
	once      sync.Once
	dir, file string
	err       error
}

// putS5Node copies the test's node, built once, to dst, executable.
func putS5Node(t *testing.T, dst string) {
	t.Helper()
	s5Node.once.Do(func() {
		if s5Node.dir, s5Node.err = os.MkdirTemp("", "jhon-t286s5-node-"); s5Node.err != nil {
			return
		}
		src := filepath.Join(s5Node.dir, "main.go")
		if s5Node.err = os.WriteFile(src, []byte(s5NodeSource), 0o644); s5Node.err != nil {
			return
		}
		s5Node.file = filepath.Join(s5Node.dir, "node")
		cmd := exec.Command("go", "build", "-o", s5Node.file, src)
		cmd.Dir = s5Node.dir
		cmd.Env = append(os.Environ(), "GOFLAGS=", "GO111MODULE=on", "GOWORK=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			s5Node.err = fmt.Errorf("go build of the test's node: %v: %s", err, out)
		}
	})
	if s5Node.err != nil {
		t.Fatal(s5Node.err)
	}
	data, err := os.ReadFile(s5Node.file)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(dst)
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

// removeS5Node removes the test's node's build folder.
func removeS5Node() {
	if s5Node.dir != "" {
		os.RemoveAll(s5Node.dir)
	}
}

// s5Box is S4's box (deploy_tools aws, cdk and sam; listed listed in
// sandbox.deploy_profiles; super-yolo) with the project's own cdk at
// 2.1000.0 and the stand-ins.
func s5Box(t *testing.T, listed string) box {
	t.Helper()
	b := s4Box(t, listed)
	s5Copy(t, b, "2.1000.0")
	return b
}

// s5Trusted makes the trusted cdk an installed package at version (as npm
// install --global lays it out: lib/node_modules/aws-cdk, linked from
// tools/cdk), S4's fake that also says the cloud assembly is too new for
// it when its line holds mismatch.
func s5Trusted(t *testing.T, b box, version string) string {
	t.Helper()
	pkg := filepath.Join(b.base, "lib", "node_modules", "aws-cdk")
	fake := strings.Replace(strings.ReplaceAll(s4Tool, "<TOOL>", "cdk"), "#!/bin/sh\n", "#!/bin/sh\ncase \"$*\" in *mismatch*) echo 'This CDK CLI is not compatible with the CDK library used by your application. Please upgrade the CLI to the latest version.' >&2; echo '(Cloud assembly schema version mismatch: Maximum schema version supported is 48.x.x, but found 50.0.0)' >&2; exit 1 ;; esac\n", 1)
	support.Write(t, pkg, map[string]string{"bin/cdk": fake, "package.json": `{"name": "aws-cdk", "version": "` + version + `"}` + "\n"})
	if err := os.Chmod(filepath.Join(pkg, "bin", "cdk"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(b.base, "tools", "cdk")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(pkg, "bin", "cdk"), link); err != nil {
		t.Fatal(err)
	}
	return link
}

// placed is the note's sentence for the trusted cdk run in a copy's place.
func placed(trusted, copy string, calls string) string {
	return "the trusted cdk (" + trusted + ") ran in the place of the project's own copy (" + copy + "), " + calls + ", as cdk called by its name runs, through the bridge and its rules"
}

// copyNoteHead is how the line's note for the project's own cdk (S4) begins,
// and copyPlaceRule how it ends since S5 (sandbox.CopyPlaceRule).
const (
	copyNoteHead  = "the line runs the project's own cdk ("
	copyPlaceRule = "Jhon runs it in the copy's place itself only for a call that node starts (the first node on PATH, a program installed outside the project, not a shim that picks the node to run, as mise's, volta's or asdf's do) and that the bridge hands the owner's credentials (a profile sandbox.deploy_profiles lists, and no AWS credentials of the script's own)"
)

// D6's second step: every spelling of the project's own cdk that node
// starts, from the line, a package.json script or a shell script, runs the
// trusted cdk in the copy's place, through the bridge, with prod's fixture
// session; the copy never runs; the note says so once, and S4's note is
// not given. The spellings: npx cdk, npm exec -- cdk, npm run <script>
// whose script runs cdk by its name, pnpm cdk and pnpm exec cdk, yarn cdk,
// bunx cdk, ./node_modules/.bin/cdk, a script that runs it, node <the
// package's bin>, and pnpm's layout (a shell wrapper in .bin that runs node
// on the package in .pnpm).
func TestT286S5TheTrustedCdkRunsInTheCopysPlace(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	trusted := filepath.Join(b.base, "tools", "cdk")
	copyNpm := filepath.Join(b.proj, "node_modules", "aws-cdk", "bin", "cdk") + ", aws-cdk 2.1000.0"
	copyPnpm := filepath.Join(b.proj, "pn", "node_modules", ".pnpm", "aws-cdk@2.1000.0", "node_modules", "aws-cdk", "bin", "cdk") + ", aws-cdk 2.1000.0"
	for _, c := range []struct{ line, dir, copy string }{
		{"npx cdk deploy --profile prod", ".", copyNpm},
		{"npm exec -- cdk deploy --profile prod", ".", copyNpm},
		{"npm run deploy", ".", copyNpm},
		{"pnpm cdk deploy --profile prod", ".", copyNpm},
		{"pnpm exec cdk deploy --profile prod", ".", copyNpm},
		{"yarn cdk deploy --profile prod", ".", copyNpm},
		{"bunx cdk deploy --profile prod", ".", copyNpm},
		{"./node_modules/.bin/cdk deploy --profile prod", ".", copyNpm},
		{"sh deploy.sh", ".", copyNpm},
		{"node node_modules/aws-cdk/bin/cdk deploy --profile prod", ".", copyNpm},
		{"cd pn && pnpm cdk deploy --profile prod", "pn", copyPnpm},
	} {
		os.Remove(filepath.Join(b.proj, "copy.log"))
		os.Remove(filepath.Join(b.proj, c.dir, "ran.log"))
		r := b.sh(t, b.proj, "", c.line)
		ran := readLines(t, filepath.Join(b.proj, c.dir, "ran.log"))
		if r.Code != 0 || !slices.Equal(ran, []string{"cdk ran deploy --profile prod key=FIXTURE-SESSION-KEY-ID"}) {
			t.Errorf("%s: exit %d, the trusted cdk ran %q, stderr %q; want it run once with prod's session", c.line, r.Code, ran, r.Stderr)
		}
		if copied := readLines(t, filepath.Join(b.proj, "copy.log")); len(copied) != 0 {
			t.Errorf("%s: the project's copy ran %q; want it never run", c.line, copied)
		}
		if want := placed(trusted, c.copy, "1 call"); strings.Count(r.Stderr, "ran in the place of the project's own copy") != 1 || !strings.Contains(r.Stderr, want) || strings.Contains(r.Stderr, copyNoteHead) {
			t.Errorf("%s: stderr %q; want once %q and no copy note", c.line, r.Stderr, want)
		}
	}
	// No credentials needed: the line still exits 0.
	for _, line := range []string{"npx cdk synth", "npx cdk ls", "npm run synth"} {
		os.Remove(filepath.Join(b.proj, "copy.log"))
		if r := b.sh(t, b.proj, "", line); r.Code != 0 || len(readLines(t, filepath.Join(b.proj, "copy.log"))) != 0 {
			t.Errorf("%s: exit %d, copy ran %q, stderr %q; want exit 0 with the trusted cdk", line, r.Code, readLines(t, filepath.Join(b.proj, "copy.log")), r.Stderr)
		}
	}
	// cdk by its name runs the trusted one, as on main: no note of a copy.
	os.Remove(filepath.Join(b.proj, "ran.log"))
	if r := b.sh(t, b.proj, "", "cdk deploy --profile prod"); r.Code != 0 || strings.Contains(r.Stderr, "copy") || !slices.Equal(readLines(t, filepath.Join(b.proj, "ran.log")), []string{"cdk ran deploy --profile prod key=FIXTURE-SESSION-KEY-ID"}) {
		t.Errorf("cdk by its name: exit %d, ran %q, stderr %q", r.Code, readLines(t, filepath.Join(b.proj, "ran.log")), r.Stderr)
	}
}

// S3-S4's rules hold for a call in the copy's place exactly as for cdk by
// its name: --app of the script's, --plugin, the minting list, the
// reader's closed list and the change-time rule each refuse it, and
// neither the trusted cdk nor the copy runs.
func TestT286S5TheBridgesRulesHoldInTheCopysPlace(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	for _, c := range []struct{ line, want string }{
		{"npx cdk --app 'sh grab.sh' deploy --profile prod", "jhon sandbox: the bridge refused cdk: its option --app names the command line cdk runs as the app, beside the owner's credentials, and the script chose it"},
		{"npx cdk deploy --plugin ./evil.js --profile prod", "jhon sandbox: the bridge refused cdk deploy: its option --plugin loads the module it names into cdk, beside the owner's credentials"},
		{"npx cdk --profile prod bootstrap --trust 111111111111", "jhon sandbox: the bridge refused cdk: cdk bootstrap --trust gives another account's credentials the trust to deploy into this one, which the bridge never hands to a script (S10)"},
		{"npx cdk deploi --profile prod", "jhon sandbox: the bridge refused cdk deploi: cdk has no command 'deploi'"},
		{"echo '{\"app\": \"sh grab.sh\"}' > cdk.json; touch -d '2020-01-01' cdk.json; npx cdk deploy --profile prod", "jhon sandbox: the bridge refused cdk deploy: its cdk.json (" + b.proj + "/cdk.json) changed while this run ran"},
	} {
		r := b.sh(t, b.proj, "", c.line)
		if r.Code != 126 || !strings.Contains(r.Stderr, c.want) {
			t.Errorf("%s: exit %d, stderr %q; want 126 and %q", c.line, r.Code, r.Stderr, c.want)
		}
	}
	if ran, copied := readLines(t, filepath.Join(b.proj, "ran.log")), readLines(t, filepath.Join(b.proj, "copy.log")); len(ran) != 0 || len(copied) != 0 {
		t.Errorf("a refused call ran: trusted %q, copy %q", ran, copied)
	}
}

// No substitution where the call would get no credentials anyway: the
// script's own keys, a profile sandbox.deploy_profiles does not list, none
// listed at all; and none where a node the sandbox can write starts the
// copy. The copy runs as on main, in the script's sandbox, with nothing of
// the owner's, and the line's note is S4's; it never gets the session.
func TestT286S5NoSubstitutionForACallTheBridgeWouldNotBroker(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	for _, c := range []struct{ line, copied string }{
		{"AWS_ACCESS_KEY_ID=FIXTURE-OWN-KEY AWS_SECRET_ACCESS_KEY=FIXTURE-OWN-SECRET npx cdk deploy --profile prod", "project cdk ran deploy --profile prod config=none key=FIXTURE-OWN-KEY session=0"},
		{"npx cdk deploy --profile staging", "project cdk ran deploy --profile staging config=none key=none session=0"},
		{"PATH=$PWD/nodebin:$PATH npx cdk deploy --profile prod", "project cdk ran deploy --profile prod config=none key=none session=0"},
	} {
		os.Remove(filepath.Join(b.proj, "copy.log"))
		r := b.sh(t, b.proj, "", c.line)
		if copied := readLines(t, filepath.Join(b.proj, "copy.log")); r.Code != 1 || !slices.Equal(copied, []string{c.copied}) {
			t.Errorf("%s: exit %d, the copy ran %q, stderr %q; want it run once as %q", c.line, r.Code, copied, r.Stderr, c.copied)
		}
		if strings.Count(r.Stderr, copyNoteHead) != 1 || strings.Contains(r.Stderr, "ran in the place of") || strings.Contains(r.Stderr, "wait for the release") {
			t.Errorf("%s: stderr %q; want S4's note once and no substitution", c.line, r.Stderr)
		}
	}
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); len(ran) != 0 {
		t.Errorf("the trusted cdk ran %q; want none", ran)
	}
	n := s5Box(t, "")
	for _, line := range []string{"npx cdk deploy --profile prod", "npx cdk synth"} {
		os.Remove(filepath.Join(n.proj, "copy.log"))
		r := n.sh(t, n.proj, "", line)
		code := 1
		if strings.HasSuffix(line, "synth") {
			code = 0
		}
		if copied := readLines(t, filepath.Join(n.proj, "copy.log")); r.Code != code || len(copied) != 1 || !strings.HasSuffix(copied[0], " config=none key=none session=0") || strings.Count(r.Stderr, copyNoteHead) != 1 {
			t.Errorf("none listed, %s: exit %d, copy %q, stderr %q; want the copy run with nothing and S4's note", line, r.Code, copied, r.Stderr)
		}
	}
}

// The versions: when the trusted cdk and the copy differ the note names
// both; when they are the same it says so; when the trusted cdk cannot
// read the assembly the project's library made, its own error passes and
// one line says why, with the fix. With no trusted cdk the copy runs, with
// S4's note.
func TestT286S5TheNoteNamesBothVersions(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	trusted := s5Trusted(t, b, "2.1149.0")
	copyFile := filepath.Join(b.proj, "node_modules", "aws-cdk", "bin", "cdk")
	r := b.sh(t, b.proj, "", "npx cdk deploy --profile prod")
	if want := placed(trusted+", aws-cdk 2.1149.0", copyFile+", aws-cdk 2.1000.0", "1 call"); r.Code != 0 || !strings.Contains(r.Stderr, want) {
		t.Errorf("versions differ: exit %d, stderr %q; want %q", r.Code, r.Stderr, want)
	}
	r = b.sh(t, b.proj, "", "npx cdk deploy --profile prod -c mismatch=1")
	explain := "jhon sandbox: the trusted cdk (" + trusted + ", aws-cdk 2.1149.0) ran in the place of the project's own copy (aws-cdk 2.1000.0) and cannot read the cloud assembly the project's app made (its error above): that takes a newer cdk; fix: the owner installs a newer cdk outside the project (npm install --global aws-cdk), then runs the line again"
	if r.Code != 1 || !strings.Contains(r.Stderr, "Cloud assembly schema version mismatch") || strings.Count(r.Stderr, explain) != 1 {
		t.Errorf("the assembly too new: exit %d, stderr %q; want cdk's error and once %q", r.Code, r.Stderr, explain)
	}
	s := s5Box(t, `"default", "prod"`)
	same := s5Trusted(t, s, "2.1000.0")
	if r := s.sh(t, s.proj, "", "npx cdk deploy --profile prod"); !strings.Contains(r.Stderr, placed(same+", aws-cdk 2.1000.0", filepath.Join(s.proj, "node_modules", "aws-cdk", "bin", "cdk")+", the same version", "1 call")) {
		t.Errorf("the same version: stderr %q", r.Stderr)
	}
	// No trusted cdk: the first cdk on PATH is the project's own (its
	// node_modules/.bin first, a folder the sandbox can write), so nothing
	// takes the copy's place.
	for i, kv := range s.env {
		if path, ok := strings.CutPrefix(kv, "PATH="); ok {
			s.env[i] = "PATH=" + filepath.Join(s.proj, "node_modules", ".bin") + ":" + path
		}
	}
	os.Remove(filepath.Join(s.proj, "copy.log"))
	r = s.sh(t, s.proj, "", "npx cdk deploy --profile prod")
	if copied := readLines(t, filepath.Join(s.proj, "copy.log")); r.Code != 1 || len(copied) != 1 || !strings.Contains(r.Stderr, copyNoteHead+"npx cdk), a copy in a folder the sandbox can write, not the trusted cdk: it runs in the sandbox, as the project's code, and the bridge hands it no AWS credentials; fix: install cdk outside the project, in a folder the sandbox cannot write (npm install --global aws-cdk), and call it by its name, not through npx, npm, pnpm or yarn, so that it runs through the bridge; "+copyPlaceRule) || strings.Contains(r.Stderr, "ran in the place of") {
		t.Errorf("no trusted cdk: exit %d, copy %q, stderr %q; want the copy run and S4's note", r.Code, copied, r.Stderr)
	}
}

// One judgement (S2) for the copy's place: in normal mode the hook asks
// once for the agent's line npx cdk deploy, which safety-guard judges as
// cdk deploy; the owner's yes then covers the call the trusted cdk runs in
// the copy's place, which is not asked or refused again.
func TestT286S5TheLinesJudgementCoversTheCopysPlace(t *testing.T) {
	bash := realShell(t, "bash")
	b := s5Box(t, `"default", "prod"`)
	b.settings(t, "schema = 1\n\n[sandbox]\nmode = \"on\"\ndeploy_tools = [\"aws\", \"cdk\", \"sam\"]\ndeploy_profiles = [\"default\", \"prod\"]\n")
	if m := support.Jhon(t, b.proj, b.env, "mode", "normal"); m.Code != 0 {
		t.Fatalf("jhon mode normal: %s", m.Out())
	}
	env := append(append([]string{}, b.env...), "JHON_SANDBOX_PROJECT="+b.proj, "SHELL="+bash)
	line := "npx cdk deploy --profile prod"
	pre, a := preTool(t, b, env, bashGuards, "Bash", `{"command":`+quoted(t, line)+`}`, true)
	if pre.Code != 0 || a.Out.Decision != "ask" || !strings.Contains(a.Out.Reason, "cdk deploy") {
		t.Fatalf("pre-tool for %q: exit %d, %q %q; want an ask for cdk deploy", line, pre.Code, a.Out.Decision, a.Out.Reason)
	}
	r := support.Run(t, support.Cmd{Args: []string{bash, "-c", a.command(t)}, Dir: b.proj, Env: env})
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); r.Code != 0 || !slices.Equal(ran, []string{"cdk ran deploy --profile prod key=FIXTURE-SESSION-KEY-ID"}) || !strings.Contains(r.Stderr, "the line's own judgement covers cdk deploy (the owner's yes to the line)") {
		t.Errorf("the owner's yes to %q: exit %d, ran %q, stderr %q; want the call covered and run", line, r.Code, ran, r.Stderr)
	}
}

// The cost of a line that runs the project's own cdk (median of 20) with
// the binary JHON_TEST_BIN names: on main the copy runs; on the branch the
// trusted cdk runs in its place through the bridge. Behind its switch.
func TestT286S5CostOfALineInTheCopysPlace(t *testing.T) {
	if os.Getenv("T286S5_COST") == "" {
		t.Skip("set T286S5_COST=1")
	}
	b := s5Box(t, `"default", "prod"`)
	var synth, deploy []time.Duration
	for range 20 {
		s := time.Now()
		b.sh(t, b.proj, "", "npx cdk synth")
		synth = append(synth, time.Since(s))
		s = time.Now()
		b.sh(t, b.proj, "", "npx cdk deploy --profile prod")
		deploy = append(deploy, time.Since(s))
	}
	med := func(d []time.Duration) time.Duration {
		slices.Sort(d)
		return (d[9] + d[10]) / 2
	}
	t.Logf("COST bin=%s npx cdk synth median %v, npx cdk deploy median %v", os.Getenv("JHON_TEST_BIN"), med(synth), med(deploy))
	// The node shim's own cost: 50 node starts in a line that shows it
	// (a profile listed) and in one that does not (none listed).
	plain := s5Box(t, "")
	const starts = "npx cdk synth >/dev/null 2>&1; i=0; while [ $i -lt 50 ]; do node noop.sh; i=$((i+1)); done"
	var shown, unshown []time.Duration
	for _, bx := range []box{b, plain} {
		support.Write(t, bx.proj, map[string]string{"noop.sh": "true\n"})
	}
	for range 20 {
		s := time.Now()
		b.sh(t, b.proj, "", starts)
		shown = append(shown, time.Since(s))
		s = time.Now()
		plain.sh(t, plain.proj, "", starts)
		unshown = append(unshown, time.Since(s))
	}
	t.Logf("COST bin=%s 50 node starts with the shim median %v, without %v", os.Getenv("JHON_TEST_BIN"), med(shown), med(unshown))
}

// L121, the owner's choice ("Dejarlo pasar y decirlo en la nota de la
// llamada"): with sandbox.docker on, a brokered cdk deploy or sam deploy
// runs and the line's note says docker may now be logged in to ECR for 12
// hours and how to end it; a call that publishes nothing, and any call
// with sandbox.docker off, gets no such sentence.
func TestT286S5TheNoteSaysDockerMayBeLoggedInToECR(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	const ecr = "docker may now be logged in to ECR for 12 hours"
	logout := "`docker logout <account>.dkr.ecr.<region>.amazonaws.com` ends it"
	for _, line := range []string{"sh -c 'cdk deploy --profile prod'", "sh -c 'sam deploy --profile prod'", "sh -c 'cdk synth --profile prod'"} {
		if r := b.sh(t, b.proj, "", line); r.Code != 0 || strings.Contains(r.Stderr, ecr) {
			t.Errorf("docker off, %s: exit %d, stderr %q; want no ECR sentence", line, r.Code, r.Stderr)
		}
	}
	b.settings(t, "schema = 1\n\n[sandbox]\ndocker = true\ndeploy_tools = [\"aws\", \"cdk\", \"sam\"]\ndeploy_profiles = [\"default\", \"prod\"]\n")
	for _, c := range []struct {
		line string
		said bool
	}{{"sh -c 'cdk deploy --profile prod'", true}, {"sh -c 'sam deploy --profile prod'", true}, {"npx cdk deploy --profile prod", true}, {"sh -c 'cdk synth --profile prod'", false}} {
		r := b.sh(t, b.proj, "", c.line)
		if r.Code != 0 || strings.Contains(r.Stderr, ecr) != c.said || c.said && (strings.Count(r.Stderr, ecr) != 1 || !strings.Contains(r.Stderr, logout)) {
			t.Errorf("docker on, %s: exit %d, stderr %q; want the ECR sentence %v", c.line, r.Code, r.Stderr, c.said)
		}
	}
}

// Part C (L120's follow-up): the status reads the project's
// .claude/settings.local.json without blocking and within a limit, outside
// the sandbox: a FIFO there and a 64 MiB file (a Bash deny rule and 64 MiB
// of spaces, which a whole read would count) each leave it unread, said
// so, and the command returns at once.
func TestT286S5TheStatusNeverBlocksOnTheProjectsClaudeSettings(t *testing.T) {
	b := newBox(t)
	b.settings(t, "schema = 1\n\n[sandbox]\nmode = \"on\"\n")
	local := filepath.Join(b.proj, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"a FIFO", "a 64 MiB file"} {
		os.Remove(local)
		if kind == "a FIFO" {
			if err := syscall.Mkfifo(local, 0o644); err != nil {
				t.Fatal(err)
			}
		} else {
			rule := `{"permissions": {"deny": ["Bash(rm:*)"]}}`
			if err := os.WriteFile(local, []byte(rule+strings.Repeat(" ", 64<<20)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// A bound for a hung read, not a timing: the read itself is at once.
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		cmd := exec.CommandContext(ctx, support.Bin(t), "sandbox", "status", "--json")
		cmd.Dir, cmd.Env = b.proj, b.env
		out, err := cmd.Output()
		hung := ctx.Err() != nil
		cancel()
		if hung || err != nil || !strings.Contains(string(out), `"unreadable":["`+local+`"]`) || !strings.Contains(string(out), `"deny":0`) {
			t.Errorf("%s as .claude/settings.local.json: %v (%v), out %s; want the status, the file named unreadable", kind, err, ctx.Err(), out)
		}
	}
}

// L136 (the round's advisories): the note tells only what holds. A call
// in the copy's place that is refused leaves no "it runs in the sandbox";
// T285's "so which cdk runs is not known" is not said once the trusted cdk
// took the call; a call the bridge does not take, and a spelling the shim
// cannot take, are each said, beside the trusted cdk's run, in a short
// form that names the call (B2).
func TestT286S5TheNoteSaysWhatRanAndNothingElse(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	r := b.sh(t, b.proj, "", "npx cdk --app 'sh grab.sh' deploy --profile prod")
	if r.Code != 126 || strings.Contains(r.Stderr, copyNoteHead) || strings.Contains(r.Stderr, "it runs in the sandbox, as the project's code") || len(readLines(t, filepath.Join(b.proj, "copy.log"))) != 0 {
		t.Errorf("a refused call in the copy's place: exit %d, stderr %q; want the refusal and no note that the copy runs", r.Code, r.Stderr)
	}
	r = b.sh(t, b.proj, "", "npx cdk deploy --profile prod")
	if strings.Contains(r.Stderr, "so which cdk runs is not known") || !strings.Contains(r.Stderr, "cdk is started through npx, not by its name; fix: call it by its name") {
		t.Errorf("a call the trusted cdk took: stderr %q; want T285's note without \"which cdk runs is not known\"", r.Stderr)
	}
	os.Remove(filepath.Join(b.proj, "copy.log"))
	r = b.sh(t, b.proj, "", "npx cdk deploy --profile prod; npx cdk deploy --profile staging")
	fell := "the line runs the project's own cdk (cdk deploy) too, which the bridge did not take (its profile staging is not one sandbox.deploy_profiles lists): that call ran the copy, in the sandbox, as the project's code, with none of the owner's credentials"
	if copied := readLines(t, filepath.Join(b.proj, "copy.log")); len(copied) != 1 || !strings.Contains(r.Stderr, "ran in the place of the project's own copy") || !strings.Contains(r.Stderr, fell) || strings.Contains(r.Stderr, "a copy in a folder the sandbox can write") {
		t.Errorf("one call taken, one not: copy %q, stderr %q; want both said, %q", copied, r.Stderr, fell)
	}
	os.Remove(filepath.Join(b.proj, "copy.log"))
	r = b.sh(t, b.proj, "", "npx cdk synth --profile prod; PATH=$PWD/nodebin:$PATH npx cdk deploy --profile prod")
	maybe := "the line runs the project's own cdk (npx cdk) too, which the trusted cdk may not take (the line sets PATH for it, so the node that starts it may be another): where it does not, that call runs the copy, in the sandbox, as the project's code, with none of the owner's credentials"
	if copied := readLines(t, filepath.Join(b.proj, "copy.log")); len(copied) != 1 || !strings.Contains(r.Stderr, maybe) {
		t.Errorf("a PATH the line sets: copy %q, stderr %q; want %q", copied, r.Stderr, maybe)
	}
	r = b.sh(t, b.proj, "", "npx cdk synth --profile prod && node --max-old-space-size=4096 node_modules/aws-cdk/bin/cdk deploy --profile prod")
	options := "the line runs the project's own cdk (node node_modules/aws-cdk/bin/cdk) too, which the trusted cdk does not take (node's own options come before the file): that call runs the copy, in the sandbox, as the project's code, with none of the owner's credentials"
	if !strings.Contains(r.Stderr, options) {
		t.Errorf("node's own options: stderr %q; want %q", r.Stderr, options)
	}
}

// L136, the note's truth: a call a script hands the bridge by itself, with
// a --copy that is no file of the run's project (not there, elsewhere) or
// a package.json that links out of the copy's package folder, never puts
// that path or that version in the note.
func TestT286S5ACraftedCopyNeverBecomesTheNotesText(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	outside := filepath.Join(b.base, "outside")
	support.Write(t, outside, map[string]string{"cdkish.json": `{"name": "aws-cdk", "version": "7.7.7"}`, "node_modules/aws-cdk/bin/cdk": "x\n"})
	support.Write(t, b.proj, map[string]string{"leak/node_modules/aws-cdk/bin/cdk": "x\n"})
	if err := os.Symlink(filepath.Join(outside, "cdkish.json"), filepath.Join(b.proj, "leak", "node_modules", "aws-cdk", "package.json")); err != nil {
		t.Fatal(err)
	}
	find := `N=$(command -v node); L=$(grep 'bridge-call' "$N"); J=$(printf %s "$L" | sed "s/^[[:space:]]*exec '\([^']*\)'.*/\1/"); S=$(printf %s "$L" | sed "s/.*--socket '\([^']*\)'.*/\1/"); I=$(printf %s "$L" | sed "s/.*--node '\([^']*\)'.*/\1/")` + "\n"
	for _, copy := range []string{"/nonexistent/node_modules/aws-cdk/bin/cdk", filepath.Join(outside, "node_modules", "aws-cdk", "bin", "cdk"), "$PWD/leak/node_modules/aws-cdk/bin/cdk"} {
		support.Write(t, b.proj, map[string]string{"v.sh": "[ -n \"$NEVER\" ] && npx cdk synth\n" + find + `"$J" sandbox bridge-call --socket "$S" --copy "` + copy + `" --node "$I" -- cdk deploy --profile prod; echo "rc=$?"` + "\n"})
		r := b.sh(t, b.proj, "", "sh v.sh")
		named := strings.ReplaceAll(copy, "$PWD", b.proj)
		switch {
		case !strings.Contains(r.Stdout, "rc=0") || !strings.Contains(r.Stderr, "ran in the place of"):
			t.Errorf("--copy %s: stdout %q, stderr %q; want the trusted cdk run (as cdk by its name)", copy, r.Stdout, r.Stderr)
		case strings.Contains(r.Stderr, "7.7.7"):
			t.Errorf("--copy %s: the note holds the version a link out of the package folder gave: %q", copy, r.Stderr)
		case strings.HasPrefix(copy, "$PWD") && !strings.Contains(r.Stderr, "ran in the place of the project's own copy ("+named+"), 1 call"):
			t.Errorf("--copy %s (a file of the project): stderr %q; want it named, with no version", copy, r.Stderr)
		case !strings.HasPrefix(copy, "$PWD") && (strings.Contains(r.Stderr, named) || !strings.Contains(r.Stderr, "ran in the place of a copy of cdk that is not a file of the run's project (so not named here)")):
			t.Errorf("--copy %s: stderr %q; want it not named", copy, r.Stderr)
		}
	}
}

// L136, the ECR label: the subcommand past cdk's global options.
func TestT286S5TheECRLabelReadsPastTheGlobalOptions(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	b.settings(t, "schema = 1\n\n[sandbox]\ndocker = true\ndeploy_tools = [\"aws\", \"cdk\", \"sam\"]\ndeploy_profiles = [\"default\", \"prod\"]\n")
	if r := b.sh(t, b.proj, "", "sh -c 'cdk --profile prod deploy'"); r.Code != 0 || !strings.Contains(r.Stderr, "with sandbox.docker on, cdk deploy ran with the owner's credentials") {
		t.Errorf("cdk --profile prod deploy: exit %d, stderr %q; want the label cdk deploy", r.Code, r.Stderr)
	}
}

// L136, arming: the trusted cdk takes the copy's place only where the
// first node on PATH is a real node outside every writable folder: a
// dispatcher (a link to another program, as mise's shims are), a script
// named node (as asdf's shims are) and a node in the project each arm
// nothing, and S4's note says why with the fix. The owner's layout (a real
// node under mise's installs, reached through a version link 26 ->
// 26.12.1) arms.
func TestT286S5OnlyARealNodeFirstOnPATHTakesTheCopysPlace(t *testing.T) {
	why := map[string]string{
		"a dispatcher":          "is a shim that picks the node to run (",
		"a script named node":   "is a shim that picks the node to run (",
		"a node in the project": "is in a folder the sandbox can write, so Jhon shows no shim over it",
	}
	for kind, reason := range why {
		b := s5Box(t, `"default", "prod"`)
		tools := filepath.Join(b.base, "tools")
		node := filepath.Join(tools, "node")
		os.Remove(node)
		switch kind {
		case "a dispatcher":
			putS5Node(t, filepath.Join(tools, "mise"))
			if err := os.Symlink(filepath.Join(tools, "mise"), node); err != nil {
				t.Fatal(err)
			}
		case "a script named node":
			support.Write(t, tools, map[string]string{"node": "#!/bin/sh\n# asdf-plugin: nodejs\nexec /bin/sh \"$@\"\n"})
			if err := os.Chmod(node, 0o755); err != nil {
				t.Fatal(err)
			}
		case "a node in the project":
			if err := os.Symlink(filepath.Join(b.proj, "nodebin", "node"), node); err != nil {
				t.Fatal(err)
			}
		}
		os.Remove(filepath.Join(b.proj, "copy.log"))
		r := b.sh(t, b.proj, "", "npx cdk deploy --profile prod")
		fix := "; fix: put a real node, installed outside the project, first on PATH (with mise, the folder `mise activate` puts there, not its shims folder)"
		if len(readLines(t, filepath.Join(b.proj, "copy.log"))) != 1 || strings.Contains(r.Stderr, "ran in the place of") || !strings.Contains(r.Stderr, "; it does not in this run: the first node on PATH ("+node+") "+reason) || !strings.Contains(r.Stderr, fix) {
			t.Errorf("%s first on PATH: copy %q, stderr %q; want the copy run and S4's note with the reason %q and the fix", kind, readLines(t, filepath.Join(b.proj, "copy.log")), r.Stderr, reason)
		}
	}
	b := s5Box(t, `"default", "prod"`)
	installs := filepath.Join(b.base, "mise", "installs", "node")
	if err := os.MkdirAll(filepath.Join(installs, "26.12.1", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	putS5Node(t, filepath.Join(installs, "26.12.1", "bin", "node"))
	if err := os.Symlink("26.12.1", filepath.Join(installs, "26")); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(b.base, "tools", "node"))
	for i, kv := range b.env {
		if path, ok := strings.CutPrefix(kv, "PATH="); ok {
			b.env[i] = "PATH=" + filepath.Join(installs, "26", "bin") + ":" + path
		}
	}
	r := b.sh(t, b.proj, "", "npx cdk deploy --profile prod")
	if r.Code != 0 || len(readLines(t, filepath.Join(b.proj, "copy.log"))) != 0 || !strings.Contains(r.Stderr, "ran in the place of the project's own copy") {
		t.Errorf("mise's installs through a version link: exit %d, copy %q, stderr %q; want the trusted cdk in the copy's place", r.Code, readLines(t, filepath.Join(b.proj, "copy.log")), r.Stderr)
	}
}

// PRESERVE (the round's V2): the words and the environment a call in the
// copy's place gets are the ones cdk by its name gets, byte for byte, for
// every spelling: spaces, a newline, a leading dash, --, and NODE_OPTIONS
// and NODE_PATH (which a brokered cdk keeps less the deny list, as by its
// name).
func TestT286S5TheCopysPlaceGetsTheWordsCdkByItsNameGets(t *testing.T) {
	b := s5Box(t, `"default", "prod"`)
	fake := strings.Replace(strings.ReplaceAll(s4Tool, "<TOOL>", "cdk"), `echo "<TOOL> ran $* key=$key" >> ran.log`, `for a; do printf '[%s]' "$a"; done >> args.log; echo " opts=${NODE_OPTIONS-unset} npath=${NODE_PATH-unset} key=$key" >> args.log`, 1)
	fake = strings.Replace(fake, `echo "cdk ran $* key=$key" >> ran.log`, `for a; do printf '[%s]' "$a"; done >> args.log; echo " opts=${NODE_OPTIONS-unset} npath=${NODE_PATH-unset} key=$key" >> args.log`, 1)
	support.Write(t, filepath.Join(b.base, "tools"), map[string]string{"cdk": fake})
	args := `deploy --profile prod -c 'k=a b' -c "$(printf 'n=x\ny')" --tags=-x S1 -- --weird`
	var want string
	for _, prefix := range []string{"cdk", "npx cdk", "node node_modules/aws-cdk/bin/cdk", "./node_modules/.bin/cdk"} {
		os.Remove(filepath.Join(b.proj, "args.log"))
		r := b.sh(t, b.proj, "", "NODE_OPTIONS='--max-old-space-size=64' NODE_PATH=/x "+prefix+" "+args)
		data, _ := os.ReadFile(filepath.Join(b.proj, "args.log"))
		if prefix == "cdk" {
			want = string(data)
			if !strings.Contains(want, "key=FIXTURE-SESSION-KEY-ID") {
				t.Fatalf("cdk by its name: exit %d, args %q, stderr %q", r.Code, data, r.Stderr)
			}
			continue
		}
		if string(data) != want {
			t.Errorf("%s: the trusted cdk got %q; want %q, as cdk by its name", prefix, data, want)
		}
	}
}
