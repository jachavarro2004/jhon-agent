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
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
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

// brokerKept are the AWS_*, CDK_* and SAM_* variables of the script's
// environment a call that gets the owner's credentials keeps (T286 S3b):
// the profile's choice, the region, the output, retries, and settings that
// hold no credential, no endpoint and nothing that runs. Every other one is
// dropped and named in the note. The CDK_ ones are checked against the
// installed cdk's source (T286 S4, cdkVersion): its yargs reads every
// CDK_<OPTION> variable as that option (.env('CDK')), and none of the
// three kept names one, so CDK_APP, CDK_PLUGIN, CDK_PROFILE, CDK_PROXY and
// the rest are dropped. The SAM_ one is the documented one Jhon knows (sam
// is not installed here).
var brokerKept = []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_DEFAULT_OUTPUT", "AWS_RETRY_MODE", "AWS_MAX_ATTEMPTS",
	"AWS_EC2_METADATA_DISABLED", "AWS_STS_REGIONAL_ENDPOINTS", "AWS_SDK_LOAD_CONFIG", "AWS_NODEJS_CONNECTION_REUSE_ENABLED", "AWS_CLI_FILE_ENCODING",
	"CDK_DEFAULT_ACCOUNT", "CDK_DEFAULT_REGION", "CDK_DISABLE_VERSION_CHECK", "SAM_CLI_TELEMETRY"}

// brokerDropped are the other variables of the script's environment such a
// call runs without, the prefixed ones by their start: each moves where
// requests go (the proxies, the CA files) or puts code of the script's into
// the tool's process, which holds the credentials (the loader's, the
// interpreters', a shell's startup file, the pager or editor the CLI runs,
// which could ask the call's socket as the tool does).
var (
	brokerDropped = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "PAGER", "EDITOR", "VISUAL", "BASH_ENV", "ENV", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS"}
	brokerPrefixes = []string{"LD_", "PYTHON", "NODE_", "PERL5", "RUBY"}
)

// BrokerEnv is env as the tool of a call that gets the owner's credentials
// gets it: its AWS_*, CDK_* and SAM_* variables on brokerKept alone, the
// variables of brokerDropped out; and the names it dropped, each once,
// AWS_CONFIG_FILE and AWS_SHARED_CREDENTIALS_FILE not among them (the
// broker sets its own). BrokerSet are the variables the broker adds.
func BrokerEnv(env []string) (kept, dropped []string) {
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if brokerDenied(name) {
			if name != "AWS_CONFIG_FILE" && name != "AWS_SHARED_CREDENTIALS_FILE" && !slices.Contains(dropped, name) {
				dropped = append(dropped, name)
			}
			continue
		}
		kept = append(kept, kv)
	}
	return kept, dropped
}

// BrokerSet are the variables the tool of a call that gets the owner's
// credentials runs with besides its config's: no pager and no prompt, so
// the CLI runs nothing of the script's and waits for no one.
func BrokerSet() []string { return []string{"AWS_PAGER=", "AWS_CLI_AUTO_PROMPT=off"} }

