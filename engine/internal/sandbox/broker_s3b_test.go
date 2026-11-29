//go:build linux

package sandbox

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// T286 S3b item 1 (L92): the bridge hands credentials only for a profile
// the owner listed in sandbox.deploy_profiles, and its generated config
// names only those of the owner's profiles; another is refused with the
// command the owner runs to list it.
func TestOnlyTheListedProfilesAreHanded(t *testing.T) {
	owner := map[string]string{"default": "us-east-1", "prod": "eu-west-1", "admin": ""}
	if got := BrokerProfiles(owner, []string{"prod", "nope"}); len(got) != 1 || got["prod"] != "eu-west-1" {
		t.Errorf("BrokerProfiles = %v; want prod alone", got)
	}
	if got := BrokerProfiles(owner, nil); len(got) != 0 {
		t.Errorf("an empty list: %v; want none", got)
	}
	for _, c := range []struct {
		profile string
		listed  []string
		want    string
	}{
		{"admin", []string{"dev", "prod"}, "it uses the AWS profile admin, which sandbox.deploy_profiles does not list (it lists dev, prod); fix: the owner runs `jhon settings set sandbox.deploy_profiles dev,prod,admin` in their own terminal (inside the sandbox Jhon's settings are read-only)"},
		{"prod", []string{"prod"}, ""},
	} {
		if got := ListedProblem(c.profile, c.listed); got != c.want {
			t.Errorf("ListedProblem(%s, %q):\n%q\nwant\n%q", c.profile, c.listed, got, c.want)
		}
	}
	if got, want := UnlistedNote, "no AWS profile is listed in sandbox.deploy_profiles, so the bridge handed no credentials; the owner lists one with `jhon settings set sandbox.deploy_profiles <profile>`"; got != want {
		t.Errorf("UnlistedNote = %q; want %q", got, want)
	}
}

// T286 S3b item 2: the tool's environment keeps the AWS_* variables on the
// list alone, CDK_* and SAM_* likewise; every other one is dropped and
// named; the other variables keep S3a's deny list.
func TestTheToolsAWSVariablesAreAnAllowlist(t *testing.T) {
	kept, dropped := BrokerEnv([]string{"PATH=/bin", "HOME=/h", "AWS_PROFILE=prod", "AWS_DEFAULT_PROFILE=x", "AWS_REGION=eu-west-1", "AWS_DEFAULT_REGION=eu-west-1",
		"AWS_DEFAULT_OUTPUT=json", "AWS_RETRY_MODE=standard", "AWS_MAX_ATTEMPTS=3", "AWS_EC2_METADATA_DISABLED=true", "AWS_STS_REGIONAL_ENDPOINTS=regional",
		"AWS_SDK_LOAD_CONFIG=1", "AWS_NODEJS_CONNECTION_REUSE_ENABLED=1", "AWS_CLI_FILE_ENCODING=UTF-8", "AWS_CLI_AUTO_PROMPT=on", "AWS_PAGER=less",
		"AWS_S3_US_EAST_1_REGIONAL_ENDPOINT=regional", "AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=true", "AWS_LAMBDA_FUNCTION_NAME=f", "AWS_ACCESS_KEY_ID_X=1",
		"CDK_DEFAULT_REGION=eu-west-1", "CDK_DEFAULT_ACCOUNT=1", "CDK_DISABLE_VERSION_CHECK=1", "CDK_HOME=/tmp/x", "CDK_DOCKER=/proj/evil", "CDK_CONTEXT_JSON={}",
		"SAM_CLI_TELEMETRY=0", "SAM_CLI_CONTAINER_CONNECTION_TIMEOUT=5", "LD_PRELOAD=x", "HTTPS_PROXY=x"})
	want := []string{"PATH=/bin", "HOME=/h", "AWS_PROFILE=prod", "AWS_DEFAULT_PROFILE=x", "AWS_REGION=eu-west-1", "AWS_DEFAULT_REGION=eu-west-1",
		"AWS_DEFAULT_OUTPUT=json", "AWS_RETRY_MODE=standard", "AWS_MAX_ATTEMPTS=3", "AWS_EC2_METADATA_DISABLED=true", "AWS_STS_REGIONAL_ENDPOINTS=regional",
		"AWS_SDK_LOAD_CONFIG=1", "AWS_NODEJS_CONNECTION_REUSE_ENABLED=1", "AWS_CLI_FILE_ENCODING=UTF-8", "CDK_DEFAULT_REGION=eu-west-1", "CDK_DEFAULT_ACCOUNT=1",
		"CDK_DISABLE_VERSION_CHECK=1", "SAM_CLI_TELEMETRY=0"}
	if !slices.Equal(kept, want) {
		t.Errorf("kept\n%q\nwant\n%q", kept, want)
	}
	for _, d := range []string{"AWS_CLI_AUTO_PROMPT", "AWS_PAGER", "AWS_S3_US_EAST_1_REGIONAL_ENDPOINT", "AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "AWS_LAMBDA_FUNCTION_NAME", "AWS_ACCESS_KEY_ID_X",
		"CDK_HOME", "CDK_DOCKER", "CDK_CONTEXT_JSON", "SAM_CLI_CONTAINER_CONNECTION_TIMEOUT", "LD_PRELOAD", "HTTPS_PROXY"} {
		if !slices.Contains(dropped, d) {
			t.Errorf("%s was not dropped and named: %q", d, dropped)
		}
	}
	if got := BrokerSet(); !slices.Equal(got, []string{"AWS_PAGER=", "AWS_CLI_AUTO_PROMPT=off"}) {
		t.Errorf("BrokerSet = %q", got)
	}
}

