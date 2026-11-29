package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T287 F2 (S10): the work sandbox hid ~/.aws but passed the cloud
// credential variables (AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, …) to a
// sandboxed command, and left readable the credentials files
// AWS_SHARED_CREDENTIALS_FILE and AWS_CONFIG_FILE name outside ~/.aws.
// Now neither reaches it; the variables that are no credential (the
// profile, the region) still do, and a file named in the project hides
// only that file.
func TestT287CloudCredentialsDoNotReachAWorkCommand(t *testing.T) {
	keys := []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "GOOGLE_OAUTH_ACCESS_TOKEN", "AZURE_CLIENT_SECRET", "ARM_CLIENT_SECRET"}
	var extra []string
	for _, k := range keys {
		extra = append(extra, k+"="+secret)
	}
	b := newBox(t, extra...)
	creds, config := filepath.Join(b.base, "keys", "aws-creds"), filepath.Join(b.proj, "aws.conf")
	support.Write(t, b.base, map[string]string{"keys/aws-creds": "[default]\naws_secret_access_key = " + secret + "\n"})
	support.Write(t, b.proj, map[string]string{"aws.conf": "[default]\ncredential_process = echo " + secret + "\n"})
	b.env = append(b.env, "AWS_SHARED_CREDENTIALS_FILE="+creds, "AWS_CONFIG_FILE="+config, "AWS_PROFILE=p", "AWS_REGION=us-east-1")
	script := `for v in ` + strings.Join(keys, " ") + ` AWS_PROFILE AWS_REGION; do eval "echo $v=\${$v-none}"; done
cat "$AWS_SHARED_CREDENTIALS_FILE" "$AWS_CONFIG_FILE"; echo written > ok.txt && echo done`
	r := b.sh(t, b.proj, "", script)
	want := ""
	for _, k := range keys {
		want += k + "=none\n"
	}
	want += "AWS_PROFILE=p\nAWS_REGION=us-east-1\ndone\n"
	if strings.Contains(r.Out(), secret) || r.Code != 0 || r.Stdout != want {
		t.Errorf("exit %d, stdout %q, stderr %q; want each cloud credential unset, both files empty, the rest kept and the project writable", r.Code, r.Stdout, r.Stderr)
	}
	for _, f := range []string{creds, config} {
		if b, err := os.ReadFile(f); err != nil || !strings.Contains(string(b), secret) {
			t.Errorf("%s changed outside the sandbox: %q, %v", f, b, err)
		}
	}
	if !exists(filepath.Join(b.proj, "ok.txt")) {
		t.Errorf("a write to the project did not land")
	}
}

// L69 A7: the file a variable names is empty and read-only inside: a write
// to it fails (it used to vanish into the null device), the note names the
// variable that hides it, and the file outside is unchanged.
func TestT287AWriteToAFileACloudVariableNamesFailsWithItsNote(t *testing.T) {
	b := newBox(t)
	config := filepath.Join(b.proj, "aws.conf")
	support.Write(t, b.proj, map[string]string{"aws.conf": "[default]\nregion = " + secret + "\n"})
	b.env = append(b.env, "AWS_CONFIG_FILE="+config)
	r := b.sh(t, b.proj, "", `wc -c < "$AWS_CONFIG_FILE"; echo x > "$AWS_CONFIG_FILE"`)
	if r.Code == 0 || strings.TrimSpace(r.Stdout) != "0" || !strings.Contains(r.Stderr, "Read-only file system") ||
		!strings.Contains(r.Stderr, "AWS_CONFIG_FILE") || strings.Contains(r.Stderr, "allow_write") {
		t.Errorf("exit %d, stdout %q, stderr %q; want the file empty, the write refused read-only and the note naming AWS_CONFIG_FILE", r.Code, r.Stdout, r.Stderr)
	}
	if got, err := os.ReadFile(config); err != nil || !strings.Contains(string(got), secret) {
		t.Errorf("%s changed outside the sandbox: %q, %v", config, got, err)
	}
}
