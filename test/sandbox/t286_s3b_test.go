// T286 slice S3b (odd/tasks/phase2-guards.md L49, L92, L93): which
// profiles are handed, the tool's AWS variables by allowlist, the calls
// that print or mint credentials, the output scanner and L89's cheap
// residuals. The aws is S3a's fake (brokerAWS), with FIXTURE values only.
package sandbox

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// S3b item 1 (L92): a profile the owner did not list in
// sandbox.deploy_profiles is refused with the command that lists it, the
// current list plus that one; the generated config names the listed
// profiles alone. With nothing listed nothing is handed, the call runs as
// before the broker and the note says how to list a profile. A sandboxed
// line cannot list one: the settings are read-only there.
func TestT286S3BOnlyTheListedProfilesGetCredentials(t *testing.T) {
	b, _ := brokerBoxListing(t, `"prod"`)
	support.Write(t, b.proj, map[string]string{"default.sh": "aws s3 ls --profile default; echo \"rc=$?\"\n", "prod.sh": "aws s3 cp a s3://b/ --profile prod\n"})
	r := b.sh(t, b.proj, "", "sh default.sh")
	if want := "jhon sandbox: the bridge refused aws s3 ls: it uses the AWS profile default, which sandbox.deploy_profiles does not list (it lists prod); fix: the owner runs `jhon settings set sandbox.deploy_profiles prod,default` in their own terminal (inside the sandbox Jhon's settings are read-only)"; r.Stdout != "rc=126\n" || !strings.Contains(r.Stderr, want) {
		t.Errorf("an unlisted profile: stdout %q, stderr %q; want rc=126 and %q", r.Stdout, r.Stderr, want)
	}
	r = b.sh(t, b.proj, "", "sh prod.sh")
	files := support.Read(t, filepath.Join(b.proj, "tool-files.txt"))
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); r.Code != 0 || len(ran) != 1 || !strings.Contains(ran[0], "key=FIXTURE-SESSION-KEY-ID") ||
		!strings.Contains(files, "[profile prod]\n") || strings.Contains(files, "[default]") || strings.Contains(files, "perm") {
		t.Errorf("the listed profile: exit %d, ran %q, stderr %q, the generated config %q; want prod's session and prod alone in the config", r.Code, ran, r.Stderr, files)
	}
	settingsFile := filepath.Join(b.home, ".config", "jhon", "settings.toml")
	before := support.Read(t, settingsFile)
	if r := b.sh(t, b.proj, "", support.Bin(t)+" settings set sandbox.deploy_profiles prod,perm"); r.Code == 0 || support.Read(t, settingsFile) != before {
		t.Errorf("a sandboxed line listing a profile: exit %d, stderr %q; want it to fail and the settings unchanged", r.Code, r.Stderr)
	}
	b, log := brokerBoxListing(t, "")
	support.Write(t, b.proj, map[string]string{"prod.sh": "aws s3 cp a s3://b/ --profile prod\n"})
	r = b.sh(t, b.proj, "", "sh prod.sh")
	if ran := readLines(t, filepath.Join(b.proj, "ran.log")); len(ran) != 1 || !strings.Contains(ran[0], "key=owner-chain") || len(readLines(t, log)) != 0 ||
		!strings.Contains(r.Stderr, "no AWS profile is listed in sandbox.deploy_profiles, so the bridge handed no credentials; the owner lists one with `jhon settings set sandbox.deploy_profiles <profile>`") {
		t.Errorf("nothing listed: ran %q, the CLI asked %q, stderr %q; want the call run with no credentials and the note", ran, readLines(t, log), r.Stderr)
	}
}

