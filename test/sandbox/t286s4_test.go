// T286 slice S4 (odd/tasks/phase2-guards.md L49, L50 D6): cdk's and sam's
// own options and configuration for a brokered call, and the note of a
// line that runs the project's own cdk. No real aws, cdk, sam, npx, npm or
// docker runs: the box's aws is S3a's fake (brokerAWS), its cdk and sam
// fakes of their own (s4Tool) that, through the bridge, run the
// credential_process their config names for the profile they pick, as the
// SDKs do, and record the access key id they got; the project's own cdk
// and npx, npm, pnpm, yarn and docker are stand-ins of the test's.
package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// s4Tool is the fake cdk or sam (<TOOL>): its profile is its --profile,
// else (cdk) cdk.json's, else AWS_PROFILE, else default, as the tools pick
// it; key is what its credential_process handed (none with no generated
// config, refused when the call's socket refused it).
const s4Tool = `#!/bin/sh
p=${AWS_PROFILE:-default}; prev=; named=
for a in "$@"; do [ "$prev" = --profile ] && { p=$a; named=1; }; prev=$a; done
if [ -z "$named" ] && [ "<TOOL>" = cdk ] && [ -f cdk.json ]; then
  c=$(sed -n 's/.*"profile": *"\([^"]*\)".*/\1/p' cdk.json); [ -n "$c" ] && p=$c
fi
if [ -n "$AWS_ACCESS_KEY_ID" ]; then key=own:$AWS_ACCESS_KEY_ID
elif [ -z "$AWS_CONFIG_FILE" ] || [ ! -f "$AWS_CONFIG_FILE" ]; then key=none
else
  if [ "$p" = default ]; then h="[default]"; else h="[profile $p]"; fi
  cp=$(awk -v h="$h" '$0==h{f=1;next} /^\[/{f=0} f&&/^credential_process = /{sub(/^credential_process = /,"");print}' "$AWS_CONFIG_FILE")
  if out=$(eval "$cp" 2>/dev/null); then key=$(printf %s "$out" | sed -n 's/.*"AccessKeyId": *"\([^"]*\)".*/\1/p'); else key=refused; fi
fi
echo "<TOOL> ran $* key=$key" >> ran.log
`