// mintingCalls are the aws calls that print credentials, tokens, passwords
// or signed URLs, or mint new ones (L49 D3): through the bridge they would
// hand the script what the broker keeps from it. A deny list, read from
// the installed AWS CLI's own data (aws-cli 2.37.9, 2026-11-29) by name and
// by output shape: botocore's operations whose answer carries credential
// material (temporary AWS keys, private keys, passwords, API or stream key
// values, client secrets, session or join tokens, pre-signed URLs), and the
// CLI's own commands that print or make them (its customizations). It can
// miss a call, and a call AWS adds later is not on it (docs/safety-guard.md
// says how the list was read, so it can be read again). The account's
// stored values (D5) pass, as on a line of their own.
var mintingCalls = []string{
	// The CLI's own commands.
	"configure export-credentials", "configure mfa-login", "configure sso", "login", "sso login", "ecr get-login-password", "ecr-public get-login-password",
	"eks get-token", "rds generate-db-auth-token", "dsql generate-db-connect-auth-token", "dsql generate-db-connect-admin-auth-token", "codeartifact login",
	"s3 presign", "iam create-virtual-mfa-device",
	// codecommit credential-helper get prints a signed password for git;
	// deploy register makes an IAM user's access key and prints it (L104).
	"codecommit credential-helper", "deploy register",
	// botocore's operations.
	"acm get-acme-external-account-binding-credentials",
	"amplifybackend create-token",
	"amplifybackend get-token",
	"amplifyuibuilder exchange-code-for-token",
	"amplifyuibuilder refresh-token",
	"athena create-presigned-notebook-url",
	"bedrock-agentcore get-resource-oauth2-token",
	"bedrock-agentcore get-resource-payment-token",
	"bedrock-agentcore get-workload-access-token",
	"bedrock-agentcore get-workload-access-token-for-jwt",
	"bedrock-agentcore get-workload-access-token-for-user-id",
	"chime regenerate-security-token",
	"cloudwatchomni get-space-credentials-for-organization",
	"codeartifact get-authorization-token",
	"codecatalyst create-access-token",
	"cognito-identity get-credentials-for-identity",
	"cognito-identity get-open-id-token",
	"cognito-identity get-open-id-token-for-developer-identity",
	"cognito-idp add-user-pool-client-secret",
	"cognito-idp admin-initiate-auth",
	"cognito-idp admin-respond-to-auth-challenge",
	"cognito-idp associate-software-token",
	"cognito-idp get-client-token",
	"cognito-idp get-tokens-from-refresh-token",
	"cognito-idp initiate-auth",
	"cognito-idp respond-to-auth-challenge",
	"connect create-auth-code",
	"connect get-federation-token",
	"connectparticipant get-authentication-url",
	"datazone get-environment-credentials",
	"datazone get-iam-portal-login-url",
	"ec2 get-password-data",
	"ecr get-authorization-token",
	"ecr-public get-authorization-token",
	"eks-auth assume-role-for-pod-identity",
	"emr get-cluster-session-credentials",
	"emr get-on-cluster-app-ui-presigned-url",
	"emr get-persistent-app-ui-presigned-url",
	"emr-containers get-managed-endpoint-session-credentials",
	"finspace-data get-programmatic-access-credentials",
	"gamelift get-compute-auth-token",
	"gamelift request-upload-credentials",
	"grafana create-workspace-service-account-token",
	"iam create-access-key",
	"iam create-login-profile",
	"iam create-service-specific-credential",
	"iam reset-service-specific-credential",
	"iam update-login-profile",
	"iotsecuretunneling open-tunnel",
	"iotsecuretunneling rotate-tunnel-access-token",
	"ivs-realtime create-participant-token",
	"ivschat create-chat-token",
	"kinesisanalyticsv2 create-application-presigned-url",
	"kms derive-shared-secret",
	"kms generate-data-key",
	"kms generate-data-key-pair",
	"lakeformation get-temporary-data-location-credentials",
	"lakeformation get-temporary-glue-partition-credentials",
	"lakeformation get-temporary-glue-table-credentials",
	"lambda-microvms create-microvm-auth-token",
	"lambda-microvms create-microvm-shell-auth-token",
	"license-manager create-token",
	"license-manager get-access-token",
	"lightsail create-bucket-access-key",
	"lightsail create-container-service-registry-login",
	"lightsail get-relational-database-master-user-password",
	"mwaa create-cli-token",
	"mwaa create-web-login-token",
	"pca-connector-scep get-challenge-password",
	"qapps create-presigned-url",
	"redshift get-cluster-credentials",
	"redshift get-cluster-credentials-with-iam",
	"redshift get-identity-center-auth-token",
	"redshift-serverless get-credentials",
	"redshift-serverless get-identity-center-auth-token",
	"route53domains retrieve-domain-auth-code",
	"route53globalresolver create-access-token",
	"route53globalresolver get-access-token",
	"sagemaker create-hub-content-presigned-urls",
	"sagemaker create-partner-app-presigned-url",
	"sagemaker create-presigned-domain-url",
	"sagemaker create-presigned-mlflow-app-url",
	"sagemaker create-presigned-mlflow-tracking-server-url",
	"sagemaker create-presigned-notebook-instance-url",
	"signin create-o-auth2-token",
	"signin create-oauth2-token",
	"signin create-oauth2-token-with-iam",
	"ssm get-access-token",
	"sso get-role-credentials",
	"sso-oidc create-token",
	"sso-oidc create-token-with-iam",
	"storagegateway describe-chap-credentials",
	"sts assume-role",
	"sts assume-role-with-saml",
	"sts assume-role-with-web-identity",
	"sts get-delegated-access-token",
	"sts get-federation-token",
	"sts get-session-token",
	"sts get-web-identity-token",
	// New long-lived key material or API keys (L100 B5), from a second scan
	// of the installed CLI's data for create-*key*, *private-key*, export-*,
	// get-*secret*, *-access-key*, *-credentials*, *-token*, *-password*.
	"acm export-certificate",
	"apigateway create-api-key",
	"appsync create-api-key",
	"bedrock-agentcore get-resource-api-key",
	"ec2 create-key-pair",
	"grafana create-workspace-api-key",
	"iot create-keys-and-certificate",
	"ivs batch-get-stream-key",
	"ivs create-stream-key",
	"ivs get-stream-key",
	"lightsail create-key-pair",
	"lightsail download-default-key-pair",
	"payment-cryptography export-key",
	"wafv2 create-api-key",
	"wafv2 get-decrypted-api-key",
	// A third read, by output shape (L104 blocker 2): the operations whose
	// answer's members are credential material by name and by the data's
	// own sensitive mark, judged one by one (docs/safety-guard.md).
	// Temporary AWS keys.
	"codepipeline get-job-details",
	"codepipeline get-third-party-job-details",
	"codepipeline poll-for-jobs",
	"datazone get-connection",
	"deadline assume-fleet-role-for-read",
	"deadline assume-fleet-role-for-worker",
	"deadline assume-queue-role-for-read",
	"deadline assume-queue-role-for-user",
	"deadline assume-queue-role-for-worker",
	"finspace-data get-external-data-view-access-details",
	"gamelift create-build",
	"gamelift get-compute-access",
	"lakeformation assume-decorated-role-with-saml",
	"lightsail get-bucket-access-keys",
	"s3api create-session",
	"s3control get-data-access",
	"sts assume-root",
	// Private keys; and KMS's data keys without their plaintext, which one
	// kms decrypt turns into what generate-data-key(-pair) prints.
	"gamelift get-instance-access",
	"iot create-provisioning-claim",
	"kms generate-data-key-pair-without-plaintext",
	"kms generate-data-key-without-plaintext",
	"lightsail get-instance-access-details",
	// Passwords and session endpoints' tokens.
	"athena get-session-endpoint",
	"emr get-session-endpoint",
	"emr-serverless get-session-endpoint",
	"finspace-data reset-user-password",
	"glue get-session-endpoint",
	"mediapackage configure-logs",
	"mediapackage create-channel",
	"mediapackage describe-channel",
	"mediapackage list-channels",
	"mediapackage rotate-channel-credentials",
	"mediapackage rotate-ingest-endpoint-credentials",
	"mediapackage update-channel",
	"pca-connector-scep create-challenge",
	"route53domains transfer-domain-to-another-aws-account",
	// API and stream key values.
	"ivs create-channel",
	"ivs-realtime create-ingest-configuration",
	"ivs-realtime get-ingest-configuration",
	"ivs-realtime update-ingest-configuration",
	"location create-key",
	"location describe-key",
	// Client and shared secrets.
	"codebuild create-webhook",
	"codebuild update-webhook",
	"cognito-idp create-user-pool-client",
	"cognito-idp describe-user-pool-client",
	"cognito-idp update-user-pool-client",
	"pcs register-compute-node-group-instance",
	"sso-oidc register-client",
	// Participant, join and bot tokens.
	"chime create-bot",
	"chime get-bot",
	"chime list-bots",
	"chime update-bot",
	"chime-sdk-meetings batch-create-attendee",
	"chime-sdk-meetings create-attendee",
	"chime-sdk-meetings create-meeting-with-attendees",
	"chime-sdk-meetings get-attendee",
	"chime-sdk-meetings list-attendees",
	"chime-sdk-meetings update-attendee-capabilities",
	"connect create-participant",
	"connect start-assistant-contact",
	"connect start-chat-contact",
	"connect start-web-rtc-contact",
	"connectparticipant create-participant-connection",
	"gamelift get-player-connection-details",
	"ivs-realtime create-stage",
	// Pre-signed URLs.
	"artifact export-compliance-inquiry",
	"artifact get-report",
	"artifact get-term-for-report",
	"bedrock-agent-runtime get-document-content",
	"cognito-idp create-user-import-job",
	"cognito-idp describe-user-import-job",
	"cognito-idp list-user-import-jobs",
	"cognito-idp start-user-import-job",
	"cognito-idp stop-user-import-job",
	"connect get-prompt-file",
	"dataexchange create-job",
	"dataexchange get-job",
	"dataexchange list-jobs",
	"gamelift describe-fleet-events",
	"gamelift get-game-session-log-url",
	"greengrassv2 get-component-version-artifact",
	"groundstation get-agent-task-response-url",
	"mailmanager create-address-list-import-job",
	"mailmanager get-address-list-import-job",
	"mailmanager list-address-list-import-jobs",
	"qbusiness get-document-content",
	"security-ir get-case-attachment-download-url",
	"security-ir get-case-attachment-upload-url",
	"taxsettings get-tax-registration-document",
}

