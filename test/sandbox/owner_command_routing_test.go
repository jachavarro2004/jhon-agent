// T285 (odd/tasks/phase2-guards.md L47): the owner's `aws s3api head-object
// … --query [ContentLength,LastModified,ETag] --output text`, alone on its
// line, ran in the sandbox, where the credentials folder is hidden, and
// failed with "Unable to locate credentials" and no note. A deploy tool's
// arguments are not judged, so a pattern or a brace in one runs outside,
// passed as written; a pattern that names a file where the line runs keeps
// it inside, with a note that names the word. No real aws runs: a fake one
// prints its words and whether the credentials folder is visible.
package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t285Line is the owner's line, his bucket, key and account left out.
const ownerCommandRoutingLine = "aws s3api head-object --bucket b --key index.html --query [ContentLength,LastModified,ETag] --output text"

// The parent's reproduction through `jhon sandbox profile`, which needs no
// sandbox: the line is unsandboxed; git, gh and docker keep judging their
// arguments; a pattern that names a file in the project keeps it inside.
func TestTheOwnersLineIsUnsandboxed(t *testing.T) {
	proj, env := deployHome(t, "aws,cdk,sam")
	profileIs(t, proj, env, map[string]string{
		ownerCommandRoutingLine: "unsandboxed",
		strings.Replace(ownerCommandRoutingLine, "[ContentLength,LastModified,ETag]", "'[ContentLength,LastModified,ETag]'", 1): "unsandboxed",
		"cdk deploy Stack{A,B}":  "unsandboxed",
		"aws s3 cp $FILE s3://x": "work",
		"aws s3 ls ~/x":          "work",
		"aws s3 ls [x] | cat":    "work",
		"git push origin [x]":    "work",
		"gh api repos/*/x":       "work",
		"docker ps {a,b}":        "work",
	})
	support.Write(t, proj, map[string]string{"E": ""})
	profileIs(t, proj, env, map[string]string{ownerCommandRoutingLine: "work", "aws s3 ls [x]": "unsandboxed"})
}

