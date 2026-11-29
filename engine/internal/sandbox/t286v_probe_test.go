//go:build linux

package sandbox

import (
	"bytes"
	"encoding/base64"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// The adversarial round's rows (L100), adapted from the verifier's probes.

// B4: the AWS CLI's parsers keep argparse's prefix matching (awscli
// argparser.py sets no allow_abbrev), so an option word that is a prefix
// of a refused option is that option; an abbreviated --profile chooses a
// profile the bridge would not see, and a repeated one keeps the last:
// both are refused.
func TestT286VAbbreviatedAndRepeatedOptionsAreRefused(t *testing.T) {
	for _, args := range [][]string{
		{"s3", "ls", "--endpoint", "http://127.0.0.1:9"},
		{"s3", "ls", "--endpoint=http://127.0.0.1:9"},
		{"s3", "ls", "--endp", "http://127.0.0.1:9"},
		{"s3", "ls", "--no-verify"},
		{"s3", "ls", "--no-v"},
		{"s3", "ls", "--ca", "/x"},
		{"s3", "ls", "--ca-b=/x"},
	} {
		if p := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: args}); !strings.Contains(p, "; fix: ") {
			t.Errorf("%q: %q; want it refused with its fix", args, p)
		}
	}
	for _, args := range [][]string{{"s3", "ls", "--prof", "admin"}, {"s3", "ls", "--pro=admin"}, {"s3", "ls", "--profil", "admin"}} {
		if p := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: args}); !strings.Contains(p, "fix: write --profile in full") {
			t.Errorf("%q: %q; want the fix to write --profile in full", args, p)
		}
	}
	if p := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "ls", "--profile", "prod", "--profile", "admin"}}); !strings.Contains(p, "--profile more than once") {
		t.Errorf("a repeated --profile: %q; want it refused", p)
	}
	for _, args := range [][]string{{"s3", "ls", "--profile", "prod"}, {"s3", "ls", "--page-size", "10"}, {"s3", "ls", "--no-paginate"}, {"s3", "cp", "a", "s3://b/", "--", "--endpoint"}} {
		if p := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: args}); p != "" {
			t.Errorf("%q: %q; want it run", args, p)
		}
	}
	// The installed CLI's botocore takes AWS_DEFAULT_PROFILE after
	// AWS_PROFILE (configprovider.py: 'profile': AWS_PROFILE,
	// AWS_DEFAULT_PROFILE): it stays a profile's choice.
	if p := CallProfile(BridgeCall{Tool: "aws", Args: []string{"s3", "ls"}, Env: []string{"AWS_DEFAULT_PROFILE=x"}}); p != "x" {
		t.Errorf("AWS_DEFAULT_PROFILE: %q; want x, as the installed CLI reads it", p)
	}
}

// B5 and L49 D3: the rows of the minting list, the calls that return new
// long-lived key material or API keys among them.
func TestT286VMintingRows(t *testing.T) {
	for _, a := range [][]string{
		{"--cli-input-json", "file://x", "sts", "get-session-token"},
		{"--debug", "sts", "assume-role", "--role-arn", "r"},
		{"--endpoint", "x", "sts", "get-session-token"},
		{"sts", "assume-role-with-web-identity"},
		{"configure", "export-credentials", "--format", "env"},
		{"s3", "presign", "s3://b/k"},
		{"--region=us-east-1", "ecr", "get-login-password"},
		{"ec2", "create-key-pair", "--key-name", "k"},
		{"lightsail", "create-key-pair", "--key-pair-name", "k"},
		{"lightsail", "download-default-key-pair"},
		{"iot", "create-keys-and-certificate"},
		{"acm", "export-certificate", "--certificate-arn", "a", "--passphrase", "fileb://p"},
		{"apigateway", "create-api-key", "--name", "k"},
		{"apigateway", "get-api-key", "--api-key", "k", "--include-value"},
		{"apigateway", "get-api-keys", "--include-values"},
		{"appsync", "create-api-key", "--api-id", "a"},
	} {
		if MintingProblem(BridgeCall{Tool: "aws", Args: a}) == "" {
			t.Errorf("%q is not refused", a)
		}
	}
	for _, a := range [][]string{{"sts", "get-caller-identity"}, {"secretsmanager", "get-secret-value", "--secret-id", "s"}, {"configure", "list"},
		{"configure", "get", "region"}, {"apigateway", "get-api-key", "--api-key", "k"}, {"apigateway", "get-api-keys"}, {"ec2", "describe-key-pairs"}} {
		if p := MintingProblem(BridgeCall{Tool: "aws", Args: a}); p != "" {
			t.Errorf("%q refused: %s", a, p)
		}
	}
}