// MintingProblem is why call, one that would get the owner's credentials,
// is refused for printing credentials or making new ones, or for granting
// another account trust, "" when it does none of that: an aws call of
// mintingCalls, `cdk bootstrap --trust`, `--trust-for-lookup` and
// `--template` (cdkMintingProblem), and `sam pipeline bootstrap` and
// `pipeline init --bootstrap` (which make an IAM user with an access key,
// samMintingProblem). The cdk and sam calls are read past their global
// options, and fail closed as aws's do (T286 S4).
func MintingProblem(call BridgeCall) string {
	fix := "; fix: the owner runs it in their own terminal; a script uses the bridge's credentials through the AWS tools themselves"
	switch call.Tool {
	case "aws":
		// Its words after any global option (aws --region x sts …): its
		// first (aws login), and every two that follow each other, so that
		// an option Jhon does not know hides none (the strict side). A call
		// whose service and operation cannot be read is refused (L104).
		words, problem := awsWords(call.Args)
		if problem != "" {
			return problem
		}
		// API Gateway's keys print their value only when asked to: by
		// --include-value(s) or any prefix of it, which the operation's
		// parser takes as that option.
		if len(words) >= 2 && words[0] == "apigateway" && (words[1] == "get-api-key" || words[1] == "get-api-keys") && slices.ContainsFunc(call.Args, func(a string) bool {
			name, _, _ := strings.Cut(a, "=")
			return len(name) >= 3 && strings.HasPrefix("--include-values", name)
		}) {
			return "aws apigateway " + words[1] + " with its value prints credentials or makes new ones, which the bridge never hands to a script (S10)" + fix
		}
		for i := range words {
			for _, w := range []string{words[0], strings.Join(words[i:min(i+2, len(words))], " ")} {
				if slices.Contains(mintingCalls, w) {
					return "aws " + w + " prints credentials or makes new ones, which the bridge never hands to a script (S10)" + fix
				}
			}
		}
	case "cdk":
		return cdkMintingProblem(call, fix)
	case "sam":
		return samMintingProblem(call, fix)
	}
	return ""
}

