package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T286 S4, L117's blockers fixed, end to end with s4Box's fake cdk and sam
// and FIXTURE sessions only (the worker's rows beside the verifier's).

// B1 (iii) and D1 (1): a first word that is none of cdk's commands, and
// cdk refactor with --role-arn (the CLI assumes that role itself), are
// refused for a brokered call; cdk deploy with --role-arn runs (the role is
// CloudFormation's). B3: a cdk.json that is a FIFO refuses the call at
// once instead of holding the bridge.
func TestT286S4BCdkClosedListRefactorAndAFIFO(t *testing.T) {
	b := s4Box(t, `"default", "prod"`)
	// The FIFO is there before the run, so only its kind refuses it.
	if err := os.MkdirAll(filepath.Join(b.proj, "f"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(b.proj, "f", "cdk.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	support.Write(t, b.proj, map[string]string{"s.sh": `cdk deploi --profile prod; echo "rc=$?"
cdk refactor --role-arn arn:aws:iam::111111111111:role/x --profile prod; echo "rc=$?"
cdk deploy --role-arn arn:aws:iam::111111111111:role/cfn --profile prod; echo "rc=$?"
(cd f && timeout 10 cdk deploy --profile prod); echo "rc=$?"
`})
	r := b.sh(t, b.proj, "", "sh s.sh")
	if got, want := rcs(r.Stdout), []string{"rc=126", "rc=126", "rc=0", "rc=126"}; !slices.Equal(got, want) {
		t.Errorf("exits %q; want %q (stderr %q)", got, want, r.Stderr)
	}
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); len(ran) != 1 || !strings.HasPrefix(ran[0], "cdk ran deploy --role-arn") || !strings.HasSuffix(ran[0], " key=FIXTURE-SESSION-KEY-ID") {
		t.Errorf("ran %q; want only cdk deploy --role-arn, with prod's session", ran)
	}
	for _, want := range []string{
		"jhon sandbox: the bridge refused cdk deploi: cdk has no command 'deploi' (aws-cdk 2.1149.0), so the bridge cannot tell which call it is",
		"jhon sandbox: the bridge refused cdk refactor: its option --role-arn names a role, and cdk refactor assumes the role it names itself, with the owner's credentials",
		"jhon sandbox: the bridge refused cdk deploy: its cdk.json (" + b.proj + "/f/cdk.json) is a FIFO, which the bridge does not read",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
}

// D1 (4), from SAM CLI v1.174.1's source: the subcommands it marks
// requires_credentials=False (build, every sam local one, pipeline init)
// and sam init run without the owner's credentials, said in the note; sam
// sync with use_container in a YAML samconfig too; --beta-features is one
// of sam's own options before the subcommand; a samconfig in the folder of
// -t's template, written in the run, refuses the call. sam deploy gets the
// credentials.
func TestT286S4BSamFromItsSource(t *testing.T) {
	b := s4Box(t, `"default", "prod"`)
	support.Write(t, b.proj, map[string]string{
		"y/samconfig.yaml": "version: 0.1\ndefault:\n  sync:\n    parameters:\n      use_container: true\n",
		"s.sh": `sam --beta-features build --profile prod; echo "rc=$?"
sam pipeline init --profile prod; echo "rc=$?"
sam init --location gh:x/y --profile prod; echo "rc=$?"
sam local generate-event s3 put --profile prod; echo "rc=$?"
(cd y && sam sync --profile prod); echo "rc=$?"
sam deploy --profile prod; echo "rc=$?"
mkdir -p infra && printf 'version = 0.1\n' > infra/samconfig.toml
sam deploy -t infra/template.yaml --profile prod; echo "rc=$?"
`})
	r := b.sh(t, b.proj, "", "sh s.sh")
	if got, want := rcs(r.Stdout), []string{"rc=0", "rc=0", "rc=0", "rc=0", "rc=0", "rc=0", "rc=126"}; !slices.Equal(got, want) {
		t.Errorf("exits %q; want %q (stderr %q)", got, want, r.Stderr)
	}
	ran := append(readLines(t, filepath.Join(b.proj, "ran.log")), readLines(t, filepath.Join(b.proj, "y", "ran.log"))...)
	want := []string{"sam ran --beta-features build --profile prod key=none", "sam ran pipeline init --profile prod key=none", "sam ran init --location gh:x/y --profile prod key=none",
		"sam ran local generate-event s3 put --profile prod key=none", "sam ran deploy --profile prod key=FIXTURE-SESSION-KEY-ID", "sam ran sync --profile prod key=none"}
	if !slices.Equal(ran, want) {
		t.Errorf("ran %q; want %q", ran, want)
	}
	for _, w := range []string{"the bridge handed no credentials to sam (sam build needs no credentials", "sam pipeline init needs no credentials", "sam init needs no credentials",
		"sam sync with use_container in samconfig.yaml builds in a container",
		"jhon sandbox: the bridge refused sam deploy: its samconfig.toml (" + b.proj + "/infra/samconfig.toml) changed while this run ran"} {
		if !strings.Contains(r.Stderr, w) {
			t.Errorf("stderr lacks %q:\n%s", w, r.Stderr)
		}
	}
}
