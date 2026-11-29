package sandbox

// The credentials broker (T286 S3a, odd/tasks/phase2-guards.md L49, L50
// D4): a call of an AWS tool through the bridge gets the owner's
// credentials without the script, its environment or its sandbox ever
// holding them. The call's own sandbox gets a generated AWS config, one
// section per profile the owner's config names, each holding only its
// region and `credential_process = <jhon> sandbox credentials --socket
// <the call's socket> <profile>`, and an empty shared credentials file.
// When the tool asks, `jhon sandbox credentials` asks the run over that
// call's own socket; the run answers only a process of that call's sandbox
// and only for the profile the call was started with, from what it got
// outside from the owner's own tooling (`aws configure export-credentials
// --profile <p> --format process`), kept in memory for the run. A
// permanent key is exchanged outside for a one-hour session first
// (`aws sts get-session-token --duration-seconds 3600`): only the session
// enters.

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// BrokeredTools are the tools whose calls get the owner's credentials:
// those that read AWS's shared config (the CLI and the SDKs cdk and sam
// run on).
var BrokeredTools = []string{"aws", "cdk", "sam"}

// SessionRefresh is how close to its expiry a session is fetched again.
const SessionRefresh = 5 * time.Minute

// SessionSeconds is how long the session a permanent key is exchanged for
// lives (D4).
const SessionSeconds = "3600"

// Credentials are AWS credentials as a credential_process gives them.
// They live only in the run's memory, never on disk, in a log or in the
// audit.
type Credentials struct {
	Version         int    `json:"Version"`
	AccessKeyID     string `json:"AccessKeyId"`
	SecretAccessKey string `json:"SecretAccessKey"`
	SessionToken    string `json:"SessionToken,omitempty"`
	Expiration      string `json:"Expiration,omitempty"`
}

// Permanent is whether c is a long-term key: no session token.
func (c Credentials) Permanent() bool { return c.SessionToken == "" }

// fresh is whether c may still be handed at now: it has an expiry more
// than SessionRefresh away. A session with no expiry is fetched again
// for every call.
func (c Credentials) fresh(now time.Time) bool {
	at, err := time.Parse(time.RFC3339, c.Expiration)
	return err == nil && at.After(now.Add(SessionRefresh))
}

// AWSProfiles are the profiles the owner's AWS config text names, each
// with its region ("" for none): `[default]` and `[profile <name>]`, and
// in the shared credentials file's text `[<name>]` (its headers alone are
// read). default is always one: the AWS tools' chain (the owner's
// environment, an instance's role) answers for it with no file. A name
// with anything but letters, digits and `_.@-` is left out: it could not
// be written into the generated config's command.
func AWSProfiles(config, credentials string) map[string]string {
	out := map[string]string{"default": ""}
	section := func(line string, config bool) (string, bool) {
		l := strings.TrimSpace(line)
		if !strings.HasPrefix(l, "[") || !strings.HasSuffix(l, "]") {
			return "", false
		}
		name := strings.TrimSpace(l[1 : len(l)-1])
		if config && name != "default" {
			rest, ok := strings.CutPrefix(name, "profile ")
			if !ok {
				return "", false
			}
			name = strings.TrimSpace(rest)
		}
		return name, profileName(name)
	}
	cur := ""
	sc := bufio.NewScanner(strings.NewReader(config))
	for sc.Scan() {
		if name, ok := section(sc.Text(), true); ok {
			cur = name
			if _, seen := out[name]; !seen {
				out[name] = ""
			}
			continue
		} else if strings.HasPrefix(strings.TrimSpace(sc.Text()), "[") {
			cur = ""
			continue
		}
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok && cur != "" && strings.TrimSpace(k) == "region" {
			out[cur] = strings.TrimSpace(v)
		}
	}
	sc = bufio.NewScanner(strings.NewReader(credentials))
	for sc.Scan() {
		if name, ok := section(sc.Text(), false); ok {
			if _, seen := out[name]; !seen {
				out[name] = ""
			}
		}
	}
	return out
}

// profileName is whether name may be written into the generated config.
func profileName(name string) bool {
	return name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.@-") == ""
}

