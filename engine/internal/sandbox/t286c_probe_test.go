//go:build linux

package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The confirmation round's rows (odd/tasks/phase2-guards.md L104), adapted
// from the verifier's unit probes. No real aws runs; names only.

// Blocker 1: the AWS CLI's main parser reads its global options anywhere,
// by any unambiguous prefix (argparse's allow_abbrev; awscli/clidriver.py
// parses every word with MainArgParser.parse_known_args), so `aws sts --out
// json assume-role` is `aws --output json sts assume-role`. A global
// option's value must not hide the operation from the minting list.
func TestT286CMintingSeesThroughAnAbbreviatedGlobalOption(t *testing.T) {
	for _, a := range [][]string{
		{"sts", "--out", "json", "assume-role", "--role-arn", "r", "--role-session-name", "s"},
		{"sts", "--out=json", "assume-role"},
		{"--out", "json", "sts", "assume-role"},
		{"sts", "--reg", "us-east-1", "get-session-token"},
		{"iam", "--outp", "json", "create-access-key"},
		{"sts", "--que", "Credentials", "get-federation-token", "--name", "n"},
		{"ec2", "--col", "off", "create-key-pair", "--key-name", "k"},
		{"configure", "--reg", "x", "export-credentials"},
		{"sts", "--deb", "assume-role"},
		{"sts", "--no-pag", "get-session-token"},
	} {
		if MintingProblem(BridgeCall{Tool: "aws", Args: a}) == "" {
			t.Errorf("%q is not refused", a)
		}
	}
}

// Blocker 1, the reader fails closed: an option before the service, or
// between the service and the operation, that is none of the CLI's global
// options (in full or by one prefix) cannot be placed, so the call is
// refused rather than read past; a `--` there too. A global option in full
// is placed, its value skipped.
func TestT286CTheCallsWordsAreReadOrTheCallIsRefused(t *testing.T) {
	for _, a := range [][]string{
		{"sts", "--role-arn", "r", "assume-role"},
		{"--role-arn", "r", "sts", "assume-role"},
		{"sts", "--role-arn=r", "assume-role"},
		{"--", "sts", "get-session-token"},
		{"sts", "--", "get-session-token"},
		{"-x", "sts", "get-session-token"},
		{"ecs", "--cluster=c", "describe-tasks"},
	} {
		why := MintingProblem(BridgeCall{Tool: "aws", Args: a})
		if !strings.Contains(why, "before the operation") || !strings.Contains(why, "; fix: ") {
			t.Errorf("%q: %q; want it refused, as the bridge cannot tell which call it is", a, why)
		}
	}
	for _, a := range [][]string{
		{"--region", "eu-west-1", "sts", "get-caller-identity"},
		{"sts", "--output", "json", "get-caller-identity"},
		{"sts", "--output=json", "get-caller-identity", "--query", "Account"},
		{"--debug", "--no-paginate", "s3", "ls"},
		{"s3", "--profile", "prod", "ls"},
		{"s3", "cp", "a", "s3://b/", "--", "--endpoint"},
		{"cloudformation", "deploy", "--stack-name", "s", "--parameter-overrides", "A=1"},
	} {
		if why := MintingProblem(BridgeCall{Tool: "aws", Args: a}); why != "" {
			t.Errorf("%q refused: %s", a, why)
		}
		if why := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: a}); why != "" {
			t.Errorf("%q refused: %s", a, why)
		}
	}
}

