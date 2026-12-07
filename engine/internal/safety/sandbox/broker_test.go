//go:build linux

package sandbox

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// T286 S3a: the profiles the owner's config names, with their regions,
// and the shared credentials file's names (its headers alone); default is
// always one; a name that could not be written into a command is left out.
func TestTheOwnersProfilesAreTheirNamesAndRegions(t *testing.T) {
	config := "[default]\nregion = us-east-1\n\n[profile prod]\nregion=eu-west-1\nsso_session = s\n[sso-session s]\nregion = x\n[profile bad name;rm]\n"
	creds := "[ci]\naws_access_key_id = FIXTURE-NOT-READ\n"
	got := AWSProfiles(config, creds)
	want := map[string]string{"default": "us-east-1", "prod": "eu-west-1", "ci": ""}
	if len(got) != len(want) {
		t.Fatalf("AWSProfiles = %v; want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("AWSProfiles[%s] = %q; want %q (all %v)", k, got[k], v, got)
		}
	}
	if got := AWSProfiles("", ""); len(got) != 1 || got["default"] != "" {
		t.Errorf("no config: %v; want default alone", got)
	}
}

// T286 S3a (a): the call's config holds, per profile, only its region and
// the credential_process that asks the call's socket.
func TestTheCallsConfigHoldsOnlyRegionsAndTheCredentialProcess(t *testing.T) {
	got := BrokerConfig(map[string]string{"prod": "eu-west-1", "default": ""}, "/opt/jhon", "/run/user/1/jhon-bridge-calls/7-9/1/sock")
	want := "[default]\ncredential_process = '/opt/jhon' sandbox credentials --socket '/run/user/1/jhon-bridge-calls/7-9/1/sock' default\n\n" +
		"[profile prod]\nregion = eu-west-1\ncredential_process = '/opt/jhon' sandbox credentials --socket '/run/user/1/jhon-bridge-calls/7-9/1/sock' prod\n\n"
	if got != want {
		t.Errorf("BrokerConfig:\n%s\nwant\n%s", got, want)
	}
}

// T286 S3a: the profile a call uses, as the AWS tools pick it.
func TestTheProfileACallUses(t *testing.T) {
	for _, c := range []struct {
		args, env []string
		want      string
	}{
		{[]string{"s3", "ls", "--profile", "prod"}, []string{"AWS_PROFILE=dev"}, "prod"},
		{[]string{"s3", "ls", "--profile=prod"}, nil, "prod"},
		{[]string{"s3", "ls"}, []string{"AWS_PROFILE=dev", "AWS_DEFAULT_PROFILE=x"}, "dev"},
		{[]string{"s3", "ls"}, []string{"AWS_DEFAULT_PROFILE=x"}, "x"},
		{[]string{"s3", "ls", "--", "--profile", "p"}, nil, "default"},
	} {
		if got := CallProfile(BridgeCall{Tool: "aws", Args: c.args, Env: c.env}); got != c.want {
			t.Errorf("%q %q: %q; want %q", c.args, c.env, got, c.want)
		}
	}
}