// awsGlobalOptions are the AWS CLI's global options, each with whether it
// takes a value, as the installed CLI names them: aws-cli 2.37.9,
// awscli/data/cli.json's "options" and the --version its main parser adds
// (awscli/argparser.py), read 2026-11-29. Its main parser reads them
// anywhere in a call, each by any prefix of its name that no other one has
// (argparse's allow_abbrev, which awscli keeps).
var awsGlobalOptions = []struct {
	name  string
	value bool
}{
	{"--ca-bundle", true}, {"--cli-auto-prompt", false}, {"--cli-binary-format", true}, {"--cli-connect-timeout", true}, {"--cli-error-format", true},
	{"--cli-read-timeout", true}, {"--color", true}, {"--debug", false}, {"--endpoint-url", true}, {"--no-cli-auto-prompt", false}, {"--no-cli-pager", false},
	{"--no-paginate", false}, {"--no-sign-request", false}, {"--no-verify-ssl", false}, {"--output", true}, {"--profile", true}, {"--query", true},
	{"--region", true}, {"--version", false},
}

// awsGlobal is the global option an option word's name (its part before
// any =) is: the option in full, or the one it is a prefix of; with every
// global option it is a proper prefix of, in name order (more than one: the
// CLI refuses it as ambiguous). "" and none for a name of no global option.
// A prefix is at least one letter after the --.
func awsGlobal(name string) (option string, abbreviates []string) {
	if len(name) < 3 || !strings.HasPrefix(name, "--") {
		return "", nil
	}
	for _, o := range awsGlobalOptions {
		if o.name == name {
			return name, nil
		}
		if strings.HasPrefix(o.name, name) {
			abbreviates = append(abbreviates, o.name)
		}
	}
	if len(abbreviates) == 1 {
		return abbreviates[0], abbreviates
	}
	return "", abbreviates
}