// Blocker 1, the decision: for a brokered call an option word that is a
// proper prefix of one of the CLI's global options is refused with the fix
// to write it in full, wherever it stands (the main parser reads it as that
// option anywhere), as --opt value, --opt=value and as a flag; one that
// abbreviates several names them all.
func TestT286CAnAbbreviatedGlobalOptionIsRefusedWhereverItStands(t *testing.T) {
	for _, c := range []struct{ word, value, full string }{
		{"--out", "json", "--output"},
		{"--reg", "eu-west-1", "--region"},
		{"--que", "Account", "--query"},
		{"--cli-r", "5", "--cli-read-timeout"},
		{"--deb", "", "--debug"},
		{"--no-pag", "", "--no-paginate"},
		{"--no-sign", "", "--no-sign-request"},
		{"--vers", "", "--version"},
	} {
		forms := [][]string{{c.word}}
		if c.value != "" {
			forms = [][]string{{c.word, c.value}, {c.word + "=" + c.value}}
		}
		for _, f := range forms {
			for _, args := range [][]string{
				append(append([]string{}, f...), "s3", "ls"),
				append(append([]string{"s3"}, f...), "ls"),
				append([]string{"s3", "ls"}, f...),
			} {
				if why := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: args}); !strings.Contains(why, "fix: write "+c.full+" in full") {
					t.Errorf("%q: %q; want the fix to write %s in full", args, why, c.full)
				}
			}
		}
	}
	for _, c := range []struct{ word, names string }{
		{"--cli-", "--cli-auto-prompt, --cli-binary-format, --cli-connect-timeout, --cli-error-format and --cli-read-timeout"},
		{"--no-cli", "--no-cli-auto-prompt and --no-cli-pager"},
		{"--c", "--ca-bundle, --cli-auto-prompt, --cli-binary-format, --cli-connect-timeout, --cli-error-format, --cli-read-timeout and --color"},
	} {
		why := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "ls", c.word}})
		if !strings.Contains(why, c.names) || !strings.Contains(why, "; fix: write the one meant in full") {
			t.Errorf("%s: %q; want it refused naming %s", c.word, why, c.names)
		}
	}
	// Before the operation, where the call's words are read, too.
	if why := MintingProblem(BridgeCall{Tool: "aws", Args: []string{"--cli-", "x", "sts", "assume-role"}}); !strings.Contains(why, "abbreviates more than one of the AWS CLI's global options") {
		t.Errorf("--cli- before the service: %q; want it refused as ambiguous", why)
	}
	// The ones that move where the requests go keep their own refusal.
	if why := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "--endp", "x", "ls"}}); !strings.Contains(why, "(the CLI reads it as --endpoint-url)") {
		t.Errorf("--endp: %q; want it refused as --endpoint-url", why)
	}
	// API Gateway's operation parser abbreviates too.
	if why := MintingProblem(BridgeCall{Tool: "aws", Args: []string{"apigateway", "get-api-key", "--api-key", "k", "--include-v"}}); why == "" {
		t.Errorf("apigateway get-api-key --include-v is not refused")
	}
}

// B4's reverse (PRESERVE): the options the owner's lines use pass, and so
// do operations' own options that begin like a global option (the
// installed CLI has none that is a proper prefix of one: its main parser
// would read it as the global option, so the CLI renames such a parameter,
// as sns subscribe's Endpoint is --notification-endpoint).
func TestT286CCommonOptionsPass(t *testing.T) {
	for _, o := range []string{"--capabilities", "--no-paginate", "--exclude", "--no-cli-pager", "--color", "--cli-read-timeout", "--cli-connect-timeout",
		"--cli-binary-format", "--cli-input-json", "--cli-input-yaml", "--no-sign-request", "--no-cli-auto-prompt", "--cache-control", "--content-type",
		"--change-set-name", "--expression-attribute-values", "--endpoint-type", "--notification-endpoint", "--ca-certificate-identifier", "--no-fail-on-empty-changeset",
		"--no-execute-changeset", "--no-progress", "--no-follow-symlinks", "--delete", "--debug", "--query", "--output", "--region", "--parameter-overrides",
		// Ten of the installed CLI's own that begin like a global option.
		"--output-format", "--output-data-config", "--query-string", "--regions", "--region-name", "--profile-name", "--color-scheme", "--version-id",
		"--debug-logging", "--no-signing-enabled", "--ca-certificates-bundle-source"} {
		if p := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: []string{"cloudformation", "deploy", o, "x", "--profile", "prod"}}); p != "" {
			t.Errorf("%s refused: %s", o, p)
		}
		if p := MintingProblem(BridgeCall{Tool: "aws", Args: []string{"cloudformation", "deploy", o, "x", "--profile", "prod"}}); p != "" {
			t.Errorf("%s refused: %s", o, p)
		}
	}
}

