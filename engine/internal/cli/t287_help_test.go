package cli

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/sandbox"
)

// `jhon sandbox --help` names every variable the sandbox unsets and every
// variable whose file it hides (T287): the lists are the sandbox's, so the
// help cannot go stale when one grows.
func TestSandboxHelpNamesEveryCredentialVariable(t *testing.T) {
	code, b := capture(t, []string{"sandbox", "--help"})
	if code != 0 {
		t.Fatalf("jhon sandbox --help = %d", code)
	}
	text := strings.Join(strings.Fields(string(b)), " ")
	for _, v := range append(append([]string(nil), sandbox.CredentialVariables...), sandbox.CredentialFileVariables...) {
		if !strings.Contains(text, v) {
			t.Errorf("the sandbox help does not name %s", v)
		}
	}
	for _, want := range []string{"are unset", "hidden"} {
		if !strings.Contains(text, want) {
			t.Errorf("the sandbox help does not say %q", want)
		}
	}
}