// S3b item 2: the brokered tool's AWS_*, CDK_* and SAM_* variables are an
// allowlist: the region is kept, an unknown AWS_ variable and CDK_HOME are
// dropped and named, the pager is empty and the CLI's auto-prompt off. A
// brokered aws keeps no CDK_ variable at all (its allowlist, L100 B2).
func TestT286S3BTheToolsAWSVariablesAreAnAllowlist(t *testing.T) {
	b, _ := brokerBox(t)
	support.Write(t, b.proj, map[string]string{"vars.sh": "AWS_REGION=eu-west-1 AWS_UNKNOWN_SETTING=x CDK_HOME=/tmp/cdk CDK_DEFAULT_REGION=eu-west-1 AWS_CLI_AUTO_PROMPT=on aws s3 cp a s3://b/ --profile prod\n"})
	r := b.sh(t, b.proj, "", "sh vars.sh")
	t.Logf("aws allowlist: exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	if r.Code != 0 || r.Stdout != "" {
		t.Errorf("aws allowlist: want exit 0 and empty stdout")
	}
	env := readLines(t, filepath.Join(b.proj, "tool-env.txt"))
	for _, kv := range []string{"AWS_REGION=eu-west-1", "AWS_PAGER=", "AWS_CLI_AUTO_PROMPT=off"} {
		if !slices.Contains(env, kv) {
			t.Errorf("the tool's environment lacks %s: %q", kv, env)
		}
	}
	const unpassedName = "CDK_DEFAULT_REGION"
	for _, name := range []string{"AWS_UNKNOWN_SETTING", "CDK_HOME", unpassedName} {
		if slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, name+"=") }) {
			t.Errorf("%s reached the tool: env %q", name, env)
		}
	}

	// Deny-listed names are always shown. The other dropped variables are
	// listed in full through five, then counted with exactly three sampled.
	const tail = " of the script's environment were not passed to them"
	const name = `[[:alnum:]_]+`
	full := regexp.MustCompile(`^` + name + `(?:(?:, ` + name + `){0,3} and ` + name + `)?$`)
	sample := regexp.MustCompile(`^([1-9][0-9]*) variables` + tail + ` \((` + name + `), (` + name + `), (` + name + `) and ([1-9][0-9]*) more\)$`)
	noteNames := func(list string) []string {
		return strings.Split(strings.ReplaceAll(list, " and ", ", "), ", ")
	}
	var denied []string
	unpassedClauses := 0
	for clause := range strings.SplitSeq(strings.TrimSpace(r.Stderr), "; ") {
		if list, ok := strings.CutPrefix(clause, "those calls ran without "); ok {
			if list, ok := strings.CutSuffix(list, " from the script's environment, which move where requests or credentials go"); ok {
				denied = noteNames(list)
			}
		}
		if !strings.Contains(clause, tail) {
			continue
		}
		unpassedClauses++
		if list, ok := strings.CutSuffix(clause, tail); ok && full.MatchString(list) && slices.Contains(noteNames(list), unpassedName) {
			continue
		}
		if m := sample.FindStringSubmatch(clause); m != nil {
			total, totalErr := strconv.Atoi(m[1])
			more, moreErr := strconv.Atoi(m[5])
			if totalErr == nil && moreErr == nil && total > 5 && more == total-3 && m[2] != m[3] && m[2] != m[4] && m[3] != m[4] {
				continue
			}
		}
		t.Errorf("unpassed-variable note: %q; want a list of at most five names including %s, or a total above five with three distinct sampled names and the remaining count", clause, unpassedName)
	}
	if unpassedClauses != 1 {
		t.Errorf("want exactly one unpassed-variable clause, got %d", unpassedClauses)
	}
	if !slices.Contains(denied, "AWS_UNKNOWN_SETTING") || !slices.Contains(denied, "CDK_HOME") || slices.Contains(denied, unpassedName) {
		t.Errorf("deny-listed variables in the note: %q; want AWS_UNKNOWN_SETTING and CDK_HOME, not %s", denied, unpassedName)
	}
}

// S3b item 3: a call that prints or mints credentials is refused through
// the bridge with the fix, and the owner's CLI is never asked for it.
func TestT286S3BACallThatMintsCredentialsIsRefused(t *testing.T) {
	b, log := brokerBox(t)
	support.Write(t, b.proj, map[string]string{"mint.sh": "aws kms generate-data-key --key-id k --profile prod; echo \"rc=$?\"\naws codeartifact login --tool npm --domain d --profile prod; echo \"rc=$?\"\naws sagemaker create-presigned-domain-url --domain-id d --user-profile-name u --profile prod; echo \"rc=$?\"\n"})
	r := b.sh(t, b.proj, "", "sh mint.sh")
	for _, sub := range []string{"kms generate-data-key", "codeartifact login", "sagemaker create-presigned-domain-url"} {
		if !strings.Contains(r.Stderr, "the bridge refused aws "+sub+": aws "+sub+" prints credentials or makes new ones, which the bridge never hands to a script (S10); fix: ") {
			t.Errorf("aws %s: stderr %q; want it refused", sub, r.Stderr)
		}
	}
	if r.Stdout != "rc=126\nrc=126\nrc=126\n" || len(readLines(t, log)) != 0 {
		t.Errorf("stdout %q, the CLI asked %q; want three refusals and nothing asked", r.Stdout, readLines(t, log))
	}
}

