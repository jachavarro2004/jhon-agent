package sandbox

import (
	"strings"
	"testing"
)

// T286 S4 (odd/tasks/phase2-guards.md L104 blocker 1, for cdk and sam):
// MintingProblem read cdk's and sam's subcommand from their first word, so
// a global option before it hid the subcommand: `cdk --profile prod
// bootstrap --trust 1` and `sam --debug pipeline bootstrap` passed; and it
// matched --trust only as written, while yargs also reads it camelCased.
// The readers now place cdk's (aws-cdk 2.1149.0) and sam's own options,
// fail closed before the subcommand, and read the yargs forms. Rows only
// of MintingProblem, which main has: each one refused here passed there.
func TestT286S4MintingReadsPastCdkAndSamOptions(t *testing.T) {
	refused := []BridgeCall{
		{Tool: "cdk", Args: []string{"--profile", "prod", "bootstrap", "--trust", "111111111111"}},
		{Tool: "cdk", Args: []string{"--profile=prod", "bootstrap", "--trust=111111111111"}},
		{Tool: "cdk", Args: []string{"-v", "bootstrap", "--trust", "111111111111"}},
		{Tool: "cdk", Args: []string{"-vv", "--region", "eu-west-1", "bootstrap", "--trust-for-lookup", "111111111111"}},
		{Tool: "cdk", Args: []string{"--debug", "true", "bootstrap", "--trust", "1"}},
		{Tool: "cdk", Args: []string{"bootstrap", "--trustForLookup", "111111111111"}},
		{Tool: "cdk", Args: []string{"bootstrap", "--Trust-For-Lookup=111111111111"}},
		{Tool: "cdk", Args: []string{"bootstrap", "aws://1/eu-west-1", "--template", "evil.yaml"}},
		// An option before the subcommand that is none of cdk's global
		// options: yargs reads a subcommand's own option there too.
		{Tool: "cdk", Args: []string{"--trust", "111111111111", "bootstrap"}},
		{Tool: "cdk", Args: []string{"--unknown", "x", "bootstrap", "--trust", "1"}},
		{Tool: "cdk", Args: []string{"-Z", "bootstrap", "--trust", "1"}},
		{Tool: "cdk", Args: []string{"--", "bootstrap", "--trust", "1"}},
		{Tool: "sam", Args: []string{"--debug", "pipeline", "bootstrap"}},
		{Tool: "sam", Args: []string{"pipeline", "init", "--bootstrap"}},
		{Tool: "sam", Args: []string{"--region", "eu-west-1", "pipeline", "bootstrap"}},
		{Tool: "sam", Args: []string{"pipeline", "--debug", "bootstrap"}},
		{Tool: "sam", Args: []string{"--", "pipeline", "bootstrap"}},
	}
	for _, c := range refused {
		if got := MintingProblem(c); got == "" || !strings.Contains(got, "; fix: ") {
			t.Errorf("MintingProblem(%s %q) = %q; want it refused with its fix", c.Tool, c.Args, got)
		}
	}
	// What main refused stays refused, with its text.
	for _, c := range []struct {
		call BridgeCall
		want string
	}{
		{BridgeCall{Tool: "cdk", Args: []string{"bootstrap", "--trust", "111111111111"}}, "cdk bootstrap --trust gives another account's credentials the trust to deploy into this one, which the bridge never hands to a script (S10); fix: the owner runs it in their own terminal"},
		{BridgeCall{Tool: "cdk", Args: []string{"bootstrap", "--trust-for-lookup=111111111111"}}, "cdk bootstrap --trust gives another account's credentials the trust"},
		{BridgeCall{Tool: "sam", Args: []string{"pipeline", "bootstrap"}}, "sam pipeline bootstrap makes an IAM user with an access key, which the bridge never hands to a script (S10); fix: the owner runs it in their own terminal"},
		{BridgeCall{Tool: "cdk", Args: []string{"--trust", "1", "bootstrap"}}, "its option --trust comes before the subcommand and is none of cdk's global options (aws-cdk 2.1149.0), so the bridge cannot tell which call it is, and it hands no credentials to a call it cannot read; fix: write the subcommand first, as in cdk <subcommand> --trust …"},
		{BridgeCall{Tool: "sam", Args: []string{"--region", "x", "deploy"}}, "its option --region comes before the subcommand and is none of sam's own options, so the bridge cannot tell which call it is, and it hands no credentials to a call it cannot read; fix: write it after the subcommand, as in sam <subcommand> --region …"},
	} {
		if got := MintingProblem(c.call); !strings.HasPrefix(got, c.want) {
			t.Errorf("MintingProblem(%s %q) = %q; want it to begin %q", c.call.Tool, c.call.Args, got, c.want)
		}
	}
	passes := []BridgeCall{
		{Tool: "cdk", Args: []string{"deploy", "--all"}},
		{Tool: "cdk", Args: []string{"--profile", "prod", "deploy", "--all", "--require-approval", "never"}},
		{Tool: "cdk", Args: []string{"-v", "-c", "stage=prod", "--app", "node bin/app.js", "deploy"}},
		{Tool: "cdk", Args: []string{"bootstrap"}},
		{Tool: "cdk", Args: []string{"bootstrap", "--untrust", "111111111111"}},
		{Tool: "cdk", Args: []string{"bootstrap", "--no-trust"}},
		{Tool: "cdk", Args: []string{"--version"}},
		{Tool: "cdk", Args: []string{"synth", "--", "--trust"}},
		{Tool: "sam", Args: []string{"deploy", "--resolve-s3"}},
		{Tool: "sam", Args: []string{"--debug", "deploy"}},
		{Tool: "sam", Args: []string{"pipeline", "init"}},
		{Tool: "sam", Args: []string{"--version"}},
	}
	for _, c := range passes {
		if got := MintingProblem(c); got != "" {
			t.Errorf("MintingProblem(%s %q) = %q; want it to pass", c.Tool, c.Args, got)
		}
	}
}