// awsTakesValue is whether the global option o takes a value.
func awsTakesValue(o string) bool {
	return slices.ContainsFunc(awsGlobalOptions, func(g struct {
		name  string
		value bool
	}) bool {
		return g.name == o && g.value
	})
}

// awsWords are the words of an aws call's args that are no option and no
// global option's value, before `--`; a global option written by one
// prefix is placed as that option. Before the operation (its second
// word) the reader fails closed (L104): an option there that is none of
// the CLI's global options, one prefix of several, or a `--`, leaves the
// call's service and operation unread, and problem says why, with the fix.
// After the operation every other option is the operation's, passed over.
func awsWords(args []string) (words []string, problem string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if len(words) < 2 {
				return words, "it has a -- before the operation, so the bridge cannot tell which call it is, and it hands no credentials to a call it cannot read; fix: write the service and the operation first, as in aws <service> <operation> [options]"
			}
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			words = append(words, a)
			continue
		}
		name, _, eq := strings.Cut(a, "=")
		o, abbreviates := awsGlobal(name)
		if o != "" {
			if awsTakesValue(o) && !eq {
				i++
			}
			continue
		}
		if len(words) < 2 && len(abbreviates) > 1 {
			return words, ambiguousProblem(name, abbreviates)
		}
		if len(words) < 2 {
			return words, "its option " + name + " comes before the operation and is none of the AWS CLI's global options, so the bridge cannot tell which call it is, and it hands no credentials to a call it cannot read; fix: write " + name + " after the operation, as in aws <service> <operation> " + name + " …, or a global option in full"
		}
	}
	return words, ""
}

// ambiguousProblem is why an option word that abbreviates several of the
// AWS CLI's global options is refused, with the fix.
func ambiguousProblem(name string, abbreviates []string) string {
	return "its option " + name + " abbreviates more than one of the AWS CLI's global options (" + joinAnd(abbreviates) + "), which the CLI refuses as ambiguous; fix: write the one meant in full"
}

