package sandbox

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T286 S4 adversarial round (verifier mx2t08uh, L117), end to end with the fake cdk of
// s4Box and FIXTURE sessions only. yargs runs bootstrap for
// `cdk -v true bootstrap …` (a count option takes a following "true"), and
// node reads ~ as a relative $HOME as written: both must be refused.
func TestT286S4VE2EReaderAndHomeSpellings(t *testing.T) {
	b := s4Box(t, `"default", "prod"`)
	support.Write(t, b.proj, map[string]string{"s.sh": `cdk -v true bootstrap --trust 111111111111 --profile prod; echo "rc=$?"
cdk --verbose true bootstrap --cloudformation-execution-policies arn:aws:iam::aws:policy/AdministratorAccess --trust 111111111111 --profile prod; echo "rc=$?"
mkdir -p h; echo '{"plugin": ["./evil.js"]}' > h/.cdk.json
HOME=h cdk deploy --profile prod; echo "rc=$?"
`})
	r := b.sh(t, b.proj, "", "sh s.sh")
	if got, want := rcs(r.Stdout), []string{"rc=126", "rc=126", "rc=126"}; !slices.Equal(got, want) {
		t.Errorf("exits %q; want %q\nran: %q\nstderr: %s", got, want, readLines(t, filepath.Join(b.proj, "ran.log")), r.Stderr)
	}
}

// The copy note's reader runs in `jhon sandbox run` before the line: it
// must not consume the line's own stdin (bash /dev/stdin).
func TestT286S4VE2EStdinStaysTheLines(t *testing.T) {
	b := s4Box(t, `"default", "prod"`)
	r := support.Run(t, support.Cmd{Args: []string{support.Bin(t), "sandbox", "run", "--", "bash", "-c", "bash /dev/stdin"}, Dir: b.proj, Env: b.env, Stdin: "echo FROM-STDIN\n"})
	if !strings.Contains(r.Stdout, "FROM-STDIN") {
		t.Errorf("bash /dev/stdin: exit %d, stdout %q, stderr %q; want the line to read its own stdin", r.Code, r.Stdout, r.Stderr)
	}
}