// T286 S3b item 3 (L49 D3): every call that prints or mints credentials,
// tokens, passwords or signed URLs is refused, from the AWS CLI's own
// command list (botocore's data and the CLI's customizations), and cdk's
// and sam's that grant trust or make credentials; an ordinary call is not.
func TestEveryCallThatPrintsOrMintsCredentialsIsRefused(t *testing.T) {
	refused := []BridgeCall{
		{Tool: "aws", Args: []string{"sts", "assume-role", "--role-arn", "r"}},
		{Tool: "aws", Args: []string{"sts", "get-web-identity-token"}},
		{Tool: "aws", Args: []string{"sso", "get-role-credentials"}},
		{Tool: "aws", Args: []string{"ecr", "get-login-password"}},
		{Tool: "aws", Args: []string{"ecr", "get-authorization-token"}},
		{Tool: "aws", Args: []string{"eks", "get-token"}},
		{Tool: "aws", Args: []string{"rds", "generate-db-auth-token"}},
		{Tool: "aws", Args: []string{"dsql", "generate-db-connect-admin-auth-token"}},
		{Tool: "aws", Args: []string{"codeartifact", "login"}},
		{Tool: "aws", Args: []string{"codeartifact", "get-authorization-token"}},
		{Tool: "aws", Args: []string{"s3", "presign", "s3://b/k"}},
		{Tool: "aws", Args: []string{"configure", "export-credentials"}},
		{Tool: "aws", Args: []string{"configure", "mfa-login"}},
		{Tool: "aws", Args: []string{"login"}},
		{Tool: "aws", Args: []string{"sso", "login"}},
		{Tool: "aws", Args: []string{"iam", "create-access-key"}},
		{Tool: "aws", Args: []string{"iam", "create-virtual-mfa-device"}},
		{Tool: "aws", Args: []string{"kms", "generate-data-key"}},
		{Tool: "aws", Args: []string{"cognito-idp", "admin-initiate-auth"}},
		{Tool: "aws", Args: []string{"redshift", "get-cluster-credentials-with-iam"}},
		{Tool: "aws", Args: []string{"sagemaker", "create-presigned-domain-url"}},
		{Tool: "aws", Args: []string{"lightsail", "get-relational-database-master-user-password"}},
		{Tool: "aws", Args: []string{"ec2", "get-password-data"}},
		{Tool: "aws", Args: []string{"--region", "x", "sts", "get-session-token"}},
		{Tool: "cdk", Args: []string{"bootstrap", "--trust", "123456789012"}},
		{Tool: "cdk", Args: []string{"bootstrap", "--trust-for-lookup=123456789012"}},
		{Tool: "sam", Args: []string{"pipeline", "bootstrap"}},
	}
	for _, c := range refused {
		if why := MintingProblem(c); !strings.Contains(why, "never hands to a script (S10); fix: ") {
			t.Errorf("%s %q: %q; want it refused", c.Tool, c.Args, why)
		}
	}
	for _, c := range []BridgeCall{
		{Tool: "aws", Args: []string{"s3", "sync", "dist", "s3://b/"}},
		{Tool: "aws", Args: []string{"sts", "get-caller-identity"}},
		{Tool: "aws", Args: []string{"cloudformation", "deploy"}},
		{Tool: "aws", Args: []string{"secretsmanager", "get-secret-value"}},
		{Tool: "cdk", Args: []string{"bootstrap"}},
		{Tool: "cdk", Args: []string{"deploy", "--all"}},
		{Tool: "sam", Args: []string{"deploy", "--resolve-s3"}},
	} {
		if why := MintingProblem(c); why != "" {
			t.Errorf("%s %q: %q; want it run", c.Tool, c.Args, why)
		}
	}
	if len(mintingCalls) < 100 {
		t.Errorf("the list holds %d calls; want the CLI's whole list", len(mintingCalls))
	}
}