// S3b item 4: what the brokered tool prints of the credentials it was
// handed (whole, split across two writes, base64- and URL-encoded, on
// stderr, inside a binary stream) reaches the script as the marker; the
// note counts the values removed.
func TestT286S3BTheScannerRemovesWhatTheToolPrintsOfItsCredentials(t *testing.T) {
	b, _ := brokerBox(t)
	support.Write(t, b.proj, map[string]string{"print.sh": "aws s3 printcreds --profile prod > out.bin 2> err.txt; echo \"rc=$?\"\n"})
	r := b.sh(t, b.proj, "", "sh print.sh")
	out := support.Read(t, filepath.Join(b.proj, "out.bin")) + support.Read(t, filepath.Join(b.proj, "err.txt"))
	token := "FIXTURE-SESSION-TOKEN-" + strings.Repeat("x", 300)
	for _, v := range []string{"FIXTURE-SESSION-KEY-ID", "FIXTURE/SESSION+SECRET", "FIXTURE%2FSESSION%2BSECRET", token, base64.StdEncoding.EncodeToString([]byte(token))} {
		if strings.Contains(out, v) {
			t.Errorf("the script read %q", v)
		}
	}
	marker := "[jhon: a credential the bridge handed was removed]"
	if n := strings.Count(out, marker); r.Stdout != "rc=0\n" || n != 8 || !strings.Contains(r.Stderr, "the bridge removed 8 credential values its tools printed") || len(out) < 4000000 {
		t.Errorf("rc %q, %d markers, %d bytes, stderr %q; want 8 removed, the binary stream through, and the note", r.Stdout, n, len(out), r.Stderr)
	}
}

// S3b item 4: the scanner's cost on 100 MB a brokered tool writes to
// stdout, against the same tool run with the script's own credentials
// (no scanner); logged, and it must keep such a stream usable.
func TestT286S3BTheScannersCostOnAStream(t *testing.T) {
	b, _ := brokerBox(t)
	support.Write(t, b.proj, map[string]string{"stream.sh": "aws s3 stream --profile prod | wc -c\n", "own.sh": "AWS_ACCESS_KEY_ID=local AWS_SECRET_ACCESS_KEY=x aws s3 stream | wc -c\n"})
	timed := func(script string) time.Duration {
		began := time.Now()
		if r := b.sh(t, b.proj, "", "sh "+script); r.Stdout != "104857600\n" {
			t.Errorf("%s: stdout %q, stderr %q; want 100 MiB through", script, r.Stdout, r.Stderr)
		}
		return time.Since(began)
	}
	timed("own.sh")
	plain, scanned := timed("own.sh"), timed("stream.sh")
	t.Logf("100 MiB through the bridge: the script's own credentials (no scanner) %v, brokered (scanner) %v", plain, scanned)
	if scanned > 3*plain+3*time.Second {
		t.Errorf("the scanner makes a 100 MiB stream take %v against %v", scanned, plain)
	}
}

// S3b item 5 (L89 residual 4): the credentials are fetched when the tool
// first asks for them: a call that asks for none asks the owner's CLI for
// nothing.
func TestT286S3BACallThatNeedsNoCredentialsAsksForNone(t *testing.T) {
	b, log := brokerBox(t)
	support.Write(t, b.proj, map[string]string{"v.sh": "aws --version --profile prod\n"})
	r := b.sh(t, b.proj, "", "sh v.sh")
	if r.Code != 0 || r.Stdout != "aws-cli/fake\n" || len(readLines(t, log)) != 0 {
		t.Errorf("aws --version: exit %d, stdout %q, stderr %q, the CLI asked %q; want nothing asked", r.Code, r.Stdout, r.Stderr, readLines(t, log))
	}
	if _, err := os.Stat(filepath.Join(b.proj, "tool-out.txt")); err == nil {
		t.Error("the fake ran its credential_process")
	}
}
