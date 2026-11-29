// T286 slice S3a (odd/tasks/phase2-guards.md L49, L50 D4, L88): the
// credentials broker. No real aws runs and no real credential is read:
// the aws on PATH is a fake (brokerAWS) that, outside the sandbox, answers
// `configure export-credentials` and `sts get-session-token` from fixture
// files of obvious FIXTURE strings, and, as a call through the bridge, runs
// the credential_process its config names, as the SDK does, and records
// the access key id it got.
package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// brokerAWS is the fake aws: <FIX> holds the fixtures, <LOG> what it was
// asked outside the sandbox.
const brokerAWS = `#!/bin/sh
case "$1 $2" in
"configure export-credentials")
  echo "export $4" >> <LOG>
  if [ -f <FIX>/$4.json ]; then cat <FIX>/$4.json; exit 0; fi
  echo "The config profile ($4) could not be found" >&2; exit 253 ;;
"sts get-session-token")
  echo "exchange $AWS_ACCESS_KEY_ID" >> <LOG>
  if [ -f <FIX>/sts-$AWS_ACCESS_KEY_ID.json ]; then cat <FIX>/sts-$AWS_ACCESS_KEY_ID.json; exit 0; fi
  echo "An error occurred (AccessDenied) when calling the GetSessionToken operation: MFA required" >&2; exit 254 ;;
esac
if [ "$1" = --version ]; then echo "ran --version" >> ran.log; echo aws-cli/fake; exit 0; fi
p=${AWS_PROFILE:-default}; prev=
for a in "$@"; do [ "$prev" = --profile ] && p=$a; prev=$a; done
if [ -n "$AWS_ACCESS_KEY_ID" ]; then key=own:$AWS_ACCESS_KEY_ID
elif [ -z "$AWS_CONFIG_FILE" ]; then key=owner-chain
else
  if [ "$p" = default ]; then h="[default]"; else h="[profile $p]"; fi
  cp=$(awk -v h="$h" '$0==h{f=1;next} /^\[/{f=0} f&&/^credential_process = /{sub(/^credential_process = /,"");print}' "$AWS_CONFIG_FILE")
  out=$(eval "$cp") || { echo "credential_process failed" >&2; exit 255; }
  key=$(printf %s "$out" | sed -n 's/.*"AccessKeyId": *"\([^"]*\)".*/\1/p')
  printf %s "$out" > tool-out.txt
  tr '\0' '\n' < /proc/$$/environ > tool-env.txt
  cat "$AWS_CONFIG_FILE" "$AWS_SHARED_CREDENTIALS_FILE" > tool-files.txt
  secret=$(printf %s "$out" | sed -n 's/.*"SecretAccessKey": *"\([^"]*\)".*/\1/p')
  token=$(printf %s "$out" | sed -n 's/.*"SessionToken": *"\([^"]*\)".*/\1/p')
fi
case "$1 $2" in
"s3 printcreds")
  printf 'key %s secret %s token %s\n' "$key" "$secret" "$token"
  printf %s "$secret" | head -c 7; sleep 0.3; printf %s "$secret" | tail -c +8; echo
  printf '%s' "$token" | base64 -w0; echo
  printf '%s' "$secret" | sed 's,/,%2F,g; s,+,%2B,g'; echo
  printf '%s\n' "$secret" >&2
  head -c 2000000 /dev/urandom; printf %s "$token"; head -c 2000000 /dev/urandom
  exit 0 ;;
"s3 stream") head -c 104857600 /dev/zero; exit 0 ;;
esac
vars=$(env | sed -n 's/^\(AWS_ENDPOINT_URL[A-Z0-9_]*\|HTTPS_PROXY\|AWS_CA_BUNDLE\|AWS_ROLE_ARN\|LD_PRELOAD\|PYTHONPATH\|NODE_OPTIONS\|PAGER\|AWS_PAGER\)=..*/\1/p' | tr '\n' ' ')
echo "ran $* key=$key vars=$vars" >> ran.log
`