// brokerDenied is whether BrokerEnv drops name, a variable of the script's
// environment: one that moves where a call's requests or credentials go,
// or runs code of the script's beside them (its deny list).
func brokerDenied(name string) bool {
	tool := strings.HasPrefix(name, "AWS_") || strings.HasPrefix(name, "CDK_") || strings.HasPrefix(name, "SAM_")
	return tool && !slices.Contains(brokerKept, name) || slices.Contains(brokerDropped, name) || slices.ContainsFunc(brokerPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
}

// BrokerProfiles are the owner's profiles (AWSProfiles) the owner listed
// in sandbox.deploy_profiles (T286 S3b, L92): the only ones a call may be
// handed credentials for, and the only ones its generated config names.
func BrokerProfiles(owner map[string]string, listed []string) map[string]string {
	out := map[string]string{}
	for _, p := range listed {
		if r, ok := owner[p]; ok {
			out[p] = r
		}
	}
	return out
}

// ListedProblem is why profile gets no credentials as listed does not hold
// it, with the command the owner runs to list it; "" when listed holds it.
func ListedProblem(profile string, listed []string) string {
	if slices.Contains(listed, profile) {
		return ""
	}
	list := strings.Join(append(slices.Clone(listed), profile), ",")
	return "it uses the AWS profile " + profile + ", which sandbox.deploy_profiles does not list (it lists " + strings.Join(listed, ", ") + "); fix: the owner runs " +
		typed.Code("jhon settings set sandbox.deploy_profiles "+typed.Word(list), list) + " in their own terminal (inside the sandbox Jhon's settings are read-only)"
}

// UnlistedNote is what the run's note says when its AWS calls got no
// credentials because sandbox.deploy_profiles lists none.
const UnlistedNote = "no AWS profile is listed in sandbox.deploy_profiles, so the bridge handed no credentials; the owner lists one with `jhon settings set sandbox.deploy_profiles <profile>`"

// BrokerOptionProblem is why a call that would get the owner's credentials
// may not run with its options, "" when it may: --endpoint-url, --ca-bundle
// and --no-verify-ssl move where its requests go and whom it trusts.
//
// The AWS CLI takes an option by any unambiguous prefix of its name
// (argparse's allow_abbrev, which its parsers keep), so a word before any
// = that is a prefix of one of those options is that option (L100 B4). An
// aws call's word that is a proper prefix of any of its global options
// (awsGlobalOptions) is refused with the fix to write it in full (L104):
// the CLI's main parser reads it as that option wherever it stands, before
// the service, after the operation or between them, so it can be no
// operation's own parameter (the installed CLI has none that is a proper
// prefix of a global option); one that abbreviates several, which the CLI
// refuses as ambiguous, names them. An abbreviated --profile would choose
// a profile CallProfile does not read, and a repeated one keeps the last:
// both are refused, with the fix.
func BrokerOptionProblem(call BridgeCall) string {
	profiles := 0
	for _, a := range call.Args {
		if a == "--" {
			break
		}
		name, _, _ := strings.Cut(a, "=")
		if len(name) < 3 || !strings.HasPrefix(name, "--") {
			continue
		}
		option, abbreviates := name, []string(nil)
		if call.Tool == "aws" {
			option, abbreviates = awsGlobal(name)
		}
		for _, o := range []string{"--endpoint-url", "--ca-bundle", "--no-verify-ssl"} {
			if option == o || call.Tool != "aws" && strings.HasPrefix(o, name) {
				as := name
				if name != o {
					as += " (the CLI reads it as " + o + ")"
				}
				return "its option " + as + " moves where a call with the owner's credentials sends them, so the bridge hands none to it; fix: run that " + call.Tool + " line alone, on a line of its own, where the owner sees it, or give the script credentials of its own for a local endpoint"
			}
		}
		switch {
		case name == "--profile":
			profiles++
		case strings.HasPrefix("--profile", name) && (call.Tool != "aws" || option == "--profile"):
			return "its option " + name + " is --profile abbreviated, which the bridge does not read as a profile's choice; fix: write --profile in full"
		case len(abbreviates) == 1 && name != option:
			return "its option " + name + " is " + option + " abbreviated, which the AWS CLI reads as that global option wherever it stands, and the bridge reads only in full; fix: write " + option + " in full"
		case len(abbreviates) > 1:
			return ambiguousProblem(name, abbreviates)
		}
	}
	if profiles > 1 {
		return "it names --profile more than once, and the CLI would take the last; fix: name the profile once"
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
	// Listed is sandbox.deploy_profiles as the owner set it (L92): only a
	// profile on it is handed; with none listed nothing is.
	Listed []string
	fetch  Fetcher
	now    func() time.Time
	mu     sync.Mutex
	cache  map[string]Credentials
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
// command), and only the session comes out. Nothing the commands print
// goes into an error: their stderr is the owner's CLI's own, which may
// name what the agent should not see (L89 residual 7), so an error says
// only that the CLI failed, and the fix.
func OwnerFetcher(aws string, env []string) Fetcher {
	run := func(env []string, args ...string) ([]byte, error) {
		cmd := exec.Command(aws, args...)
		cmd.Env = env
		cmd.Stderr = io.Discard
		return cmd.Output()
	}
	base := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "AWS_PROFILE" || name == "AWS_DEFAULT_PROFILE"
	})
	return func(profile, region string) (Credentials, error) {
		out, err := run(base, "configure", "export-credentials", "--profile", profile, "--format", "process")
		if err != nil {
			return Credentials{}, errors.New("the owner's AWS CLI gave no credentials for profile " + profile + "; fix: the owner signs in for that profile (aws sso login --profile " + profile + "), then the script runs again")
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
			return Credentials{}, &ExchangeError{"profile " + profile + " holds a permanent key, which the bridge exchanges for a one-hour session before anything enters the sandbox, and the exchange failed in the owner's AWS CLI; fix: give the profile a session the owner signs in for (SSO, a role), or run that line alone, on a line of its own, where the owner's key is used outside"}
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

// OwnerAWSConfig is the text of the owner's AWS config and the section
// headers of the shared credentials file (credentialHeaders) for in (AWS_CONFIG_FILE and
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
		return p
	}
	// Read without blocking and within configLimit (readBounded, L117
	// blocker 3): a relative AWS_CONFIG_FILE names a file of the run's
	// folder, which a sandboxed line may have made a FIFO.
	if data, _, _, _ := readBounded(read("AWS_CONFIG_FILE", ".aws/config"), configLimit); data != nil {
		config = string(data)
	}
	return config, credentialHeaders(read("AWS_SHARED_CREDENTIALS_FILE", ".aws/credentials"))
}

// credentialHeaders are the section headers of the shared credentials file
// at p, each on its line, read line by line: every other line, a key's
// value among them, is dropped as it is read (L89 residual 6). "" for a
// file that cannot be read, or that is no regular file of at most
// configLimit (openBounded: opened without blocking, read within it).
func credentialHeaders(p string) string {
	f, _, _ := openBounded(p, configLimit)
	if f == nil {
		return ""
	}
	defer f.Close()
	var b strings.Builder
	sc := bufio.NewScanner(io.LimitReader(f, configLimit))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// awsToolKept are the variables of the script's environment a brokered
// aws keeps besides brokerKept's AWS_ ones: the locale, the terminal, the
// time zone and the size of the screen (L100 B2).
var awsToolKept = []string{"LANG", "TERM", "TZ", "COLUMNS", "LINES", "NO_COLOR"}

// AWSToolEnv is the environment of a brokered aws (L100 B2): by
// allowlist, of env only the locale (LANG, LC_*), TERM, TZ, COLUMNS, LINES,
// NO_COLOR and brokerKept's AWS_* variables; PATH the trusted path (the
// one the owner's CLI is found on, valid inside the sandbox), HOME home (a
// private empty folder of the call's), PYTHONNOUSERSITE=1, and BrokerSet.
// dropped names every other variable of env, PATH and HOME not among them
// (they are replaced), nor AWS_CONFIG_FILE and AWS_SHARED_CREDENTIALS_FILE.
// So no program of the script's PATH, no alias, user site or .pth of its
// HOME, no pager, configuration or module of its variables runs beside the
// credentials in that process or its children.
func AWSToolEnv(env []string, path, home string) (kept, dropped []string) {
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case slices.Contains(awsToolKept, name) || strings.HasPrefix(name, "LC_") || strings.HasPrefix(name, "AWS_") && slices.Contains(brokerKept, name):
			kept = append(kept, kv)
		case name == "PATH" || name == "HOME" || name == "AWS_CONFIG_FILE" || name == "AWS_SHARED_CREDENTIALS_FILE" || slices.Contains(dropped, name):
		default:
			dropped = append(dropped, name)
		}
	}
	kept = append(append(kept, "PATH="+path, "HOME="+home, "PYTHONNOUSERSITE=1"), BrokerSet()...)
	return kept, dropped
}