// B2: the environment of a brokered aws is an allowlist: a trusted PATH, a
// private HOME, the locale and terminal, the AWS_* allowlist,
// PYTHONNOUSERSITE=1 and AWS_PAGER empty; every other variable is dropped
// and named.
func TestT286VABrokeredAwsGetsAnAllowlistedEnvironment(t *testing.T) {
	env := []string{"HOME=/p/h", "PATH=/p/evil:/usr/bin", "MANPAGER=/p/x", "OPENSSL_CONF=/p/o.cnf", "OPENSSL_MODULES=/p", "XDG_CONFIG_HOME=/p/c", "BROWSER=/p/b",
		"GCONV_PATH=/p", "TMPDIR=/tmp", "GIT_EXEC_PATH=/p", "LESSOPEN=|/p/x %s", "GROFF_COMMAND_PREFIX=/p", "TERMINFO=/p", "BASH_FUNC_x%%=() { :; }", "SHELL=/p/sh",
		"LD_PRELOAD=/x", "PAGER=less", "LANG=C.UTF-8", "LC_ALL=C", "TERM=xterm", "TZ=UTC", "COLUMNS=80", "LINES=24", "NO_COLOR=1", "AWS_REGION=eu-west-1", "AWS_FOO=x", "PYTHONPATH=/p"}
	kept, dropped := AWSToolEnv(env, "/usr/bin:/bin", "/run/user/1/jhon-bridge-calls/7-9/1/home")
	want := []string{"LANG=C.UTF-8", "LC_ALL=C", "TERM=xterm", "TZ=UTC", "COLUMNS=80", "LINES=24", "NO_COLOR=1", "AWS_REGION=eu-west-1",
		"PATH=/usr/bin:/bin", "HOME=/run/user/1/jhon-bridge-calls/7-9/1/home", "PYTHONNOUSERSITE=1", "AWS_PAGER=", "AWS_CLI_AUTO_PROMPT=off"}
	if !slices.Equal(kept, want) {
		t.Errorf("kept\n%q\nwant\n%q", kept, want)
	}
	for _, d := range []string{"MANPAGER", "OPENSSL_CONF", "XDG_CONFIG_HOME", "BROWSER", "GCONV_PATH", "TMPDIR", "GIT_EXEC_PATH", "LESSOPEN", "TERMINFO", "BASH_FUNC_x%%", "SHELL", "LD_PRELOAD", "PAGER", "AWS_FOO", "PYTHONPATH"} {
		if !slices.Contains(dropped, d) {
			t.Errorf("%s was not dropped and named: %q", d, dropped)
		}
	}
	if slices.Contains(dropped, "HOME") || slices.Contains(dropped, "PATH") {
		t.Errorf("HOME and PATH are replaced, not named as dropped: %q", dropped)
	}
}

// The scanner never changes bytes that are no credential (the verifier's
// fuzz): random data with near-matches, written in random pieces, comes
// out as one write gives it, and with nothing removed, unchanged; every
// value cut at every offset across two writes is removed.
func TestT286VScannerKeepsOtherBytes(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	vals := []string{"AKIAFIXTUREKEYID0001", "FIXTURE/SESSION+SECRET/abcdefgh", "FIXTURETOKEN" + strings.Repeat("z", 200)}
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 200; round++ {
		var data []byte
		for i := 0; i < 50; i++ {
			chunk := make([]byte, rng.Intn(300))
			rng.Read(chunk)
			data = append(data, chunk...)
			v := []byte(vals[rng.Intn(len(vals))])
			switch rng.Intn(3) {
			case 0:
				data = append(data, v[:len(v)-1]...)
			case 1:
				w := slices.Clone(v)
				w[rng.Intn(len(w))] ^= 1
				data = append(data, w...)
			case 2:
				data = append(data, []byte(b64(string(v)))[:len(b64(string(v)))-2]...)
			}
		}
		var out bytes.Buffer
		s := NewScanner(&out)
		s.Add(vals...)
		for rest := data; len(rest) > 0; {
			n := min(1+rng.Intn(64), len(rest))
			s.Write(rest[:n])
			rest = rest[n:]
		}
		s.Close()
		var want bytes.Buffer
		ref := NewScanner(&want)
		ref.Add(vals...)
		ref.Write(data)
		ref.Close()
		if !bytes.Equal(out.Bytes(), want.Bytes()) {
			t.Fatalf("round %d: split writes gave %d bytes, one write %d", round, out.Len(), want.Len())
		}
		if s.Removed() == 0 && !bytes.Equal(out.Bytes(), data) {
			t.Fatalf("round %d: nothing removed, yet the bytes changed", round)
		}
	}
	for _, v := range vals {
		for _, f := range []string{v, b64(v), b64("a" + v)} {
			for cut := 1; cut < len(f); cut++ {
				var out bytes.Buffer
				s := NewScanner(&out)
				s.Add(vals...)
				s.Write([]byte("pre" + f[:cut]))
				s.Write([]byte(f[cut:] + "post"))
				s.Close()
				if strings.Contains(out.String(), v) {
					t.Fatalf("%q cut at %d leaked", f, cut)
				}
			}
		}
	}
}