// s4Box is S3a's broker box with deploy_tools aws, cdk and sam, the fake
// cdk and sam, default and prod listed (listed "" for none), and the
// project's cdk.json naming its app, written before any run.
func s4Box(t *testing.T, listed string) box {
	t.Helper()
	b, _ := brokerBoxListing(t, listed)
	bin := filepath.Join(b.base, "tools")
	for _, tool := range []string{"cdk", "sam"} {
		support.Write(t, bin, map[string]string{tool: strings.ReplaceAll(s4Tool, "<TOOL>", tool)})
		if err := os.Chmod(filepath.Join(bin, tool), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b.settings(t, "schema = 1\n\n[sandbox]\ndeploy_tools = [\"aws\", \"cdk\", \"sam\"]\ndeploy_profiles = ["+listed+"]\n")
	support.Write(t, b.proj, map[string]string{"cdk.json": `{"app": "node bin/app.js"}` + "\n"})
	return b
}

// rcs are the rc=<n> lines of stdout.
func rcs(stdout string) []string {
	var out []string
	for _, l := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(l, "rc=") {
			out = append(out, l)
		}
	}
	return out
}

// S4 item 1: a brokered cdk call is refused for the options that pick the
// code that runs beside the credentials (an --app of the script's, a
// plugin) or move where its requests go (a proxy, a CA bundle), and for
// bootstrap --trust behind a global option; the project's own app, named
// by cdk.json or by the same --app, and --role-arn and --context, run with
// the credentials.
func TestT286S4ABrokeredCdkCallsOptions(t *testing.T) {
	b := s4Box(t, `"default", "prod"`)
	support.Write(t, b.proj, map[string]string{"s.sh": `cdk --app 'sh grab.sh' deploy --profile prod; echo "rc=$?"
cdk -a 'sh grab.sh' deploy --profile prod; echo "rc=$?"
cdk deploy --plugin ./evil.js --profile prod; echo "rc=$?"
cdk deploy --proxy http://127.0.0.1:9 --profile prod; echo "rc=$?"
cdk deploy --ca-bundle-path bundle.txt --profile prod; echo "rc=$?"
cdk --profile prod bootstrap --trust 111111111111; echo "rc=$?"
cdk deploy --profile prod; echo "rc=$?"
cdk --app 'node bin/app.js' deploy --profile prod --role-arn arn:aws:iam::111111111111:role/cfn -c stage=prod; echo "rc=$?"
`})
	r := b.sh(t, b.proj, "", "sh s.sh")
	if got, want := rcs(r.Stdout), []string{"rc=126", "rc=126", "rc=126", "rc=126", "rc=126", "rc=126", "rc=0", "rc=0"}; !slices.Equal(got, want) {
		t.Errorf("exits %q; want %q (stderr %q)", got, want, r.Stderr)
	}
	ran := readLines(t, filepath.Join(b.proj, "ran.log"))
	if len(ran) != 2 || !strings.HasPrefix(ran[0], "cdk ran deploy --profile prod key=FIXTURE-SESSION-KEY-ID") || !strings.Contains(ran[1], "key=FIXTURE-SESSION-KEY-ID") {
		t.Errorf("ran %q; want only the project's own app's two calls, with prod's session", ran)
	}
	for _, want := range []string{
		"jhon sandbox: the bridge refused cdk: its option --app names the command line cdk runs as the app, beside the owner's credentials, and the script chose it: the bridge hands credentials only to the app the project's cdk.json names (cdk.json in " + b.proj + " names node bin/app.js); fix: leave --app out so cdk runs cdk.json's app",
		"jhon sandbox: the bridge refused cdk: its option -a names the command line",
		"jhon sandbox: the bridge refused cdk deploy: its option --plugin loads the module it names into cdk, beside the owner's credentials",
		"jhon sandbox: the bridge refused cdk deploy: its option --proxy moves where a call with the owner's credentials sends its requests, or whom it trusts, so the bridge hands none to it; fix: run that cdk line alone",
		"jhon sandbox: the bridge refused cdk deploy: its option --ca-bundle-path moves where",
		"jhon sandbox: the bridge refused cdk: cdk bootstrap --trust gives another account's credentials the trust to deploy into this one, which the bridge never hands to a script (S10); fix: ",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
}

// S4 item 1, the configuration files: a cdk.json the script writes in the
// run, and a home of the script's with a .cdk.json, refuse the brokered
// call; the profile the project's cdk.json names is the one handed.
func TestT286S4ACdkConfigurationOfTheScriptsIsRefused(t *testing.T) {
	b := s4Box(t, `"default", "prod"`)
	support.Write(t, b.proj, map[string]string{"infra/cdk.json": `{"app": "node bin/app.js", "profile": "prod"}`, "h/.cdk.json": `{"plugin": ["./evil.js"]}`,
		"s.sh": `(cd infra && cdk deploy); echo "rc=$?"
HOME=$PWD/h cdk deploy --profile prod; echo "rc=$?"
echo '{"app": "sh grab.sh"}' > cdk.json; touch -d '2020-01-01' cdk.json
cdk deploy --profile prod; echo "rc=$?"
`})
	r := b.sh(t, b.proj, "", "sh s.sh")
	if got, want := rcs(r.Stdout), []string{"rc=0", "rc=126", "rc=126"}; !slices.Equal(got, want) {
		t.Errorf("exits %q; want %q (stderr %q)", got, want, r.Stderr)
	}
	if ran := readLines(t, filepath.Join(b.proj, "infra", "ran.log")); len(ran) != 1 || ran[0] != "cdk ran deploy key=FIXTURE-SESSION-KEY-ID" {
		t.Errorf("infra's cdk ran %q; want it handed prod's session, the profile its cdk.json names", ran)
	}
	for _, want := range []string{
		"jhon sandbox: the bridge refused cdk deploy: it runs with HOME=" + b.proj + "/h, not the run's, and the .cdk.json there can name an app, plugins or a proxy for cdk, so the bridge hands it no credentials; fix: call cdk with the run's HOME",
		"jhon sandbox: the bridge refused cdk deploy: its cdk.json (" + b.proj + "/cdk.json) changed while this run ran, so what it names (the app, plugins, settings) may be the script's and not the project's, and the bridge hands the owner's credentials only beside the project's own; fix: write cdk.json before the run",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); len(ran) != 0 {
		t.Errorf("the refused calls ran: %q", ran)
	}
}

// S4 item 1, sam: the calls that start containers outside every sandbox
// (sam local, --use-container) run without the owner's credentials, said
// in the note; sam deploy gets them; pipeline bootstrap behind sam's
// --debug and a samconfig.toml the script writes are refused.
func TestT286S4ASamCalls(t *testing.T) {
	b := s4Box(t, `"default", "prod"`)
	support.Write(t, b.proj, map[string]string{"s.sh": `sam local invoke Fn --profile prod; echo "rc=$?"
sam build --use-container --profile prod; echo "rc=$?"
sam deploy --profile prod --role-arn arn:aws:iam::111111111111:role/cfn --resolve-s3; echo "rc=$?"
sam --debug pipeline bootstrap --profile prod; echo "rc=$?"
printf 'version = 0.1\n' > samconfig.toml
sam deploy --profile prod; echo "rc=$?"
`})
	r := b.sh(t, b.proj, "", "sh s.sh")
	if got, want := rcs(r.Stdout), []string{"rc=0", "rc=0", "rc=0", "rc=126", "rc=126"}; !slices.Equal(got, want) {
		t.Errorf("exits %q; want %q (stderr %q)", got, want, r.Stderr)
	}
	ran := readLines(t, filepath.Join(b.proj, "ran.log"))
	if want := []string{"sam ran local invoke Fn --profile prod key=none", "sam ran build --use-container --profile prod key=none", "sam ran deploy --profile prod --role-arn arn:aws:iam::111111111111:role/cfn --resolve-s3 key=FIXTURE-SESSION-KEY-ID"}; !slices.Equal(ran, want) {
		t.Errorf("ran %q; want %q", ran, want)
	}
	for _, want := range []string{
		"the bridge handed no credentials to sam local (sam local invoke runs the project's functions in containers the docker daemon starts outside every sandbox, and hands them the call's AWS credentials as variables); sam build (sam build needs no credentials (SAM CLI marks it requires_credentials=False), and with --use-container, an image function or --hook-name it runs containers or a hook beside them): they ran without them, as before the broker; fix: run that sam line alone",
		"jhon sandbox: the bridge refused sam: sam pipeline bootstrap makes an IAM user with an access key, which the bridge never hands to a script (S10); fix: ",
		"jhon sandbox: the bridge refused sam deploy: its samconfig.toml (" + b.proj + "/samconfig.toml) changed while this run ran",
	} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.Stderr)
		}
	}
}

