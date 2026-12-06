package guards

// T343 (L360, L368 G1-G3): a guard that ran out of time ends in a refusal
// that says the call may be run once more, and what the owner runs if it is
// refused the same way again. Nothing is remembered between the two runs:
// the retried call is judged in full, as any call is, and a guard that
// stalls again is refused again with the same words.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// t343Tail is what the watchdog's refusal says after who did not answer,
// the deadline and the git still running.
const repeatedCommandReviewTail = "; the call is refused, as every call no guard judged is. " +
	"Run the same call once more: a first read of a large repository can be slow, and the second is usually not. " +
	"If it is refused the same way again, do not run it a third time: the owner runs `jhon doctor` (and `jhon deliver check <change>` for a PR), " +
	"which name what is slow or blocked (a FIFO, a socket or a device where git or Jhon reads a file of the repository).\n"

// The same call, with the same environment, three times: while the
// settings file is a FIFO the guard stalls and the call is refused; once it
// is a file the guard answers and its own verdict is given (an allow, or
// its own refusal); a FIFO again, and the call is refused again, word for
// word. Only the file at the settings path changes between the runs: no
// state file, no environment variable and no cache of Jhon's decides.
func TestARetriedCallIsJudgedAgainInFull(t *testing.T) {
	t.Parallel()
	home, proj := realTemp(t), realTemp(t)
	settings := filepath.Join(realTemp(t), "settings.toml")
	env := gatingDeadlineEnv(t, home, "JHON_SETTINGS="+settings)
	args := []string{"pre-tool", "--agent", "*", "safety-guard", "secrets-guard", "route-guard"}
	stall := func() {
		t.Helper()
		if err := os.Remove(settings); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		fifo(t, settings)
	}
	answer := func() {
		t.Helper()
		if err := os.Remove(settings); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settings, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refusal := "jhon: safety-guard (jhon hook pre-tool) did not answer in 1.5s" + repeatedCommandReviewTail
	for _, c := range []struct{ command, verdict string }{
		{"ls", ""},
		{"setopt GLOB_SUBST", "safety-guard: refused: setopt GLOB_SUBST: it turns on zsh's GLOB_SUBST"},
	} {
		payload := bashPayload(t, proj, c.command, nil)
		stall()
		first, took, hung := gatingDeadlineRun(t, env, payload, args...)
		refusedOnTime(t, c.command+": first run", first, took, hung, "safety-guard (jhon hook pre-tool)")
		if first.Stderr != refusal {
			t.Errorf("%s: first run's stderr\n%q\nwant\n%q", c.command, first.Stderr, refusal)
		}

		answer()
		r, _, hung := gatingDeadlineRun(t, env, payload, args...)
		switch {
		case hung || strings.Contains(r.Stderr, "did not answer"):
			t.Errorf("%s: the run once more, with a guard that answers: exit %d, stderr %q; want the guard's verdict", c.command, r.Code, r.Stderr)
		case c.verdict == "" && (r.Code != 0 || r.Stderr != ""):
			t.Errorf("%s: the run once more: exit %d, stderr %q; want the guard's allow (exit 0, nothing on stderr)", c.command, r.Code, r.Stderr)
		case c.verdict != "" && (r.Code != 2 || !strings.HasPrefix(r.Stderr, c.verdict)):
			t.Errorf("%s: the run once more: exit %d, stderr %q; want the guard's own refusal %q", c.command, r.Code, r.Stderr, c.verdict)
		}

		stall()
		again, took, hung := gatingDeadlineRun(t, env, payload, args...)
		refusedOnTime(t, c.command+": stalled again", again, took, hung, "safety-guard (jhon hook pre-tool)")
		if again.Stderr != first.Stderr {
			t.Errorf("%s: refused again with other words:\n%q\nthe first time:\n%q", c.command, again.Stderr, first.Stderr)
		}
	}
}