// t285AWS puts a fake aws first on PATH: where it sees the credentials file
// it writes its words to words, one a line, and exits 0; else it says what
// the real one says and exits 253, as the owner's did.
func ownerCommandRoutingAWS(t *testing.T, b *box) (words string) {
	t.Helper()
	dir := filepath.Join(b.base, "aws-bin")
	words = filepath.Join(b.base, "aws-words")
	// Since T286 S3a the bridge's broker reads the profiles' names here,
	// and asks this fake for them, which gives none.
	support.Write(t, b.home, map[string]string{".aws/credentials": "[default]\nnot-a-secret = 1\n\n[prod]\nnot-a-secret = 1\n"})
	support.Write(t, dir, map[string]string{"aws": "#!/bin/sh\nif [ -f \"$HOME/.aws/credentials\" ]; then printf '%s\\n' \"$@\" > " + words + "; exit 0; fi\necho 'Unable to locate credentials. You can configure credentials by running \"aws configure\".' >&2\nexit 253\n"})
	if err := os.Chmod(filepath.Join(dir, "aws"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, kv := range b.env {
		if path, ok := strings.CutPrefix(kv, "PATH="); ok {
			b.env[i] = "PATH=" + dir + ":" + path
		}
	}
	return words
}

// The run: the owner's line runs outside, aws sees the credentials and
// gets the pattern as written, even where the shell's startup file
// (BASH_ENV) turns nullglob on, which would drop an unmatched pattern; with
// a file the pattern names in the project it runs inside, fails as the
// owner's did, and the note names the word, the file and the fix.
func TestTheOwnersLineRunsOutsideWithItsPatternAsWritten(t *testing.T) {
	b := newBox(t)
	words := ownerCommandRoutingAWS(t, &b)
	b.settings(t, "schema = 1\n\n[sandbox]\ndeploy_tools = [\"aws\", \"cdk\", \"sam\"]\n")
	support.Write(t, b.base, map[string]string{"bash_env": "shopt -s nullglob\n"})
	env := append(append([]string{}, b.env...), "BASH_ENV="+filepath.Join(b.base, "bash_env"))
	bash := realShell(t, "bash")
	run := func() support.Result {
		return support.Jhon(t, b.proj, env, "sandbox", "run", "--project", b.proj, "--profile", "unsandboxed", "--", bash, "-c", ownerCommandRoutingLine)
	}
	r := run()
	got, _ := os.ReadFile(words)
	want := "s3api\nhead-object\n--bucket\nb\n--key\nindex.html\n--query\n[ContentLength,LastModified,ETag]\n--output\ntext\n"
	if r.Code != 0 || r.Stderr != "" || string(got) != want {
		t.Fatalf("the owner's line: exit %d, stderr %q, aws got %q; want 0, no note, and %q", r.Code, r.Stderr, got, want)
	}
	support.Write(t, b.proj, map[string]string{"E": ""})
	r = run()
	note := "aws ran in the sandbox, not outside it: the word [ContentLength,LastModified,ETag] names a file here (E): the shell would put the names of the files it matches in its place, which the files' owner chooses, so it is passed as written only where it names none; fix: quote it, as in aws s3api head-object --bucket b --key index.html --query '[ContentLength,LastModified,ETag]' --output text, or name the files\n"
	// The one note goes on to say no profile is listed for the broker (S3b).
	if note = strings.TrimSuffix(viaBridge(note, 1), "\n"); r.Code != 253 || !strings.HasPrefix(r.Stderr, "Unable to locate credentials") || !strings.Contains(r.Stderr, "\n"+note+"; no AWS profile is listed in sandbox.deploy_profiles") {
		t.Errorf("with a file E in the project: exit %d, stderr %q; want 253, aws's error, then the note\n%q", r.Code, r.Stderr, note)
	}
}

// A line kept inside for its shape fails as the owner's did, exit 253, and
// still ends with the note, which names the word and the fix; the fix's
// line writes the pattern quoted (A2), so it needs no second note.
func TestAFailedDeployLineEndsWithItsNote(t *testing.T) {
	b := newBox(t)
	ownerCommandRoutingAWS(t, &b)
	b.settings(t, "schema = 1\n\n[sandbox]\ndeploy_tools = [\"aws\", \"cdk\", \"sam\"]\n")
	r := support.Jhon(t, b.proj, b.env, "sandbox", "run", "--project", b.proj, "--profile", "unsandboxed", "--", realShell(t, "bash"), "-c", "AWS_PROFILE=prod "+ownerCommandRoutingLine)
	note := "aws ran in the sandbox, not outside it: AWS_PROFILE=prod in front sets a variable for aws, which can change what it runs and where it sends its requests; fix: pass it as an option, as in " + strings.Replace(ownerCommandRoutingLine, "[ContentLength,LastModified,ETag]", "'[ContentLength,LastModified,ETag]'", 1) + " --profile prod\n"
	if note = strings.TrimSuffix(viaBridge(note, 1), "\n"); r.Code != 253 || !strings.Contains(r.Stderr, "\n"+note+"; no AWS profile is listed in sandbox.deploy_profiles") {
		t.Errorf("AWS_PROFILE=prod in front: exit %d, stderr %q; want 253 ending with\n%q", r.Code, r.Stderr, note)
	}
}

// T285 B1: a ~ inside a deploy tool's word (not at its start, not after =
// or :, no brace) is no tilde expansion and ran outside at base; it still does.
func TestATildeInsideAWordRunsOutsideAsAtBase(t *testing.T) {
	proj, env := deployHome(t, "aws,cdk,sam")
	profileIs(t, proj, env, map[string]string{
		"aws s3 cp notes.txt~ s3://b/": "unsandboxed",
		"aws s3 ls s3://b/a~b":         "unsandboxed",
		"aws s3 ls x~ [y]":             "unsandboxed",
		"aws s3 ls ~/x":                "work",
		"aws s3 ls {~,x}/y":            "work",
		"aws s3 ls --p=~/y":            "work",
		"aws s3 ls x:~/y":              "work",
	})
}