// T286 S3b item 4: the scanner replaces every value the bridge handed, as
// it is and base64- or URL-encoded, wherever it falls in the stream, a
// value split across writes too, and changes no other byte.
func TestTheScannerRemovesTheHandedValues(t *testing.T) {
	key, secret, token := "FIXTUREKEYIDABCDEFGH", "FIXTURE/secret+value=abc", strings.Repeat("FIXTURETOKEN", 70)
	values := []string{key, secret, token}
	forms := func(v string) []string {
		return []string{v, base64.StdEncoding.EncodeToString([]byte(v)), base64.RawURLEncoding.EncodeToString([]byte(v)), url.QueryEscape(v), url.PathEscape(v)}
	}
	text := "start "
	want := "start "
	for _, v := range values {
		for _, f := range forms(v) {
			text += "<" + f + ">\n"
			want += "<" + RemovedMarker + ">\n"
		}
	}
	text += "end"
	want += "end"
	// Every way of cutting the stream in two writes, then byte by byte.
	for cut := 0; cut <= len(text); cut += 7 {
		var out bytes.Buffer
		s := NewScanner(&out)
		s.Add(values...)
		s.Write([]byte(text[:cut]))
		s.Write([]byte(text[cut:]))
		s.Close()
		if out.String() != want {
			t.Fatalf("cut at %d:\n%q\nwant\n%q", cut, out.String(), want)
		}
	}
	var out bytes.Buffer
	s := NewScanner(&out)
	s.Add(values...)
	for i := range len(text) {
		s.Write([]byte{text[i]})
	}
	s.Close()
	if out.String() != want || s.Removed() != 15 {
		t.Errorf("byte by byte: removed %d,\n%q\nwant 15 and\n%q", s.Removed(), out.String(), want)
	}
	// A binary stream: only the value changes.
	blob := make([]byte, 1<<20)
	rand.Read(blob)
	in := append(append(append([]byte{}, blob[:500000]...), secret...), blob[500000:]...)
	expected := append(append(append([]byte{}, blob[:500000]...), RemovedMarker...), blob[500000:]...)
	out.Reset()
	s = NewScanner(&out)
	s.Add(values...)
	for i := 0; i < len(in); i += 4093 {
		s.Write(in[i:min(i+4093, len(in))])
	}
	s.Close()
	if !bytes.Equal(out.Bytes(), expected) {
		t.Errorf("a binary stream: %d bytes out, %d expected, equal %v", out.Len(), len(expected), bytes.Equal(out.Bytes(), expected))
	}
}

// T286 S3b item 4: a slow tool still streams: what cannot start a value is
// written at once; only a possible value's start is held back, never more
// than the longest value, and written once it is not one.
func TestTheScannerHoldsBackOnlyAPossibleValue(t *testing.T) {
	var out bytes.Buffer
	s := NewScanner(&out)
	s.Add("FIXTUREKEYIDABCDEFGH")
	s.Write([]byte("progress 10%\r"))
	if out.String() != "progress 10%\r" {
		t.Errorf("held back %q; want it written", out.String())
	}
	s.Write([]byte("now FIXTUREKEY"))
	if out.String() != "progress 10%\rnow " {
		t.Errorf("after a value's start: %q; want the start held", out.String())
	}
	s.Write([]byte("ZZ"))
	if out.String() != "progress 10%\rnow FIXTUREKEYZZ" {
		t.Errorf("once it is no value: %q", out.String())
	}
	// Values handed after a write count from then on.
	s.Add("LATERVALUE123456")
	s.Write([]byte(" LATERVALUE123456"))
	s.Close()
	if !strings.HasSuffix(out.String(), " "+RemovedMarker) {
		t.Errorf("a value added later: %q", out.String())
	}
}