// T286 S3a (e): what a call with the owner's credentials runs without, and
// the options it may not have, with the fix.
func TestACallWithTheOwnersCredentialsRunsWithoutWhatMovesThem(t *testing.T) {
	kept, dropped := BrokerEnv([]string{"PATH=/bin", "AWS_ENDPOINT_URL=x", "AWS_ENDPOINT_URL_S3=x", "AWS_CA_BUNDLE=x", "HTTPS_PROXY=x", "https_proxy=x", "AWS_CONFIG_FILE=x",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI=x", "AWS_ROLE_ARN=x", "AWS_WEB_IDENTITY_TOKEN_FILE=x", "AWS_CREDENTIAL_EXPIRATION=x", "AWS_REGION=eu-west-1", "AWS_PROFILE=prod"})
	if !slices.Equal(kept, []string{"PATH=/bin", "AWS_REGION=eu-west-1", "AWS_PROFILE=prod"}) {
		t.Errorf("kept %q", kept)
	}
	if want := []string{"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3", "AWS_CA_BUNDLE", "HTTPS_PROXY", "https_proxy", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CREDENTIAL_EXPIRATION"}; !slices.Equal(dropped, want) {
		t.Errorf("dropped %q; want %q", dropped, want)
	}
	for _, o := range []string{"--endpoint-url", "--endpoint-url=http://x", "--ca-bundle", "--no-verify-ssl"} {
		if why := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "ls", o}}); !strings.Contains(why, "; fix: run that aws line alone") {
			t.Errorf("%s: %q", o, why)
		}
	}
	if why := BrokerOptionProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "ls", "--", "--endpoint-url"}}); why != "" {
		t.Errorf("after --: %q", why)
	}
	_, dropped = BrokerEnv([]string{"LD_PRELOAD=x", "PYTHONPATH=x", "NODE_OPTIONS=x", "PAGER=x", "AWS_PAGER=x", "BASH_ENV=x", "SSL_CERT_FILE=x", "AWS_DATA_PATH=x"})
	if len(dropped) != 8 {
		t.Errorf("the code a script could put in the tool, dropped: %q; want all eight", dropped)
	}
	for _, sub := range [][]string{{"configure", "export-credentials"}, {"sts", "assume-role"}, {"ecr", "get-login-password"}, {"s3", "presign"}} {
		if why := MintingProblem(BridgeCall{Tool: "aws", Args: sub}); !strings.Contains(why, "never hands to a script (S10); fix: ") {
			t.Errorf("aws %q: %q; want it refused", sub, why)
		}
	}
	if MintingProblem(BridgeCall{Tool: "aws", Args: []string{"s3", "sync"}}) != "" || MintingProblem(BridgeCall{Tool: "cdk", Args: []string{"deploy"}}) != "" {
		t.Error("an ordinary call is refused as minting")
	}
	if !OwnCredentials([]string{"AWS_ACCESS_KEY_ID=test"}) || OwnCredentials([]string{"AWS_PROFILE=p"}) {
		t.Error("OwnCredentials")
	}
	if why := ProfileProblem("nope", map[string]string{"default": "", "prod": ""}); why != "it uses the AWS profile nope, which the owner's AWS config does not name (it names default, prod); fix: name one of those with --profile, or ask the owner to add that profile to their AWS config" {
		t.Errorf("ProfileProblem: %q", why)
	}
}

// T286 S3a (c): the broker fetches a profile once and hands the same
// session until it is within 5 minutes of its expiry; a permanent key
// never comes out of it.
func TestTheBrokerFetchesASessionOnceUntilItNearlyExpires(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	fetched := 0
	expires := now.Add(10 * time.Minute)
	b := NewBroker(map[string]string{"prod": "eu-west-1"}, func(profile, region string) (Credentials, error) {
		fetched++
		if profile == "perm" {
			return Credentials{AccessKeyID: "A", SecretAccessKey: "S"}, nil
		}
		return Credentials{Version: 1, AccessKeyID: "A", SecretAccessKey: "S", SessionToken: "T", Expiration: expires.Format(time.RFC3339)}, nil
	})
	b.now = func() time.Time { return now }
	for range 3 {
		if _, err := b.Get("prod"); err != nil {
			t.Fatal(err)
		}
	}
	if fetched != 1 {
		t.Errorf("fetched %d times; want once", fetched)
	}
	now = now.Add(6 * time.Minute)
	if _, err := b.Get("prod"); err != nil || fetched != 2 {
		t.Errorf("4 minutes before its expiry: fetched %d, %v; want a second fetch", fetched, err)
	}
	if _, err := b.Get("perm"); err == nil {
		t.Error("a permanent key came out of the broker")
	}
	b.Forget()
	if len(b.cache) != 0 {
		t.Error("Forget left credentials")
	}
}