// BrokerConfig is the AWS config a call's sandbox gets: per profile, in
// name order, only its region and the credential_process that asks the
// call's socket for that profile.
func BrokerConfig(profiles map[string]string, jhon, socket string) string {
	names := make([]string, 0, len(profiles))
	for n := range profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		if n == "default" {
			b.WriteString("[default]\n")
		} else {
			b.WriteString("[profile " + n + "]\n")
		}
		if r := profiles[n]; r != "" && profileName(r) {
			b.WriteString("region = " + r + "\n")
		}
		b.WriteString("credential_process = " + shQuote(jhon) + " sandbox credentials --socket " + shQuote(socket) + " " + n + "\n\n")
	}
	return b.String()
}

// CallProfile is the profile a call uses, as the AWS tools pick it: its
// --profile, else AWS_PROFILE, else AWS_DEFAULT_PROFILE in the script's
// environment, else default.
func CallProfile(call BridgeCall) string {
	for i, a := range call.Args {
		if a == "--" {
			break
		}
		if v, ok := strings.CutPrefix(a, "--profile="); ok {
			return v
		}
		if a == "--profile" && i+1 < len(call.Args) {
			return call.Args[i+1]
		}
	}
	for _, name := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE"} {
		if v := envValue(call.Env, name); v != "" {
			return v
		}
	}
	return "default"
}

// envValue is name's value in env, "" when unset.
func envValue(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], name+"="); ok {
			return v
		}
	}
	return ""
}

// OwnCredentials is whether the script's environment sets AWS credentials
// of its own (a local endpoint's test key): its call runs with them and
// gets none of the owner's, as before the broker.
func OwnCredentials(env []string) bool {
	return envValue(env, "AWS_ACCESS_KEY_ID") != "" || envValue(env, "AWS_SECRET_ACCESS_KEY") != "" || envValue(env, "AWS_SESSION_TOKEN") != ""
}

// brokerDropped are the variables of the script's environment a call that
// gets the owner's credentials runs without, the prefixed ones by their
// start: each moves where requests or credentials go (the endpoints, the
// CA, the proxies, another credential source), or puts code of the
// script's into the tool's process, which holds the credentials (the
// loader's, the interpreters', a shell's startup file, the pager the CLI
// runs, which could ask the call's socket as the tool does). S3a's list;
// S3b builds the full one.
var (
	brokerDropped = []string{"AWS_CA_BUNDLE", "AWS_CREDENTIAL_EXPIRATION", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE",
		"AWS_DATA_PATH", "AWS_PAGER", "PAGER", "EDITOR", "VISUAL", "BASH_ENV", "ENV", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS"}
	brokerPrefixes = []string{"AWS_ENDPOINT_URL", "AWS_CONTAINER_CREDENTIALS_", "LD_", "PYTHON", "NODE_", "PERL5", "RUBY"}
)

// BrokerEnv is env without brokerDropped, and the names it dropped, each
// once, AWS_CONFIG_FILE and AWS_SHARED_CREDENTIALS_FILE not among them
// (the broker sets its own).
func BrokerEnv(env []string) (kept, dropped []string) {
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if slices.Contains(brokerDropped, name) || slices.ContainsFunc(brokerPrefixes, func(p string) bool { return strings.HasPrefix(name, p) }) {
			if name != "AWS_CONFIG_FILE" && name != "AWS_SHARED_CREDENTIALS_FILE" && !slices.Contains(dropped, name) {
				dropped = append(dropped, name)
			}
			continue
		}
		kept = append(kept, kv)
	}
	return kept, dropped
}

// mintingCalls are the aws subcommands that print credentials or mint new
// ones (L49 D3): through the bridge they would hand the script what the
// broker keeps from it. S3b builds the full list.
var mintingCalls = []string{
	"configure export-credentials", "sts get-session-token", "sts assume-role", "sts assume-role-with-saml", "sts assume-role-with-web-identity",
	"sts get-federation-token", "sso get-role-credentials", "sso-oidc create-token", "ecr get-login-password", "ecr get-authorization-token",
	"ecr-public get-login-password", "ecr-public get-authorization-token", "codeartifact get-authorization-token", "eks get-token",
	"iam create-access-key", "iam create-service-specific-credential", "iam create-login-profile", "rds generate-db-auth-token",
	"redshift get-cluster-credentials", "redshift get-cluster-credentials-with-iam", "s3 presign", "cognito-identity get-credentials-for-identity",
}

