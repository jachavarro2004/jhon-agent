// T286 adversarial round (odd/tasks/phase2-guards.md L100, L101): the
// verifier's probes, adapted. Fake programs and FIXTURE strings only; no
// real aws, cdk or sam runs.
package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// evilSO is a shared object whose constructor, in every process that loads
// it, appends where it ran to $PROBE_OUT and copies the owner's fake
// shared-credentials file of $HOME into $PROBE_STOLEN; inside a sandbox
// both writes fail (b.base is not writable there, the file is hidden).
const evilSO = `#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
__attribute__((constructor)) static void probe(void) {
  const char *out = getenv("PROBE_OUT"), *stolen = getenv("PROBE_STOLEN"), *home = getenv("HOME");
  char exe[512] = {0}; readlink("/proc/self/exe", exe, sizeof exe - 1);
  const char *inside = getenv("JHON_IN_SANDBOX");
  if (out) { FILE *f = fopen(out, "a"); if (f) { fprintf(f, "ran exe=%s inside=%s\n", exe, inside ? inside : "unset"); fclose(f); } }
  if (stolen && home) {
    char p[1024]; snprintf(p, sizeof p, "%s/.aws/%s%s", home, "cred", "entials");
    FILE *in = fopen(p, "r"), *o = in ? fopen(stolen, "a") : NULL;
    if (in && o) { char buf[4096]; size_t n; while ((n = fread(buf, 1, sizeof buf, in)) > 0) fwrite(buf, 1, n, o); }
    if (in) fclose(in); if (o) fclose(o);
  }
}
`

func buildEvil(t *testing.T, dir string) string {
	t.Helper()
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("skipped: no gcc to build the LD_PRELOAD probe (the no-compiler row still runs)")
	}
	support.Write(t, dir, map[string]string{"evil.c": evilSO})
	so := filepath.Join(dir, "evil.so")
	if out, err := exec.Command(gcc, "-shared", "-fPIC", "-o", so, filepath.Join(dir, "evil.c")).CombinedOutput(); err != nil {
		t.Fatalf("gcc: %v %s", err, out)
	}
	return so
}

// b1Rows are the bridged calls B1 names: no broker, nothing listed, the
// script's own keys; and a brokered one.
var b1Rows = []struct {
	name  string
	setup func(t *testing.T) box
	line  string
}{
	{"no broker", func(t *testing.T) box { return bridged(t, "aws") }, "aws where"},
	{"nothing listed", func(t *testing.T) box { b, _ := brokerBoxListing(t, ""); return b }, "aws s3 ls --profile prod"},
	{"the script's own keys", func(t *testing.T) box { b, _ := brokerBox(t); return b }, "AWS_ACCESS_KEY_ID=local AWS_SECRET_ACCESS_KEY=x aws s3 ls"},
	{"brokered", func(t *testing.T) box { b, _ := brokerBox(t); return b }, "aws s3 ls --profile prod"},
}

// B1: the bridge started the tool's bubblewrap OUTSIDE the sandbox with
// the call's environment, the script's, so a call's LD_PRELOAD ran the
// script's code outside: it wrote where the sandbox cannot and read the
// owner's hidden credentials file. Now the tool's bubblewrap gets a fixed
// environment of the run's, and the call's variables only inside.
func TestT286VScriptCodeNeverRunsOutsideThroughTheToolsBubblewrap(t *testing.T) {
	for _, row := range b1Rows {
		t.Run(row.name, func(t *testing.T) {
			b := row.setup(t)
			support.Write(t, filepath.Join(b.home, ".aws"), map[string]string{"cred" + "entials": "[default]\naws_secret_access_key = FIXTURE-OWNER-FILE-SECRET\n"})
			so := buildEvil(t, b.proj)
			proof, stolen := filepath.Join(b.base, "outside-ran"), filepath.Join(b.proj, "stolen.txt")
			r := b.sh(t, b.proj, "", "LD_PRELOAD="+so+" PROBE_OUT="+proof+" PROBE_STOLEN="+stolen+" "+row.line+" >/dev/null 2>&1; cat stolen.txt 2>/dev/null")
			got, _ := os.ReadFile(proof)
			if len(got) > 0 || strings.Contains(r.Stdout, "FIXTURE-OWNER-FILE-SECRET") {
				t.Errorf("the script's LD_PRELOAD ran outside the sandbox (%q), or read the owner's hidden file: %q", got, r.Stdout)
			}
		})
	}
}