// T286 S3a (b): a call's socket answers only a process of that call's own
// sandbox, and only for the profile the call was started with; a refusal
// is said in the note.
func TestACallsSocketAnswersOnlyItsSandboxForItsProfile(t *testing.T) {
	x := newBridgeBox(t, os.Getpid())
	in := Input{RuntimeDir: filepath.Join(filepath.Dir(filepath.Dir(x.b.View().Folder)))}
	b := NewBroker(map[string]string{"prod": "", "dev": ""}, func(profile, region string) (Credentials, error) {
		if profile == "dev" {
			return Credentials{}, errors.New("no")
		}
		return Credentials{Version: 1, AccessKeyID: "FIXTURE-KEY-ID", SecretAccessKey: "FIXTURE-SECRET", SessionToken: "FIXTURE-TOKEN", Expiration: time.Now().Add(time.Hour).Format(time.RFC3339)}, nil
	})
	if err := x.b.SetBroker(b, in, "/unused"); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ask := func(cl *callListener, profile string) (string, string, int) {
		cmd := exec.Command(self, "sandbox", "credentials", "--socket", cl.socket, profile)
		cmd.Env = append(os.Environ(), InsideVariable+"=1")
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		code, _ := exitOf(cmd.Run())
		return out.String(), errs.String(), code
	}
	call := BridgeCall{Tool: "aws", Args: []string{"s3", "sync"}}
	cl, err := x.b.newCallListener(call, "prod")
	if err != nil {
		t.Fatal(err)
	}
	cl.setRoot(os.Getpid())
	if out, errs, code := ask(cl, "prod"); code != 0 || !strings.Contains(out, `"AccessKeyId":"FIXTURE-KEY-ID"`) || !strings.Contains(out, `"Version":1`) || errs != "" {
		t.Errorf("its own sandbox, its profile: exit %d, stdout %q, stderr %q; want the credentials", code, out, errs)
	}
	if out, errs, code := ask(cl, "dev"); code != 1 || out != "" || !strings.Contains(errs, "no credentials for profile dev: it asked for profile \"dev\", and this call was started for profile prod; fix: ") {
		t.Errorf("another profile: exit %d, stdout %q, stderr %q; want none", code, out, errs)
	}
	if cl.count() != 1 {
		t.Errorf("handed %d times; want once", cl.count())
	}
	cl.close()
	if _, err := os.Stat(cl.dir); !os.IsNotExist(err) {
		t.Errorf("the call's folder is still there (%v)", err)
	}
	sleeper := exec.Command("sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	defer sleeper.Process.Kill()
	other, err := x.b.newCallListener(call, "prod")
	if err != nil {
		t.Fatal(err)
	}
	defer other.close()
	other.setRoot(sleeper.Process.Pid)
	if out, errs, code := ask(other, "prod"); code != 1 || out != "" || !strings.Contains(errs, "it came from a process outside this run's sandbox") {
		t.Errorf("a process another call's sandbox did not start: exit %d, stdout %q, stderr %q; want none", code, out, errs)
	}
	if note := x.b.Note(); !strings.Contains(note, "the bridge refused 2 calls: a credentials request for aws s3 sync: it asked for profile") {
		t.Errorf("note %q; want the refused requests", note)
	}
	cmd := exec.Command(self, "sandbox", "credentials", "--socket", cl.socket, "prod")
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, InsideVariable+"=") })
	if out, err := cmd.Output(); err == nil || len(out) != 0 {
		t.Errorf("outside the sandbox: %q, %v; want nothing asked", out, err)
	}
}

// The pre-commit race (L96): a caller the peer check refuses is told why,
// whatever the order of its write and the listener's answer. The listener
// reads the request before it answers, and the caller, its write or read
// failing, still takes the answer it can read; with none, it is never told
// to retry as if the bridge had failed.
func TestARefusedCallerIsToldWhyWhateverTheOrder(t *testing.T) {
	x := newBridgeBox(t, os.Getpid())
	in := Input{RuntimeDir: filepath.Join(filepath.Dir(filepath.Dir(x.b.View().Folder)))}
	fetched := 0
	if err := x.b.SetBroker(NewBroker(map[string]string{"prod": ""}, func(string, string) (Credentials, error) {
		fetched++
		return Credentials{}, errors.New("no")
	}), in, "/unused"); err != nil {
		t.Fatal(err)
	}
	sleeper := exec.Command("sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	defer sleeper.Process.Kill()
	cl, err := x.b.newCallListener(BridgeCall{Tool: "aws", Args: []string{"s3", "sync"}}, "prod")
	if err != nil {
		t.Fatal(err)
	}
	defer cl.close()
	cl.setRoot(sleeper.Process.Pid)
	const outside = "it came from a process outside this run's sandbox"
	for _, wait := range []time.Duration{0, 50 * time.Millisecond, 300 * time.Millisecond} {
		for range 5 {
			conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: cl.socket, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			// The caller writes after the listener could have answered.
			time.Sleep(wait)
			got, why := askCredentials(conn, "prod")
			conn.Close()
			if got != nil || !strings.Contains(why, outside) || strings.Contains(why, "could not be sent") || strings.Contains(why, "could not be read") {
				t.Fatalf("written %v after the connection: %v, %q; want the refusal's own reason", wait, got, why)
			}
		}
	}
	// A caller that never writes is answered once the listener's short wait
	// for its request is over; and one gone before any answer is told what
	// happened, not to retry.
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: cl.socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var a credentialsAnswer
	if err := readMessage(conn, nil, &a); err != nil || !strings.Contains(a.Why, outside) {
		t.Errorf("a caller that sends nothing: %v, %+v; want the refusal", err, a)
	}
	conn.Close()
	if fetched != 0 {
		t.Errorf("a refused caller made the broker fetch %d times; want none", fetched)
	}
	if why := noAnswer(errors.New("broken pipe")); strings.Contains(why, "run the command again") || !strings.Contains(why, "only to the call's own tool") || !strings.Contains(why, "; fix: ") {
		t.Errorf("no answer at all: %q; want what happened and the fix that is true", why)
	}
}