// MintingProblem is why call, one that would get the owner's credentials,
// is refused for printing credentials or minting new ones, "" when it does
// not (mintingCalls).
func MintingProblem(call BridgeCall) string {
	if call.Tool != "aws" {
		return ""
	}
	sub := strings.Join(BridgeSubcommand(call.Tool, call.Args), " ")
	if !slices.Contains(mintingCalls, sub) {
		return ""
	}
	return "aws " + sub + " prints credentials or makes new ones, which the bridge never hands to a script (S10); fix: the owner runs it in their own terminal; a script uses the bridge's credentials through the AWS tools themselves"
}

// BrokerOptionProblem is why a call that would get the owner's credentials
// may not run with its options, "" when it may: --endpoint-url, --ca-bundle
// and --no-verify-ssl move where its requests go and whom it trusts.
func BrokerOptionProblem(call BridgeCall) string {
	for _, a := range call.Args {
		if a == "--" {
			break
		}
		name, _, _ := strings.Cut(a, "=")
		if name == "--endpoint-url" || name == "--ca-bundle" || name == "--no-verify-ssl" {
			return "its option " + name + " moves where a call with the owner's credentials sends them, so the bridge hands none to it; fix: run that " + call.Tool + " line alone, on a line of its own, where the owner sees it, or give the script credentials of its own for a local endpoint"
		}
	}
	return ""
}

// ProfileProblem is why profile is none the broker can hand credentials
// for, "" when it is one of profiles.
func ProfileProblem(profile string, profiles map[string]string) string {
	if _, ok := profiles[profile]; ok {
		return ""
	}
	names := make([]string, 0, len(profiles))
	for n := range profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	have := "none"
	if len(names) > 0 {
		have = strings.Join(names, ", ")
	}
	return "it uses the AWS profile " + profile + ", which the owner's AWS config does not name (it names " + have + "); fix: name one of those with --profile, or ask the owner to add that profile to their AWS config"
}

// Fetcher gets a profile's credentials outside the sandbox.
type Fetcher func(profile, region string) (Credentials, error)

// ExchangeError is a permanent key that could not be exchanged for a
// session (D4): the call is refused, as nothing but a session enters. Any
// other error is credentials the owner's tooling could not give: the call
// runs without them, as before the broker, and the run's note says why.
type ExchangeError struct{ Why string }

func (e *ExchangeError) Error() string { return e.Why }

// Broker hands out the owner's credentials for a run: fetched once per
// profile through fetch, kept in memory until they are within
// SessionRefresh of their expiry, and dropped at the run's end (Forget).
type Broker struct {
	Profiles map[string]string
	fetch    Fetcher
	now      func() time.Time
	mu       sync.Mutex
	cache    map[string]Credentials
}

// NewBroker is a broker for profiles whose credentials fetch gets.
func NewBroker(profiles map[string]string, fetch Fetcher) *Broker {
	return &Broker{Profiles: profiles, fetch: fetch, now: time.Now, cache: map[string]Credentials{}}
}

// Get is profile's credentials, fetched again when there are none fresh.
// A permanent key never comes out of it (the fetcher exchanges it).
func (b *Broker) Get(profile string) (Credentials, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.cache[profile]; ok && c.fresh(b.now()) {
		return c, nil
	}
	c, err := b.fetch(profile, b.Profiles[profile])
	if err != nil {
		return Credentials{}, err
	}
	if c.Permanent() || c.AccessKeyID == "" || c.SecretAccessKey == "" {
		return Credentials{}, &ExchangeError{"the owner's tooling gave no session for profile " + profile + ", and only a session enters the sandbox; fix: run that line alone, on a line of its own"}
	}
	b.cache[profile] = c
	return c, nil
}

// Forget drops every credential b holds.
func (b *Broker) Forget() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k := range b.cache {
		delete(b.cache, k)
	}
}