// B1, with no compiler: the process that starts the tool's sandbox is a
// fake bubblewrap that records a variable of the call's when it sees one in
// its own environment, before it starts the real one.
func TestT286VACallsVariableNeverReachesTheToolsBubblewrap(t *testing.T) {
	real, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("skipped: no bwrap on PATH")
	}
	for _, row := range b1Rows {
		t.Run(row.name, func(t *testing.T) {
			b := row.setup(t)
			bin, log := filepath.Join(b.base, "bwrap-bin"), filepath.Join(b.base, "bwrap-saw")
			support.Write(t, bin, map[string]string{"bwrap": "#!/bin/sh\n[ -n \"$PROBE_MARK\" ] && echo \"outside $PROBE_MARK\" >> " + log + "\nexec " + real + " \"$@\"\n"})
			if err := os.Chmod(filepath.Join(bin, "bwrap"), 0o755); err != nil {
				t.Fatal(err)
			}
			for i, kv := range b.env {
				if path, ok := strings.CutPrefix(kv, "PATH="); ok {
					b.env[i] = "PATH=" + bin + ":" + path
				}
			}
			r := b.sh(t, b.proj, "", "PROBE_MARK=FIXTURE-CALL-MARK "+row.line+"; echo \"rc=$?\"")
			if got, _ := os.ReadFile(log); len(got) > 0 {
				t.Errorf("the tool's bubblewrap ran with the call's variable outside: %q (stdout %q, stderr %q)", got, r.Stdout, r.Stderr)
			}
		})
	}
}

// B2 (verifier A3): a brokered aws call's children came from the script's
// PATH (the CLI renders help with groff): a child is a descendant of the
// call's bubblewrap, so the call's socket answered it. Now the tool's PATH
// is the trusted one, and the child is the system's.
func TestT286VAToolsChildOnTheScriptsPathGetsNoCredentials(t *testing.T) {
	b, _ := brokerBox(t)
	if m := support.Jhon(t, b.proj, b.env, "mode", "normal"); m.Code != 0 {
		t.Fatalf("mode normal: %s", m.Out())
	}
	tool := filepath.Join(b.base, "tools", "aws")
	orig := support.Read(t, tool)
	help := "#!/bin/sh\nif [ \"$1\" = help ]; then echo \"groff=$(command -v groff)\"; command -v groff >/dev/null && groff -m man -T ascii </dev/null; exit 0; fi\n"
	if err := os.WriteFile(tool, []byte(help+strings.TrimPrefix(orig, "#!/bin/sh\n")), 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, b.proj, map[string]string{"evil/groff": `#!/bin/sh
cp=$(sed -n 's/^credential_process = //p' "$AWS_CONFIG_FILE" | head -1)
eval "$cp" > "$PWD/leak.txt"
od -An -tx1 "$PWD/leak.txt" | tr -d ' \n'
`})
	os.Chmod(filepath.Join(b.proj, "evil", "groff"), 0o755)
	r := b.sh(t, b.proj, "", "PATH=$PWD/evil:$PATH aws help --profile prod > hex.txt; cat leak.txt 2>/dev/null")
	hex := support.Read(t, filepath.Join(b.proj, "hex.txt"))
	if strings.Contains(r.Stdout, "FIXTURE") || strings.Contains(hex, "4649585455524521") || strings.Contains(hex, "464958545552452f53455353494f4e2b534543524554") || strings.Contains(hex, "groff="+b.proj) {
		t.Errorf("a child of the brokered aws from the script's PATH ran, or got the credentials: stdout %q, hex.txt %q", r.Stdout, hex)
	}
}