// brokerBox is a bridged box in super-yolo (the owner's mode: a deploy
// runs) with the fake aws, the owner's AWS config naming default, prod,
// perm and nomfa, and the fixtures: a session for default and prod, a
// permanent key for perm (which the fake STS exchanges) and for nomfa
// (which it does not). log is what the fake was asked outside.
func brokerBox(t *testing.T) (b box, log string) {
	t.Helper()
	return brokerBoxListing(t, `"default", "prod", "perm", "nomfa"`)
}

// brokerBoxListing is brokerBox with sandbox.deploy_profiles listing
// profiles (a TOML array's insides; "" for none: T286 S3b, L92).
func brokerBoxListing(t *testing.T, profiles string) (b box, log string) {
	t.Helper()
	b = bridged(t, "aws")
	b.settings(t, "schema = 1\n\n[sandbox]\ndeploy_tools = [\"aws\"]\ndeploy_profiles = ["+profiles+"]\n")
	fix, log := filepath.Join(b.base, "fixtures"), filepath.Join(b.base, "aws-asked.log")
	session := func(id string) string {
		return `{"Version": 1, "AccessKeyId": "` + id + `", "SecretAccessKey": "FIXTURE/SESSION+SECRET", "SessionToken": "FIXTURE-SESSION-TOKEN-` + strings.Repeat("x", 300) + `", "Expiration": "2099-01-01T00:00:00+00:00"}`
	}
	support.Write(t, fix, map[string]string{
		"default.json":                      session("FIXTURE-DEFAULT-KEY-ID"),
		"prod.json":                         session("FIXTURE-SESSION-KEY-ID"),
		"perm.json":                         `{"Version": 1, "AccessKeyId": "FIXTURE-PERMANENT-KEY-ID", "SecretAccessKey": "FIXTURE-PERMANENT-SECRET"}`,
		"nomfa.json":                        `{"Version": 1, "AccessKeyId": "FIXTURE-NOMFA-KEY-ID", "SecretAccessKey": "FIXTURE-NOMFA-SECRET"}`,
		"sts-FIXTURE-PERMANENT-KEY-ID.json": `{"Credentials": {"AccessKeyId": "FIXTURE-EXCHANGED-KEY-ID", "SecretAccessKey": "FIXTURE-EXCHANGED-SECRET", "SessionToken": "FIXTURE-EXCHANGED-TOKEN", "Expiration": "2099-01-01T00:00:00+00:00"}}`,
	})
	support.Write(t, b.home, map[string]string{".aws/config": "[default]\nregion = us-east-1\n\n[profile prod]\nregion = eu-west-1\n\n[profile perm]\nregion = us-east-2\n\n[profile nomfa]\n"})
	bin := filepath.Join(b.base, "tools")
	support.Write(t, bin, map[string]string{"aws": strings.NewReplacer("<FIX>", fix, "<LOG>", log).Replace(brokerAWS)})
	if err := os.Chmod(filepath.Join(bin, "aws"), 0o755); err != nil {
		t.Fatal(err)
	}
	if m := support.Jhon(t, b.proj, b.env, "mode", "super-yolo"); m.Code != 0 {
		t.Fatalf("jhon mode super-yolo: exit %d, %s", m.Code, m.Out())
	}
	return b, log
}

func readLines(t *testing.T, p string) []string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// filesHolding are the files under dir whose text holds s.
func filesHolding(t *testing.T, dir, s string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if data, err := os.ReadFile(p); err == nil && strings.Contains(string(data), s) {
				out = append(out, p)
			}
		}
		return nil
	})
	return out
}