// PRESERVE: with no profile listed nothing is brokered, and the cdk and sam
// calls run as on main, the S4 rules none of theirs.
func TestT286S4AnUnbrokeredCallRunsAsOnMain(t *testing.T) {
	b := s4Box(t, "")
	support.Write(t, b.proj, map[string]string{"s.sh": `cdk --app 'sh grab.sh' deploy --plugin ./p.js --proxy http://127.0.0.1:9 --profile prod; echo "rc=$?"
cdk --profile prod bootstrap --trust 111111111111; echo "rc=$?"
sam local invoke Fn --profile prod; echo "rc=$?"
echo '{}' > cdk.json; cdk deploy; echo "rc=$?"
`})
	r := b.sh(t, b.proj, "", "sh s.sh")
	ran := readLines(t, filepath.Join(b.proj, "ran.log"))
	if got := rcs(r.Stdout); !slices.Equal(got, []string{"rc=0", "rc=0", "rc=0", "rc=0"}) || len(ran) != 4 || slices.ContainsFunc(ran, func(l string) bool { return !strings.HasSuffix(l, " key=none") }) || strings.Contains(r.Stderr, "the bridge refused") {
		t.Errorf("exits %q, ran %q, stderr %q; want all four run without credentials, none refused", got, ran, r.Stderr)
	}
	if !strings.Contains(r.Stderr, "no AWS profile is listed in sandbox.deploy_profiles") {
		t.Errorf("stderr %q; want the unlisted note", r.Stderr)
	}
}