// Blocker 2: operations of the installed CLI's own data that return new
// credentials or key material, found by their output shapes, not their
// names; and the CLI's own commands that print them.
func TestT286CMintingListHoldsTheCallsThatReturnNewCredentials(t *testing.T) {
	for _, a := range [][]string{
		{"sts", "assume-root", "--target-principal", "1", "--task-policy-arn", "arn=x"},
		{"s3control", "get-data-access", "--account-id", "1", "--target", "s3://b/*", "--permission", "READ"},
		{"s3api", "create-session", "--bucket", "b--x-s3"},
		{"deadline", "assume-fleet-role-for-read"},
		{"deadline", "assume-fleet-role-for-worker"},
		{"deadline", "assume-queue-role-for-read"},
		{"deadline", "assume-queue-role-for-user", "--farm-id", "f", "--queue-id", "q"},
		{"deadline", "assume-queue-role-for-worker"},
		{"gamelift", "get-compute-access", "--fleet-id", "f", "--compute-name", "c"},
		{"gamelift", "get-instance-access", "--fleet-id", "f", "--instance-id", "i"},
		{"lightsail", "get-instance-access-details", "--instance-name", "i"},
		{"finspace-data", "get-external-data-view-access-details", "--dataset-id", "d", "--data-view-id", "v"},
		{"iot", "create-provisioning-claim", "--template-name", "t"},
		{"location", "create-key", "--key-name", "k", "--restrictions", "x"},
		{"sso-oidc", "register-client", "--client-name", "c", "--client-type", "public"},
		{"sso-oidc", "create-token"},
		{"codecommit", "credential-helper", "get"},
		{"deploy", "register", "--instance-name", "i"},
		{"signin", "create-oauth2-token"},
		{"signin", "create-oauth2-token-with-iam"},
		{"codepipeline", "poll-for-jobs"},
		{"lakeformation", "assume-decorated-role-with-saml"},
		{"cognito-idp", "describe-user-pool-client"},
		{"emr", "get-session-endpoint"},
		{"connect", "start-chat-contact"},
		{"kms", "generate-data-key-without-plaintext"},
		{"kms", "generate-data-key-pair-without-plaintext"},
	} {
		if MintingProblem(BridgeCall{Tool: "aws", Args: a}) == "" {
			t.Errorf("%q is not refused", a)
		}
	}
	// Judged data (each group's why in the docs): the account's stored
	// values (D5), a configuration's echo, pagination, random bytes; and
	// sso-oidc start-device-authorization, whose shape marks nothing
	// sensitive (its device code needs the client's secret, which
	// register-client returns, and create-token, both listed).
	for _, a := range [][]string{{"sso-oidc", "start-device-authorization"}, {"kms", "decrypt"}, {"kms", "generate-random"}, {"secretsmanager", "get-random-password"}, {"ssm", "get-parameter"},
		{"rds", "describe-db-instances"}, {"configure", "get", "region"}, {"emr", "ssh"}, {"eks", "update-kubeconfig"}, {"gamelift", "upload-build"}} {
		if p := MintingProblem(BridgeCall{Tool: "aws", Args: a}); p != "" {
			t.Errorf("%q refused: %s", a, p)
		}
	}
}

// Spot check of L101's 17 added operations.
func TestT286CAddedMintingRows(t *testing.T) {
	for _, a := range []string{"acm export-certificate", "apigateway create-api-key", "appsync create-api-key", "bedrock-agentcore get-resource-api-key",
		"ec2 create-key-pair", "grafana create-workspace-api-key", "iot create-keys-and-certificate", "ivs batch-get-stream-key", "ivs create-stream-key",
		"ivs get-stream-key", "lightsail create-key-pair", "lightsail download-default-key-pair", "payment-cryptography export-key", "wafv2 create-api-key",
		"wafv2 get-decrypted-api-key"} {
		if MintingProblem(BridgeCall{Tool: "aws", Args: append([]string{"--region", "x"}, strings.Fields(a)...)}) == "" {
			t.Errorf("%q is not refused", a)
		}
	}
}