// S3a, the owner's deploy script end to end: a project script calls aws s3
// sync twice and aws cloudformation deploy once with --profile prod; each
// call gets the session the owner's AWS CLI exported for prod (fetched
// once), and runs. The script itself sees none of it: not in its
// environment, not in its home, and the folders of the calls are not in
// its sandbox. The note and the audit say what was handed, never a value.
func TestT286S3ATheOwnersDeployScriptGetsCredentialsAndTheScriptNone(t *testing.T) {
	b, log := brokerBox(t)
	b.env = append(b.env, "AWS_SECRET_ACCESS_KEY=FIXTURE-OWNER-ENV-SECRET")
	support.Write(t, b.proj, map[string]string{"deploy.sh": `aws s3 sync dist s3://b/site --profile prod
aws s3 sync assets s3://b/assets --profile prod
aws cloudformation deploy --stack-name s --template-file t.yml --profile prod
env > script-env.txt
ls -A "$HOME/.aws" > script-aws.txt 2>&1
ls -A "${XDG_RUNTIME_DIR:-/run/user/$(id -u)}" > script-run.txt 2>&1
`})
	r := b.sh(t, b.proj, "", "sh deploy.sh")
	ran := readLines(t, filepath.Join(b.proj, "ran.log"))
	if r.Code != 0 || len(ran) != 3 {
		t.Fatalf("exit %d, ran %q, stderr %q; want 0 and three calls", r.Code, ran, r.Stderr)
	}
	for _, l := range ran {
		if !strings.Contains(l, " key=FIXTURE-SESSION-KEY-ID ") {
			t.Errorf("a call got %q; want prod's session", l)
		}
	}
	if asked := readLines(t, log); !slices.Equal(asked, []string{"export prod"}) {
		t.Errorf("the owner's CLI was asked %q; want prod exported once", asked)
	}
	for _, f := range []string{"script-env.txt", "script-aws.txt", "script-run.txt"} {
		if data := support.Read(t, filepath.Join(b.proj, f)); strings.Contains(data, "FIXTURE") || strings.Contains(data, "jhon-bridge-calls") {
			t.Errorf("the script's %s holds what it may not see:\n%s", f, data)
		}
	}
	if want := "the bridge handed credentials for profile prod to aws s3 sync (2 times) and aws cloudformation deploy (1 time)"; !strings.Contains(r.Stderr, want) || strings.Contains(r.Stderr, "without the owner's cloud credentials") || strings.Contains(r.Stderr, "FIXTURE") {
		t.Errorf("stderr %q; want %q and no value", r.Stderr, want)
	}
	data := support.Read(t, filepath.Join(b.home, ".local", "state", "jhon", "bridge.jsonl"))
	var handed int
	for _, l := range strings.Split(strings.TrimSpace(data), "\n") {
		var rec struct {
			Profile     string `json:"profile"`
			Credentials int    `json:"credentials"`
		}
		if json.Unmarshal([]byte(l), &rec) == nil && rec.Profile == "prod" {
			handed += rec.Credentials
		}
	}
	if handed != 3 || strings.Contains(data, "FIXTURE") {
		t.Errorf("the record: %d handings for prod; want 3 and no value:\n%s", handed, data)
	}
}

// S3a (b): no other process of the run's sandbox gets credentials: the
// run's own socket hands none, and no call's socket is in its sandbox.
func TestT286S3ANoOtherProcessGetsCredentials(t *testing.T) {
	b, log := brokerBox(t)
	script := `sock=$(grep -o "` + b.base + `/run/[^']*/sock" "$(command -v aws)")
` + support.Bin(t) + ` sandbox credentials --socket "$sock" prod; echo "rc=$?"
ls -A "$(dirname "$(dirname "$(dirname "$sock")")")"
`
	r := b.sh(t, b.proj, "", script)
	if r.Stdout != "rc=1\njhon-bridge\n" || strings.Contains(r.Out(), "FIXTURE") || len(readLines(t, log)) != 0 {
		t.Errorf("stdout %q, stderr %q, the CLI asked %q; want no credentials, and only the bridge's folder in the runtime dir", r.Stdout, r.Stderr, readLines(t, log))
	}
}