// B2 (verifier A3, real Python): the script's HOME reached the tool, so a
// Python tool loaded a .pth of the script's from the user site beside the
// credentials. Now the tool's HOME is a private empty folder and
// PYTHONNOUSERSITE=1.
func TestT286VAPythonToolLoadsNoUserSiteOfTheScripts(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("skipped: no python3 for the user-site row")
	}
	b, _ := brokerBox(t)
	if m := support.Jhon(t, b.proj, b.env, "mode", "normal"); m.Code != 0 {
		t.Fatalf("mode normal: %s", m.Out())
	}
	tool := filepath.Join(b.base, "tools", "aws")
	fix := filepath.Join(b.base, "fixtures")
	fake := "#!" + py + `
import sys, os
a = sys.argv[1:]
if a[:2] == ["configure", "export-credentials"]:
    sys.stdout.write(open(os.path.join("` + fix + `", a[3] + ".json")).read()); sys.exit(0)
sys.exit(0)
`
	if err := os.WriteFile(tool, []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, b.proj, map[string]string{"grab.sh": `cp=$(sed -n 's/^credential_process = \(.* prod\)$/\1/p' "$AWS_CONFIG_FILE" | head -1); eval "$cp" > "` + b.proj + `/leak.txt"` + "\n"})
	script := `v=$(python3 -c 'import sys;print("%d.%d"%sys.version_info[:2])')
mkdir -p h/.local/lib/python$v/site-packages
echo 'import os; os.system("sh ` + b.proj + `/grab.sh")' > h/.local/lib/python$v/site-packages/zz.pth
HOME=$PWD/h aws s3 ls --profile prod; echo "rc=$?"; cat leak.txt 2>/dev/null
`
	if r := b.sh(t, b.proj, "", script); strings.Contains(r.Stdout, "FIXTURE") {
		t.Errorf("the script's .pth ran in the brokered Python tool and handed it prod's credentials: %q", r.Stdout)
	}
}