// B1: each variable of a call is one --setenv NAME VALUE triple, whatever
// its name or value, so none becomes an option of bubblewrap's; a name
// that is empty is left out.
func TestT286CToolEnvArgsAreTriples(t *testing.T) {
	env := []string{"--dev-bind=/", "--bind=/ /", "--chdir=/", "--args=0", "--unshare-pid=", "=x", "noeq", "A=B=C", "N\nL=v\nw", "--=--", "-=-", strings.Repeat("V", 10) + "=" + strings.Repeat("x", 200<<10)}
	args := toolEnvArgs([]string{"PATH=/usr/bin"}, env)
	for i := 0; i < len(args); {
		switch args[i] {
		case "--setenv":
			i += 3
		case "--unsetenv":
			i += 2
		default:
			t.Fatalf("args[%d] = %q is no --setenv/--unsetenv: %q", i, args[i], args)
		}
	}
	if slices.Contains(args, "") && slices.Index(args, "") != slices.Index(args, "--unshare-pid")+1 {
		t.Errorf("an empty name came through: %q", args)
	}
}

// Blocker 3: the runtime dir the bridge keeps its folders in is the one
// $XDG_RUNTIME_DIR names, resolved, when it is an absolute folder of the
// user's, mode 0700; a link is resolved (its bind would refuse a path
// through a link, so every run would stop); a group-writable one, a
// relative one, or one another user owns is not, and /run/user/<uid> is.
func TestT286CBridgeRuntimeDir(t *testing.T) {
	base := t.TempDir()
	ok, gw, link := filepath.Join(base, "ok"), filepath.Join(base, "gw"), filepath.Join(base, "link")
	if err := os.Mkdir(ok, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(gw, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(gw, 0o770); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ok, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ v, want string }{{ok, ok}, {link, ok}, {gw, "/run/user/x"}, {"rel", "/run/user/x"}, {filepath.Join(base, "none"), "/run/user/x"}} {
		if got := bridgeRuntimeDir(Input{Env: map[string]string{"XDG_RUNTIME_DIR": c.v}, RuntimeDir: "/run/user/x"}); got != c.want {
			t.Errorf("XDG_RUNTIME_DIR=%s: %s, want %s", c.v, got, c.want)
		}
	}
	// Another user's folder (a test cannot make one without root): the
	// check itself, with another uid.
	if privateRuntimeDir(ok, os.Getuid()) != ok || privateRuntimeDir(ok, os.Getuid()+1) != "" || privateRuntimeDir(link, os.Getuid()+1) != "" {
		t.Errorf("privateRuntimeDir: %q for the owner, %q for another uid; want %s and none", privateRuntimeDir(ok, os.Getuid()), privateRuntimeDir(ok, os.Getuid()+1), ok)
	}
}

// Advisory (a): the note names the variables a brokered call ran without;
// only the deny-listed ones get the reason that they move where requests or
// credentials go; the others were not passed, by name.
func TestT286CTheNoteSaysWhyOnlyForTheDenyListedVariables(t *testing.T) {
	note := BridgeNote(BridgeEnd{Ran: []string{"aws"}, Counts: map[string]int{"aws": 1}, Handed: []string{"credentials for profile prod to aws s3 ls (1 time)"},
		Dropped: []string{"PWD", "HTTPS_PROXY", "_", "LD_PRELOAD", "TMPDIR", "AWS_ENDPOINT_URL"}}, "")
	want := "those calls ran without HTTPS_PROXY, LD_PRELOAD and AWS_ENDPOINT_URL from the script's environment, which move where requests or credentials go; " +
		"PWD, _ and TMPDIR of the script's environment were not passed to them"
	if !strings.Contains(note, want) {
		t.Errorf("note:\n%q\nwant it to hold\n%q", note, want)
	}
	note = BridgeNote(BridgeEnd{Ran: []string{"aws"}, Counts: map[string]int{"aws": 1}, Handed: []string{"x"}, Dropped: []string{"PWD", "TMPDIR"}}, "")
	if strings.Contains(note, "which move where") || !strings.Contains(note, "PWD and TMPDIR of the script's environment were not passed to them") {
		t.Errorf("only harmless names: %q", note)
	}
}

// Advisory (b): a call whose variable or argument is over the kernel's
// limit for one, or whose whole is over the limit for a program's start,
// is told the limit and what to shorten, never to run it again.
func TestT286CAnOversizedCallIsToldWhatToShorten(t *testing.T) {
	big := strings.Repeat("x", 200<<10)
	for _, c := range []struct {
		call BridgeCall
		want string
	}{
		{BridgeCall{Tool: "aws", Args: []string{"s3", "ls"}, Env: []string{"PATH=/usr/bin", "BIG=" + big}}, "its variable BIG holds 200 KiB, more than the 128 KiB the kernel lets one variable or argument of a program hold; fix: shorten BIG, or put its value in a file the tool reads, then call it again"},
		{BridgeCall{Tool: "aws", Args: []string{"s3", "cp", big}, Env: []string{"PATH=/usr/bin"}}, "its argument 3 holds 200 KiB, more than the 128 KiB the kernel lets one variable or argument of a program hold; fix: shorten that argument, or put it in a file the tool reads (file://<path>), then call it again"},
	} {
		if got := oversizeProblem(c.call, 4<<20); got != c.want {
			t.Errorf("got\n%q\nwant\n%q", got, c.want)
		}
	}
	var env []string
	for i := range 40 {
		env = append(env, "V"+strings.Repeat("y", i)+"="+strings.Repeat("v", 100<<10))
	}
	got := oversizeProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "ls"}, Env: env}, 2<<20)
	if !strings.Contains(got, "more than the 2048 KiB the kernel lets a program start with") || !strings.Contains(got, "; fix: shorten the largest") || strings.Contains(got, "run the command again") {
		t.Errorf("the whole over the limit: %q", got)
	}
	if got := oversizeProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "ls"}, Env: []string{"A=b"}}, 2<<20); got != "" {
		t.Errorf("a small call: %q", got)
	}
}