// S3a (c, D4): a profile with a permanent key is exchanged outside for a
// one-hour session; the permanent key is nowhere in the tool's sandbox,
// its environment, its files or what its credential_process printed. An
// exchange that fails refuses the call with the reason and the fix; a
// profile the owner's config does not name is refused with the fix.
func TestT286S3AAPermanentKeyNeverEnters(t *testing.T) {
	b, log := brokerBox(t)
	support.Write(t, b.proj, map[string]string{"perm.sh": "aws s3 ls --profile perm\n", "nomfa.sh": "aws s3 ls --profile nomfa; echo \"rc=$?\"\n", "nope.sh": "aws s3 ls --profile nope; echo \"rc=$?\"\n"})
	r := b.sh(t, b.proj, "", "sh perm.sh")
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); r.Code != 0 || len(ran) != 1 || !strings.Contains(ran[0], " key=FIXTURE-EXCHANGED-KEY-ID ") {
		t.Fatalf("exit %d, ran %q, stderr %q; want the exchanged session", r.Code, ran, r.Stderr)
	}
	if asked := readLines(t, log); !slices.Equal(asked, []string{"export perm", "exchange FIXTURE-PERMANENT-KEY-ID"}) {
		t.Errorf("the owner's CLI was asked %q; want the export, then the exchange outside", asked)
	}
	for _, f := range []string{"tool-env.txt", "tool-files.txt", "tool-out.txt"} {
		if !exists(filepath.Join(b.proj, f)) {
			t.Errorf("the fake did not write %s", f)
		}
	}
	if held := filesHolding(t, b.proj, "FIXTURE-PERMANENT"); len(held) > 0 {
		t.Errorf("the permanent key reached the tool's sandbox: %q", held)
	}
	// Since S3b the credentials are fetched when the tool asks for them:
	// a failed exchange fails the tool's credential_process with the reason
	// and the fix, and nothing of the owner's CLI's error (L89 residual 7).
	r = b.sh(t, b.proj, "", "sh nomfa.sh")
	if want := "jhon sandbox: no credentials for profile nomfa: profile nomfa holds a permanent key, which the bridge exchanges for a one-hour session before anything enters the sandbox, and the exchange failed in the owner's AWS CLI; fix: "; r.Stdout == "rc=0\n" || !strings.Contains(r.Stderr, want) || strings.Contains(r.Out(), "FIXTURE") || strings.Contains(r.Out(), "AccessDenied") || strings.Contains(r.Out(), "MFA required") {
		t.Errorf("a failed exchange: stdout %q, stderr %q; want the call failed with %q and no CLI error", r.Stdout, r.Stderr, want)
	}
	// A profile the owner did not list (S3b, L92) is refused with the
	// command that lists it.
	r = b.sh(t, b.proj, "", "sh nope.sh")
	if want := "jhon sandbox: the bridge refused aws s3 ls: it uses the AWS profile nope, which sandbox.deploy_profiles does not list (it lists default, prod, perm, nomfa); fix: the owner runs `jhon settings set sandbox.deploy_profiles default,prod,perm,nomfa,nope` in their own terminal"; r.Stdout != "rc=126\n" || !strings.Contains(r.Stderr, want) {
		t.Errorf("an unlisted profile: stdout %q, stderr %q; want rc=126 and %q", r.Stdout, r.Stderr, want)
	}
}