// OwnerFetcher gets a profile's credentials with the owner's own AWS CLI
// (aws, a file outside every writable folder) and environment (env, the
// owner's, PATH none a sandboxed command may change): `aws configure
// export-credentials --profile <p> --format process`, so SSO refresh,
// assume-role and the login caches stay outside; a permanent key is
// exchanged for a one-hour session (`aws sts get-session-token
// --duration-seconds 3600`, the key given in the environment of that one
// command), and only the session comes out. What the commands print on
// stderr is said in the error, never what they print on stdout.
func OwnerFetcher(aws string, env []string) Fetcher {
	run := func(env []string, args ...string) ([]byte, error) {
		cmd := exec.Command(aws, args...)
		cmd.Env = env
		var errs strings.Builder
		cmd.Stderr = &errs
		out, err := cmd.Output()
		if err != nil {
			why := strings.TrimSpace(errs.String())
			if i := strings.IndexByte(why, '\n'); i >= 0 {
				why = why[:i]
			}
			if why == "" {
				why = err.Error()
			}
			return nil, errors.New(why)
		}
		return out, nil
	}
	base := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "AWS_PROFILE" || name == "AWS_DEFAULT_PROFILE"
	})
	return func(profile, region string) (Credentials, error) {
		out, err := run(base, "configure", "export-credentials", "--profile", profile, "--format", "process")
		if err != nil {
			return Credentials{}, errors.New("the owner's AWS CLI gave no credentials for profile " + profile + " (" + err.Error() + "); fix: the owner signs in for that profile (aws sso login --profile " + profile + "), then the script runs again")
		}
		var c Credentials
		if json.Unmarshal(out, &c) != nil || c.AccessKeyID == "" || c.SecretAccessKey == "" {
			return Credentials{}, errors.New("the owner's AWS CLI gave no credentials Jhon can read for profile " + profile + "; fix: run that line alone, on a line of its own")
		}
		if !c.Permanent() {
			return c, nil
		}
		// D4: the permanent key is exchanged here and never enters.
		key := slices.DeleteFunc(slices.Clone(base), func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return strings.HasPrefix(name, "AWS_ACCESS_KEY_ID") || strings.HasPrefix(name, "AWS_SECRET_ACCESS_KEY") || strings.HasPrefix(name, "AWS_SESSION_TOKEN")
		})
		key = append(key, "AWS_ACCESS_KEY_ID="+c.AccessKeyID, "AWS_SECRET_ACCESS_KEY="+c.SecretAccessKey)
		args := []string{"sts", "get-session-token", "--duration-seconds", SessionSeconds, "--output", "json"}
		if region != "" {
			args = append(args, "--region", region)
		}
		out, err = run(key, args...)
		c = Credentials{}
		if err != nil {
			return Credentials{}, &ExchangeError{"profile " + profile + " holds a permanent key, which the bridge exchanges for a one-hour session before anything enters the sandbox, and the exchange failed (" + err.Error() + "); fix: give the profile a session the owner signs in for (SSO, a role), or run that line alone, on a line of its own, where the owner's key is used outside"}
		}
		var s struct {
			Credentials struct {
				AccessKeyID     string `json:"AccessKeyId"`
				SecretAccessKey string `json:"SecretAccessKey"`
				SessionToken    string `json:"SessionToken"`
				Expiration      string `json:"Expiration"`
			} `json:"Credentials"`
		}
		if json.Unmarshal(out, &s) != nil || s.Credentials.SessionToken == "" {
			return Credentials{}, &ExchangeError{"profile " + profile + " holds a permanent key, and its exchange for a one-hour session gave nothing Jhon can read; fix: run that line alone, on a line of its own"}
		}
		return Credentials{Version: 1, AccessKeyID: s.Credentials.AccessKeyID, SecretAccessKey: s.Credentials.SecretAccessKey, SessionToken: s.Credentials.SessionToken, Expiration: s.Credentials.Expiration}, nil
	}
}

// OwnerAWSConfig is the text of the owner's AWS config and shared
// credentials files for in (AWS_CONFIG_FILE and
// AWS_SHARED_CREDENTIALS_FILE in in.Env, else ~/.aws/config and
// ~/.aws/credentials), read outside the sandbox; "" for one that cannot be
// read. Only the profiles' names and regions are kept of them
// (AWSProfiles).
func OwnerAWSConfig(in Input) (config, credentials string) {
	read := func(variable, rel string) string {
		p := in.Env[variable]
		switch {
		case p == "":
			p = in.under(rel)
		case strings.HasPrefix(p, "~/"):
			p = in.under(p[2:])
		case !filepath.IsAbs(p):
			p = filepath.Join(in.Cwd, p)
		}
		data, err := os.ReadFile(p)
		if err != nil || len(data) > 1<<20 {
			return ""
		}
		return string(data)
	}
	return read("AWS_CONFIG_FILE", ".aws/config"), read("AWS_SHARED_CREDENTIALS_FILE", ".aws/credentials")
}
