package sandbox

import (
	"slices"
	"strings"
	"testing"
)

// T287 F2 (S10): the work sandbox passes no cloud credential variable to a
// command, and hides the files the cloud tools' own variables name
// (AWS_SHARED_CREDENTIALS_FILE, AWS_CONFIG_FILE and their kin), wherever
// they lie: ~/.aws was hidden, a credentials file named elsewhere was not.
func TestT287TheCloudCredentialVariablesAreUnsetAndTheFilesTheyNameHidden(t *testing.T) {
	in := sample(with(machine, disk{
		"/home/u/keys": "dir", "/home/u/keys/aws-creds": "file", "/home/u/project/aws.conf": "file",
		"/home/u/keys/web-token": "file", "/home/u/keys/gcp.json": "file", "/home/u/keys/link": "-> /home/u/keys/gcp.json",
	}))
	secrets := []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN",
		"AWS_BEARER_TOKEN_BEDROCK", "GOOGLE_OAUTH_ACCESS_TOKEN", "CLOUDSDK_AUTH_ACCESS_TOKEN", "AZURE_CLIENT_SECRET", "AZURE_CLIENT_CERTIFICATE_PASSWORD",
		"AZURE_PASSWORD", "AZURE_STORAGE_KEY", "AZURE_STORAGE_CONNECTION_STRING", "AZURE_STORAGE_SAS_TOKEN", "ARM_CLIENT_SECRET", "ARM_ACCESS_KEY",
		"ARM_SAS_TOKEN", "ARM_CLIENT_CERTIFICATE_PASSWORD",
		// L69 A6: a service account's key itself, and the container
		// credentials endpoint's address.
		"GOOGLE_CREDENTIALS", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI"}
	for _, v := range secrets {
		in.Env[v] = "FAKE-example"
	}
	kept := map[string]string{"AWS_PROFILE": "p", "AWS_REGION": "us-east-1", "AWS_DEFAULT_REGION": "us-east-1", "AZURE_CLIENT_ID": "id", "GOOGLE_CLOUD_PROJECT": "p"}
	for k, v := range kept {
		in.Env[k] = v
	}
	in.Env["AWS_SHARED_CREDENTIALS_FILE"] = "/home/u/keys/aws-creds"
	in.Env["AWS_CONFIG_FILE"] = "aws.conf" // relative: the folder the command starts in
	in.Env["AWS_WEB_IDENTITY_TOKEN_FILE"] = "~/keys/web-token"
	in.Env["GOOGLE_APPLICATION_CREDENTIALS"] = "/home/u/keys/link"
	args := Args(in)
	got := strings.Join(args, " ")
	for _, v := range secrets {
		if !slices.Contains(CredentialVariables, v) || !strings.Contains(got, " --unsetenv "+v+" ") {
			t.Errorf("%s reaches a work command:\n%s", v, got)
		}
	}
	for k := range kept {
		if strings.Contains(got, "--unsetenv "+k+" ") {
			t.Errorf("%s, no credential, is unset:\n%s", k, got)
		}
	}
	for _, f := range []string{"/home/u/keys/aws-creds", "/home/u/project/aws.conf", "/home/u/keys/web-token", "/home/u/keys/gcp.json"} {
		// L69 A7: an empty read-only file, so a write fails instead of
		// vanishing into the null device (Open: --ro-bind-data).
		if !strings.Contains(got, " --ro-bind /dev/null "+f+" ") || strings.Contains(got, " --dev-bind /dev/null "+f+" ") {
			t.Errorf("%s, a file a cloud credential variable names, is not hidden read-only:\n%s", f, got)
		}
	}
	// The project stays writable around the hidden file.
	if !strings.Contains(got, " --bind /home/u/project /home/u/project ") {
		t.Errorf("the project is no longer writable:\n%s", got)
	}
}

// L69 A7: a stopped write to such a file says which variable hides it,
// never that sandbox.allow_write opens it.
func TestT287AStoppedWriteToAFileAVariableNamesSaysTheVariable(t *testing.T) {
	in := sample(with(machine, disk{"/home/u/project/aws.conf": "file"}))
	in.Env["AWS_CONFIG_FILE"] = "/home/u/project/aws.conf"
	got := Refusal(in, "/home/u/project/aws.conf", nil)
	if !strings.Contains(got, "AWS_CONFIG_FILE") || strings.Contains(got, "allow_write") || !strings.Contains(got, "no setting opens it") {
		t.Errorf("the note does not name the variable that hides the file: %s", got)
	}
}

// A variable that names a folder, a missing file, the home or the project
// hides nothing (the variables are the caller's: only a file is hidden).
func TestT287ACloudFileVariableThatNamesNoFileHidesNothing(t *testing.T) {
	d := with(machine, disk{"/home/u/keys": "dir", "/dev/null": "file", "/proc/self/environ": "file", "/home/u/keys/proc": "-> /proc/self/environ"})
	base := strings.Join(Args(sample(d)), " ")
	for _, value := range []string{"/home/u/keys", "/home/u/keys/missing", "/home/u", "/home/u/project", "/", "", "relative/missing", "/dev/null", "/proc/self/environ", "/home/u/keys/proc"} {
		in := sample(d)
		in.Env["AWS_CONFIG_FILE"] = value
		in.Env["AWS_SHARED_CREDENTIALS_FILE"] = value
		if got := strings.Join(Args(in), " "); got != base {
			t.Errorf("AWS_CONFIG_FILE=%q changed the arguments:\n%s\nwant:\n%s", value, got, base)
		}
	}
}