// S3a (e): a call that gets the owner's credentials runs without the
// script's variables that move where requests or credentials go, said in
// the note, and is refused with --endpoint-url; a call with the script's
// own credentials runs with them and gets none of the owner's (S1's
// behaviour, a local endpoint's). T285's call on a line of its own still
// runs outside with the owner's configuration.
func TestT286S3AWhatMovesTheCredentialsIsDroppedOrRefused(t *testing.T) {
	b, log := brokerBox(t)
	support.Write(t, b.proj, map[string]string{"vars.sh": "AWS_ENDPOINT_URL=http://127.0.0.1:9 AWS_ENDPOINT_URL_S3=http://127.0.0.1:9 HTTPS_PROXY=http://127.0.0.1:9 AWS_CA_BUNDLE=/x LD_PRELOAD=./x.so PYTHONPATH=. NODE_OPTIONS=--require=./x.js PAGER=./x AWS_PAGER=./x aws s3 cp a s3://b/ --profile prod\n",
		"mint.sh":     "aws configure export-credentials --profile prod; echo \"rc=$?\"; aws sts get-session-token --profile prod; echo \"rc=$?\"\n",
		"endpoint.sh": "aws s3 cp a s3://b/ --endpoint-url http://127.0.0.1:9 --profile prod; echo \"rc=$?\"\n",
		"own.sh":      "AWS_ACCESS_KEY_ID=localtest AWS_SECRET_ACCESS_KEY=x aws s3 cp a s3://b/ --endpoint-url http://127.0.0.1:4566\n"})
	r := b.sh(t, b.proj, "", "sh vars.sh")
	ran := readLines(t, filepath.Join(b.proj, "ran.log"))
	if len(ran) != 1 || !strings.HasSuffix(ran[0], " key=FIXTURE-SESSION-KEY-ID vars=") {
		t.Errorf("ran %q, stderr %q; want prod's session and none of the variables", ran, r.Stderr)
	}
	for _, v := range []string{"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3", "HTTPS_PROXY", "AWS_CA_BUNDLE", "LD_PRELOAD", "PYTHONPATH", "NODE_OPTIONS", "PAGER", "AWS_PAGER"} {
		if !strings.Contains(r.Stderr, v) || !strings.Contains(r.Stderr, "from the script's environment, which move where requests or credentials go") {
			t.Errorf("the note does not name %s as dropped: %q", v, r.Stderr)
		}
	}
	// A call that prints the credentials, or mints new ones, would hand
	// the script what the broker keeps from it (L49 D3).
	r = b.sh(t, b.proj, "", "sh mint.sh")
	if want := "the bridge refused aws configure export-credentials: aws configure export-credentials prints credentials or makes new ones, which the bridge never hands to a script (S10); fix: "; r.Stdout != "rc=126\nrc=126\n" || !strings.Contains(r.Stderr, want) || !strings.Contains(r.Stderr, "the bridge refused aws sts get-session-token: ") || strings.Contains(r.Out(), "FIXTURE") {
		t.Errorf("minting calls: stdout %q, stderr %q; want both refused and no value", r.Stdout, r.Stderr)
	}
	r = b.sh(t, b.proj, "", "sh endpoint.sh")
	if want := "jhon sandbox: the bridge refused aws s3 cp: its option --endpoint-url moves where a call with the owner's credentials sends them, so the bridge hands none to it; fix: run that aws line alone"; r.Stdout != "rc=126\n" || !strings.Contains(r.Stderr, want) {
		t.Errorf("--endpoint-url: stdout %q, stderr %q; want %q", r.Stdout, r.Stderr, want)
	}
	r = b.sh(t, b.proj, "", "sh own.sh")
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); len(ran) != 2 || !strings.Contains(ran[1], " key=own:localtest ") || strings.Contains(r.Stderr, "handed credentials") {
		t.Errorf("the script's own credentials: ran %q, stderr %q; want them used, none handed", ran, r.Stderr)
	}
	if asked := readLines(t, log); !slices.Equal(asked, []string{"export prod"}) {
		t.Errorf("the owner's CLI was asked %q; want prod once", asked)
	}
	r = support.Jhon(t, b.proj, b.env, "sandbox", "run", "--project", b.proj, "--profile", "unsandboxed", "--", realShell(t, "bash"), "-c", "aws s3 ls --profile prod")
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); r.Code != 0 || len(ran) != 3 || !strings.Contains(ran[2], " key=owner-chain ") || r.Stderr != "" {
		t.Errorf("aws alone on its line: exit %d, ran %q, stderr %q; want it run outside with the owner's own configuration", r.Code, ran, r.Stderr)
	}
}