// T286 S3b item 4: the scanner's cost on 100 MB of output, written in the
// 32 KiB pieces a pipe gives (logged; it must keep a stream of a deploy
// tool's output usable).
func TestTheScannersCostOn100MB(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	chunk := make([]byte, 32<<10)
	rand.Read(chunk)
	values := []string{"FIXTUREKEYIDABCDEFGH", "FIXTURE/secret+value=abc", strings.Repeat("FIXTURETOKEN", 70)}
	run := func(scan bool) time.Duration {
		var w writeCounter
		var dst interface {
			Write([]byte) (int, error)
		} = &w
		var s *Scanner
		if scan {
			s = NewScanner(&w)
			s.Add(values...)
			dst = s
		}
		began := time.Now()
		for range 100 << 20 / len(chunk) {
			dst.Write(chunk)
		}
		if s != nil {
			s.Close()
		}
		if w.n != 100<<20 {
			t.Errorf("%d bytes out; want 100 MiB", w.n)
		}
		return time.Since(began)
	}
	plain, scanned := run(false), run(true)
	mbps := 100 / scanned.Seconds()
	t.Logf("100 MiB: plain %v, scanned %v (%.0f MiB/s)", plain, scanned, mbps)
	// A floor a machine under load still clears (six copies of this test at
	// once gave 88-99 MiB/s, L101; alone 489-864): a network transfer to
	// stdout is slower than it.
	if mbps < 25 {
		t.Errorf("the scanner runs at %.0f MiB/s; want at least 25", mbps)
	}
}

type writeCounter struct{ n int }

func (w *writeCounter) Write(p []byte) (int, error) { w.n += len(p); return len(p), nil }

// T286 S3b item 5 (L89 residuals 6, 7): of the owner's shared credentials
// file only the section headers are read; the owner's CLI's stderr is never
// echoed into a refusal.
func TestTheOwnersFilesAndTheirErrorsStayOutside(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".aws"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".aws", "credentials"), []byte("[default]\naws_secret_access_key = FIXTURE-NOT-KEPT\n[ci]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, creds := OwnerAWSConfig(Input{Home: home, Env: map[string]string{}})
	if creds != "[default]\n[ci]\n" {
		t.Errorf("the credentials file as read: %q; want its headers alone", creds)
	}
	dir := t.TempDir()
	aws := filepath.Join(dir, "aws")
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"configure export-credentials\") case \"$4\" in perm) echo '{\"Version\":1,\"AccessKeyId\":\"A\",\"SecretAccessKey\":\"S\"}' ;; *) echo 'FIXTURE-STDERR-DETAIL' >&2; exit 253 ;; esac ;;\n" +
		"\"sts get-session-token\") echo 'FIXTURE-STDERR-DETAIL' >&2; exit 254 ;;\nesac\n"
	if err := os.WriteFile(aws, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fetch := OwnerFetcher(aws, []string{"PATH=/usr/bin:/bin"})
	_, err := fetch("prod", "")
	var exchange *ExchangeError
	if err == nil || strings.Contains(err.Error(), "FIXTURE") || errors.As(err, &exchange) || !strings.Contains(err.Error(), "fix: the owner signs in for that profile (aws sso login --profile prod)") {
		t.Errorf("a failed export: %v; want the fix and nothing of the CLI's stderr", err)
	}
	_, err = fetch("perm", "")
	if err == nil || strings.Contains(err.Error(), "FIXTURE") || !errors.As(err, &exchange) {
		t.Errorf("a failed exchange: %v; want an ExchangeError with nothing of the CLI's stderr", err)
	}
}

// A file named like a minting command is no minting call.
func TestAnArgumentNamedLoginIsNoMintingCall(t *testing.T) {
	if why := MintingProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "cp", "login", "s3://b/login"}}); why != "" {
		t.Errorf("aws s3 cp login: %q; want it run", why)
	}
}