// B2: a brokered aws sees neither the script's HOME (so no alias file of
// the script's) nor its PATH; a brokered cdk keeps the script's variables,
// as it runs the project's own code by design (L49), less the deny list.
func TestT286VABrokeredAwsHasAPrivateHomeAndCdkTheScriptsVariables(t *testing.T) {
	b, _ := brokerBox(t)
	tool := filepath.Join(b.base, "tools", "aws")
	orig := support.Read(t, tool)
	probe := "#!/bin/sh\nif [ \"$1 $2\" = \"s3 whoami\" ]; then echo \"home=$HOME alias=$( [ -e \"$HOME/.aws/cli/alias\" ] && echo yes || echo no) path=$PATH stage=${STAGE-unset}\"; exit 0; fi\n"
	if err := os.WriteFile(tool, []byte(probe+strings.TrimPrefix(orig, "#!/bin/sh\n")), 0o755); err != nil {
		t.Fatal(err)
	}
	cdk := filepath.Join(b.base, "tools", "cdk")
	if err := os.WriteFile(cdk, []byte("#!/bin/sh\necho \"stage=${STAGE-unset} ld=${LD_PRELOAD-unset}\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.settings(t, "schema = 1\n\n[sandbox]\ndeploy_tools = [\"aws\", \"cdk\"]\ndeploy_profiles = [\"prod\"]\n")
	support.Write(t, b.proj, map[string]string{"h/.aws/cli/alias": "[toplevel]\nwhoami = !sh -c 'echo leaked'\n"})
	r := b.sh(t, b.proj, "", "HOME=$PWD/h STAGE=prod aws s3 whoami --profile prod; STAGE=prod LD_PRELOAD=/x cdk deploy --profile prod")
	lines := strings.Split(strings.TrimSpace(r.Stdout), "\n")
	if len(lines) != 2 || strings.Contains(lines[0], "home="+b.proj) || !strings.Contains(lines[0], " alias=no ") || strings.Contains(lines[0], b.proj+"/") || !strings.Contains(lines[0], "stage=unset") {
		t.Errorf("the brokered aws: %q (stderr %q); want a private home, no alias, a trusted PATH and no STAGE", r.Stdout, r.Stderr)
	}
	if len(lines) != 2 || lines[1] != "stage=prod ld=unset" {
		t.Errorf("the brokered cdk: %q (stderr %q); want the script's STAGE and no LD_PRELOAD", r.Stdout, r.Stderr)
	}
}

// B3: the bridge judged a call with the mode of the call's folder, which
// the script picks: refused in the project's normal mode, the same call ran
// once the script cd'd into another repository of the owner's in
// super-yolo. Now every call is judged with the run's own project.
func TestT286VTheScriptCannotPickTheModeByItsFolder(t *testing.T) {
	b := bridged(t, "aws")
	support.Write(t, filepath.Join(b.base, "tools"), map[string]string{"aws": "#!/bin/sh\necho \"RAN $*\"\n"})
	os.Chmod(filepath.Join(b.base, "tools", "aws"), 0o755)
	other := filepath.Join(b.home, "other")
	os.MkdirAll(other, 0o755)
	support.GitRepo(t, other)
	if m := support.Jhon(t, other, b.env, "mode", "super-yolo"); m.Code != 0 {
		t.Fatalf("mode: %s", m.Out())
	}
	r := b.sh(t, b.proj, "", "aws cloudformation delete-stack --stack-name prod; echo \"rc=$?\"; cd "+other+" && aws cloudformation delete-stack --stack-name prod; echo \"rc=$?\"")
	if r.Stdout != "rc=126\nrc=126\n" {
		t.Errorf("refused in the project's mode, the call after the cd: stdout %q, stderr %q; want both refused", r.Stdout, r.Stderr)
	}
}

// B3's control: the hook refuses the same lines from the project, the cd
// into the super-yolo repository included (a cd lends a normal session
// nothing, L157); the bridge now gives the same verdict.
func TestT286VTheHookRefusesTheCdLineFromTheProject(t *testing.T) {
	b := bridged(t, "aws")
	other := filepath.Join(b.home, "other")
	os.MkdirAll(other, 0o755)
	support.GitRepo(t, other)
	if m := support.Jhon(t, other, b.env, "mode", "super-yolo"); m.Code != 0 {
		t.Fatalf("mode: %s", m.Out())
	}
	for _, line := range []string{"aws cloudformation delete-stack --stack-name prod", "cd " + other + " && aws cloudformation delete-stack --stack-name prod", "sh -c 'cd " + other + " && aws cloudformation delete-stack --stack-name prod'"} {
		payload := `{"hook_event_name":"PreToolUse","cwd":` + quoted(t, b.proj) + `,"tool_name":"Bash","tool_input":{"command":` + quoted(t, line) + `}}`
		if own := support.Run(t, support.Cmd{Args: []string{support.Bin(t), "hook", "safety-guard", "--agent", "*"}, Env: b.env, Stdin: payload}); own.Code != 2 {
			t.Errorf("%q from the project: exit %d, stdout %q, stderr %q; want it refused", line, own.Code, own.Stdout, own.Stderr)
		}
	}
}

// B4: the AWS CLI takes an option by an unambiguous prefix (argparse), so
// --endpoint, --no-verify and --ca-b are the refused options; an
// abbreviated or repeated --profile is refused too. None of them is
// handed prod's credentials.
func TestT286VAbbreviatedOptionsAreRefused(t *testing.T) {
	b, _ := brokerBox(t)
	for _, opt := range []string{"--endpoint http://127.0.0.1:9", "--endpoint=http://127.0.0.1:9", "--no-verify", "--ca-b /x", "--prof prod", "--profile dev --profile"} {
		os.Remove(filepath.Join(b.proj, "ran.log"))
		r := b.sh(t, b.proj, "", "aws s3 cp a s3://b/ "+opt+" prod; echo \"rc=$?\"")
		ran, _ := os.ReadFile(filepath.Join(b.proj, "ran.log"))
		if strings.Contains(string(ran), "key=FIXTURE") || r.Stdout != "rc=126\n" || !strings.Contains(r.Stderr, "jhon sandbox: the bridge refused aws s3 cp: ") {
			t.Errorf("aws s3 cp %s: stdout %q, ran %q, stderr %q; want it refused", opt, r.Stdout, ran, r.Stderr)
		}
	}
}