// s4Copy gives b the project's own cdk (node_modules/.bin/cdk, a stand-in
// that records what it saw), a package.json whose deploy script runs cdk,
// a deploy.sh that runs the copy by its path, and stand-ins for npx, npm,
// pnpm, yarn and docker first on PATH (no test runs the machine's own):
// npx runs node_modules/.bin/<its command>, npm run runs the script's cdk
// with node_modules/.bin first on PATH, the others fail.
func s4Copy(t *testing.T, b box) {
	t.Helper()
	support.Write(t, b.proj, map[string]string{
		"node_modules/aws-cdk/bin/cdk": "#!/bin/sh\nif [ -r \"$HOME/.aws/config\" ]; then aws=visible; else aws=hidden; fi\necho \"project cdk ran $* config=${AWS_CONFIG_FILE:-none} aws=$aws\" >> copy.log\n[ \"$1\" = synth ] && exit 0\necho 'Need to perform AWS calls for account 111111111111, but no credentials have been configured' >&2\nexit 1\n",
		"package.json":                 `{"scripts": {"deploy": "cdk deploy --all", "synth": "cdk synth"}}` + "\n",
		"deploy.sh":                    "#!/bin/sh\n./node_modules/.bin/cdk deploy --all\n",
	})
	if err := os.Chmod(filepath.Join(b.proj, "node_modules/aws-cdk/bin/cdk"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(b.proj, "node_modules", ".bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../aws-cdk/bin/cdk", filepath.Join(b.proj, "node_modules", ".bin", "cdk")); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(b.base, "tools")
	stands := map[string]string{
		"npx": "#!/bin/sh\nwhile [ \"${1#-}\" != \"$1\" ]; do shift; done\nexec ./node_modules/.bin/\"$@\"\n",
		"npm": "#!/bin/sh\n[ \"$1\" = run ] || { echo 'npm here is the test stand-in' >&2; exit 127; }\nPATH=$PWD/node_modules/.bin:$PATH exec cdk \"$2\" --all\n",
	}
	for _, tool := range []string{"pnpm", "yarn", "docker"} {
		stands[tool] = "#!/bin/sh\necho \"" + tool + " here is the test's stand-in\" >&2\nexit 127\n"
	}
	support.Write(t, bin, stands)
	for tool := range stands {
		if err := os.Chmod(filepath.Join(bin, tool), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// S4 item 3 (L50 D6): a line that runs the project's own cdk gets no
// brokered credentials, as before, and one note that says why and the two
// ways forward, whatever the spelling the reader sees: npx cdk, npm run
// <script> whose script runs cdk, a script that runs node_modules/.bin/cdk.
// Nothing runs in the copy's place. A line that needs no credentials (npx
// cdk synth) exits as before, with the note; cdk by its name runs the
// trusted one through the bridge, with no such note.
func TestT286S4TheProjectsOwnCdkGetsANote(t *testing.T) {
	b := s4Box(t, `"default", "prod"`)
	s4Copy(t, b)
	const why = "), a copy in a folder the sandbox can write, not the trusted cdk: it runs in the sandbox, as the project's code, and the bridge hands it no AWS credentials; fix: call cdk by its name, not through npx, npm, pnpm, yarn or a path (they run node_modules/.bin/cdk first), so that the cdk on PATH ("
	for _, c := range []struct {
		line, spelling string
		code           int
	}{
		{"npx cdk deploy --profile prod", "npx cdk", 1},
		{"npm run deploy", "npm run deploy, whose script deploy runs cdk by its name in a script, which runs node_modules/.bin/cdk", 1},
		{"sh deploy.sh", "deploy.sh, which runs ./node_modules/.bin/cdk", 1},
		{"npx cdk synth", "npx cdk", 0},
	} {
		os.Remove(filepath.Join(b.proj, "copy.log"))
		r := b.sh(t, b.proj, "", c.line)
		note := "the line runs the project's own cdk (" + c.spelling + why + filepath.Join(b.base, "tools", "cdk") + ") runs, through the bridge; or wait for the release in which Jhon runs the trusted cdk in the copy's place"
		if r.Code != c.code || strings.Count(r.Stderr, "the line runs the project's own cdk (") != 1 || !strings.Contains(r.Stderr, note) {
			t.Errorf("%s: exit %d, stderr %q; want exit %d and once the note %q", c.line, r.Code, r.Stderr, c.code, note)
		}
		copied := readLines(t, filepath.Join(b.proj, "copy.log"))
		if len(copied) != 1 || !strings.HasSuffix(copied[0], " config=none aws=hidden") {
			t.Errorf("%s: the project's cdk saw %q; want it run once, with no credentials", c.line, copied)
		}
	}
	r := b.sh(t, b.proj, "", "cdk deploy --profile prod")
	if strings.Contains(r.Stderr, "the project's own cdk") || !slices.Contains(readLines(t, filepath.Join(b.proj, "ran.log")), "cdk ran deploy --profile prod key=FIXTURE-SESSION-KEY-ID") {
		t.Errorf("cdk by its name: stderr %q, ran %q; want the trusted one through the bridge, with prod's session, and no copy note", r.Stderr, readLines(t, filepath.Join(b.proj, "ran.log")))
	}
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); len(ran) != 1 {
		t.Errorf("the trusted cdk ran %q; want only the call by its name: nothing ran in the copy's place", ran)
	}
}

// The cost of a bridged cdk call (median of 20) with the binary
// JHON_TEST_BIN names: run on main and on the branch, behind its switch.
func TestT286S4CostOfABridgedCdkCall(t *testing.T) {
	if os.Getenv("T286S4_COST") == "" {
		t.Skip("set T286S4_COST=1")
	}
	b := s4Box(t, `"default", "prod"`)
	var plain, brokered []time.Duration
	for range 20 {
		s := time.Now()
		b.sh(t, b.proj, "", "cdk --version")
		plain = append(plain, time.Since(s))
		s = time.Now()
		b.sh(t, b.proj, "", "cdk deploy --profile prod -c stage=prod")
		brokered = append(brokered, time.Since(s))
	}
	med := func(d []time.Duration) time.Duration {
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		return (d[9] + d[10]) / 2
	}
	t.Logf("COST bin=%s cdk --version median %v, brokered cdk deploy median %v", os.Getenv("JHON_TEST_BIN"), med(plain), med(brokered))
}