// Advisory (c): the scanner notes a word the tool wrote, split across
// writes too, and changes no byte for it; the note then adds one line.
func TestT286CAUserSiteAwsFailureIsSaid(t *testing.T) {
	var out strings.Builder
	s := NewScanner(&out)
	s.Watch("ModuleNotFoundError")
	s.Add("FIXTURE-SECRET")
	for _, p := range []string{"Traceback …\nModuleNot", "Found", "Error: No module named 'awscli'\n"} {
		s.Write([]byte(p))
	}
	s.Close()
	if !s.Saw() || out.String() != "Traceback …\nModuleNotFoundError: No module named 'awscli'\n" {
		t.Errorf("saw %v, wrote %q", s.Saw(), out.String())
	}
	quiet := NewScanner(&out)
	quiet.Watch("ModuleNotFoundError")
	quiet.Write([]byte("ok\n"))
	if quiet.Saw() {
		t.Error("saw a word that was not written")
	}
	note := BridgeNote(BridgeEnd{Ran: []string{"aws"}, Counts: map[string]int{"aws": 1}, Handed: []string{"x"}, UserSite: true}, "")
	if !strings.Contains(note, "a brokered aws stopped on ModuleNotFoundError: it runs with a private home and no user site, so an AWS CLI installed with pip install --user cannot load there; fix: the owner installs the AWS CLI system-wide or with its bundled installer") {
		t.Errorf("note: %q", note)
	}
}
