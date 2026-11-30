package sandbox

// T286 slice S5 (odd/tasks/phase2-guards.md L50 D6, L121): the trusted cdk
// runs in the place of the project's own copy, and the note of a brokered
// deploy that may leave docker logged in to ECR. Unit rows; the end-to-end
// ones are in test/sandbox/t286s5_test.go. No real node, cdk, npx or npm
// runs: the node shim is run by /bin/sh with a stand-in jhon and a
// stand-in node, in a scratch folder.

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The node shim (NodeShimScript): node asked to run a copy of cdk in a
// node_modules folder (as npx, npm, pnpm, yarn and a path run it: node
// <the bin file> <args>) hands the call to the bridge with the copy's real
// path and the args after it; anything else, the trusted cdk's own file
// and a copy behind node's own options included, runs node itself.
func TestT286S5NodeShimHandsACopyToTheBridgeAndRunsNodeOtherwise(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	write := func(p, text string, mode os.FileMode) {
		t.Helper()
		p = filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("jhon", "#!/bin/sh\necho \"bridge $*\"\n", 0o755)
	write("inner", "#!/bin/sh\necho \"node $*\"\n", 0o755)
	write("p/node_modules/aws-cdk/bin/cdk", "x", 0o755)
	write("q/node_modules/.pnpm/aws-cdk@2.1000.0/node_modules/aws-cdk/bin/cdk", "x", 0o755)
	write("trusted/lib/node_modules/aws-cdk/bin/cdk", "x", 0o755)
	write("p/other/cdk", "x", 0o755)
	if err := os.MkdirAll(filepath.Join(dir, "p/node_modules/.bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../aws-cdk/bin/cdk", filepath.Join(dir, "p/node_modules/.bin/cdk")); err != nil {
		t.Fatal(err)
	}
	trusted := filepath.Join(dir, "trusted/lib/node_modules/aws-cdk/bin/cdk")
	write("node", NodeShimScript(filepath.Join(dir, "jhon"), "/run/sock", filepath.Join(dir, "inner"), trusted), 0o755)
	copyP := filepath.Join(dir, "p/node_modules/aws-cdk/bin/cdk")
	copyQ := filepath.Join(dir, "q/node_modules/.pnpm/aws-cdk@2.1000.0/node_modules/aws-cdk/bin/cdk")
	bridge := func(copy string, args string) string {
		return "bridge sandbox bridge-call --socket /run/sock --copy " + copy + " --node " + filepath.Join(dir, "inner") + " -- cdk" + args + "\n"
	}
	for _, c := range []struct {
		args []string
		cwd  string
		want string
	}{
		{[]string{filepath.Join(dir, "p/node_modules/.bin/cdk"), "deploy", "--profile", "prod"}, dir, bridge(copyP, " deploy --profile prod")},
		{[]string{"./node_modules/.bin/cdk", "deploy"}, filepath.Join(dir, "p"), bridge(copyP, " deploy")},
		{[]string{"node_modules/aws-cdk/bin/cdk"}, filepath.Join(dir, "p"), bridge(copyP, "")},
		{[]string{filepath.Join(dir, "q/node_modules/.bin/../.pnpm/aws-cdk@2.1000.0/node_modules/aws-cdk/bin/cdk"), "synth"}, dir, bridge(copyQ, " synth")},
		{[]string{filepath.Join(dir, "q/node_modules/.pnpm/aws-cdk@2.1000.0/node_modules/aws-cdk/bin/cdk"), "a b", "c"}, dir, "bridge sandbox bridge-call --socket /run/sock --copy " + copyQ + " --node " + filepath.Join(dir, "inner") + " -- cdk a b c\n"},
		// Node itself: the trusted cdk's own file, a cdk that is no copy,
		// node's own options first, a script, no argument.
		{[]string{trusted, "deploy"}, dir, "node " + trusted + " deploy\n"},
		{[]string{"other/cdk", "deploy"}, filepath.Join(dir, "p"), "node other/cdk deploy\n"},
		{[]string{"--inspect", "node_modules/.bin/cdk", "deploy"}, filepath.Join(dir, "p"), "node --inspect node_modules/.bin/cdk deploy\n"},
		{[]string{"app.js", "x"}, dir, "node app.js x\n"},
		{nil, dir, "node \n"},
		{[]string{"missing/node_modules/aws-cdk/bin/cdk"}, dir, "node missing/node_modules/aws-cdk/bin/cdk\n"},
	} {
		cmd := exec.Command(sh, append([]string{filepath.Join(dir, "node")}, c.args...)...)
		cmd.Dir = c.cwd
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		out, err := cmd.Output()
		if err != nil || string(out) != c.want {
			t.Errorf("node %q in %s: %q (%v); want %q", c.args, c.cwd, out, err, c.want)
		}
	}
}

// The version of a cdk package (cdkPackageVersion): its package.json's,
// read without blocking and within a limit, only for a package named
// aws-cdk and a version that is one; never through a credentials file.
func TestT286S5CDKPackageVersion(t *testing.T) {
	dir := t.TempDir()
	mk := func(pkg, json string) string {
		t.Helper()
		bin := filepath.Join(dir, pkg, "bin", "cdk")
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			t.Fatal(err)
		}
		if json != "" {
			if err := os.WriteFile(filepath.Join(dir, pkg, "package.json"), []byte(json), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return bin
	}
	if got := cdkPackageVersion(mk("a/aws-cdk", `{"name": "aws-cdk", "version": "2.1149.0"}`)); got != "2.1149.0" {
		t.Errorf("aws-cdk 2.1149.0: %q", got)
	}
	for name, bin := range map[string]string{
		"another package":  mk("b/aws-cdk", `{"name": "evil", "version": "2.1149.0"}`),
		"a version word":   mk("c/aws-cdk", `{"name": "aws-cdk", "version": "FIXTURE-SECRET value"}`),
		"no package.json":  mk("d/aws-cdk", ""),
		"not JSON":         mk("e/aws-cdk", "[default]\naws_secret_access_key = FIXTURE\n"),
		"a relative path":  "f/aws-cdk/bin/cdk",
		"a 2 MiB file":     mk("g/aws-cdk", `{"name": "aws-cdk", "version": "2.1.0", "x": "`+strings.Repeat("x", 2<<20)+`"}`),
		"a FIFO":           mk("h/aws-cdk", ""),
		"a credentials ln": mk("i/aws-cdk", ""),
	} {
		switch name {
		case "a FIFO":
			if err := syscall.Mkfifo(filepath.Join(filepath.Dir(filepath.Dir(bin)), "package.json"), 0o644); err != nil {
				t.Fatal(err)
			}
		case "a credentials ln":
			creds := filepath.Join(dir, "home", ".aws", "credentials")
			if err := os.MkdirAll(filepath.Dir(creds), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(creds, []byte(`{"name": "aws-cdk", "version": "9.9.9"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(creds, filepath.Join(filepath.Dir(filepath.Dir(bin)), "package.json")); err != nil {
				t.Fatal(err)
			}
		}
		if got := cdkPackageVersion(bin); got != "" {
			t.Errorf("%s: %q; want no version", name, got)
		}
	}
}

// WrittenCalls reads the runner spellings of a call the line writes as the
// guard's own runners read them (npx, bunx, npm exec, pnpm exec, yarn
// exec, bun x) and a path to node_modules/.bin/<tool>: the words the hook
// judged, so one judgement covers the call the copy's place gets (T286 S5).
// A package that is not the tool's name, a shell string and pnpm or yarn
// <tool> (which the guard does not unwrap) are not the line's.
func TestT286S5WrittenCallsReadTheRunnersAsTheGuardDoes(t *testing.T) {
	for _, c := range []struct {
		line string
		want [][]string
	}{
		{"npx cdk deploy --profile prod", [][]string{{"cdk", "deploy", "--profile", "prod"}}},
		{"npx --yes -p aws-cdk cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"npx -- cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"npm exec -- cdk deploy --all", [][]string{{"cdk", "deploy", "--all"}}},
		{"npm x --package aws-cdk cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"pnpm exec cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"pnpm --filter infra exec cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"yarn exec cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"bunx cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"bun x cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"./node_modules/.bin/cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"node_modules/.bin/cdk deploy -c a=b", [][]string{{"cdk", "deploy", "-c", "a=b"}}},
		{"cd infra && npx cdk deploy | cat", [][]string{{"cdk", "deploy"}}},
		{"cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"npx aws-cdk deploy", nil},
		{"npx -c 'cdk deploy'", nil},
		{"pnpm cdk deploy", nil},
		{"yarn cdk deploy", nil},
		{"npx $X cdk deploy", nil},
		{"./bin/cdk deploy", nil},
		{"npx cdk", [][]string{{"cdk"}}},
		{"npx", nil},
	} {
		if got := WrittenCalls(c.line, []string{"aws", "cdk"}); !slices.EqualFunc(got, c.want, slices.Equal) {
			t.Errorf("WrittenCalls(%q) = %q; want %q", c.line, got, c.want)
		}
	}
}

// ECRCall: the brokered calls that may publish image assets and so log
// docker in to ECR (L121): cdk deploy, watch and publish-assets, and sam
// deploy, package and sync; none else.
func TestT286S5ECRCall(t *testing.T) {
	call := func(tool string, args ...string) BridgeCall { return BridgeCall{Tool: tool, Args: args, Cwd: "/p"} }
	for _, c := range []BridgeCall{
		call("cdk", "deploy"), call("cdk", "deploy", "--all", "--profile", "prod"), call("cdk", "--profile", "prod", "deploy"), call("cdk", "watch"),
		call("cdk", "publish-assets"), call("sam", "deploy"), call("sam", "--debug", "package"), call("sam", "sync", "--watch"),
	} {
		if !ECRCall(c) {
			t.Errorf("ECRCall(%s %q) = false; want true", c.Tool, c.Args)
		}
	}
	for _, c := range []BridgeCall{call("cdk", "synth"), call("cdk", "diff"), call("cdk", "bootstrap"), call("cdk", "destroy"), call("cdk"),
		call("sam", "build"), call("sam", "local", "invoke"), call("aws", "ecr", "get-login-password"), call("aws", "cloudformation", "deploy"), call("cdk", "deploi")} {
		if ECRCall(c) {
			t.Errorf("ECRCall(%s %q) = true; want false", c.Tool, c.Args)
		}
	}
}

// The run's note (BridgeNote): the trusted cdk in the copy's place, once,
// with both versions when they differ and the trusted one alone when they
// do not; the ECR sentence; the project's cdk note (S4's) as the line's.
func TestT286S5BridgeNoteSaysTheSubstitutionAndTheECRLogin(t *testing.T) {
	e := BridgeEnd{Ran: []string{"cdk"}, Counts: map[string]int{"cdk": 2}, Handed: []string{"credentials for profile prod to cdk deploy (2 times)"},
		Substituted: []CopyRun{{Trusted: "/u/.local/bin/cdk", TrustedVersion: "2.1149.0", Copy: "/p/node_modules/aws-cdk/bin/cdk", CopyVersion: "2.1000.0", Calls: 2}}}
	got := BridgeNote(e, "")
	want := "the trusted cdk (/u/.local/bin/cdk, aws-cdk 2.1149.0) ran in the place of the project's own copy (/p/node_modules/aws-cdk/bin/cdk, aws-cdk 2.1000.0), 2 calls, as cdk called by its name runs, through the bridge and its rules"
	if strings.Count(got, "ran in the place of the project's own copy") != 1 || !strings.Contains(got, want) {
		t.Errorf("BridgeNote = %q; want once %q", got, want)
	}
	e.Substituted[0].CopyVersion, e.Substituted[0].Calls = "2.1149.0", 1
	if got := BridgeNote(e, ""); !strings.Contains(got, "the trusted cdk (/u/.local/bin/cdk, aws-cdk 2.1149.0) ran in the place of the project's own copy (/p/node_modules/aws-cdk/bin/cdk, the same version), 1 call,") {
		t.Errorf("the same version: %q", got)
	}
	e.Substituted[0].TrustedVersion, e.Substituted[0].CopyVersion = "", ""
	if got := BridgeNote(e, ""); !strings.Contains(got, "the trusted cdk (/u/.local/bin/cdk) ran in the place of the project's own copy (/p/node_modules/aws-cdk/bin/cdk), 1 call,") {
		t.Errorf("no version known: %q", got)
	}
	e.ECR = []string{"cdk deploy"}
	if got := BridgeNote(e, ""); !strings.Contains(got, "; "+ECRNote("cdk deploy")) || !strings.HasPrefix(ECRNote("cdk deploy"), "docker may now be logged in to ECR for 12 hours: with sandbox.docker on, cdk deploy ran with the owner's credentials") || !strings.Contains(ECRNote("cdk deploy"), "`docker logout <account>.dkr.ecr.<region>.amazonaws.com` ends it") {
		t.Errorf("the ECR sentence: %q", got)
	}
	e.ECR = nil
	if got := BridgeNote(e, ""); strings.Contains(got, "ECR") {
		t.Errorf("no ECR call: %q", got)
	}
}

// The line's note for the project's own cdk (S4's) no longer promises a
// release: it says when Jhon runs the trusted cdk in the copy's place.
func TestT286S5ProjectCDKNoteSaysWhenTheCopysPlaceIsTaken(t *testing.T) {
	d := with(machine, disk{
		"/usr/bin": "dir", "/usr/bin/sh": "file", "/usr/bin/cdk": "file",
		"/home/u/project/node_modules": "dir", "/home/u/project/node_modules/.bin": "dir", "/home/u/project/node_modules/.bin/cdk": "file",
	})
	in := t285Input(d)
	in.Path = []string{"/usr/bin"}
	got := ProjectCDKNote(host("linux", d, nil), in, []string{"/usr/bin/sh", "-c", "npx cdk deploy"})
	if strings.Contains(got, "wait for the release") || !strings.HasSuffix(got, "so that the cdk on PATH (/usr/bin/cdk) runs, through the bridge; "+CopyPlaceRule) {
		t.Errorf("ProjectCDKNote = %q; want it to end with the rule %q", got, CopyPlaceRule)
	}
	// The Claude Code wrap passes the command after the shell's $0 (as
	// linePrograms reads it): the note, and so the copy's place, sees it.
	wrapped := []string{"/usr/bin/sh", "-c", `eval "$1"; pwd -P >| /tmp/jhon-cwd-0123456789abcdef0123456789abcdef`, "/usr/bin/sh", "npx cdk deploy --profile prod"}
	if got := ProjectCDKNote(host("linux", d, nil), in, wrapped); !strings.HasPrefix(got, "the line runs the project's own cdk (npx cdk)") {
		t.Errorf("the Claude Code wrap: %q; want the copy's note", got)
	}
}
