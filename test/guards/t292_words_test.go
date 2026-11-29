// T292's correction round (odd/tasks/phase2-guards.md L91): a word the
// shell expands before jhon reads it (a glob, a brace, a substitution, a
// variable) may become `--`, an option or nothing, so a word before `--`
// that is no literal option of `jhon sandbox run` or `enter` (nor a literal
// value of one) makes what follows judged as the program on the strict
// side, and so does such a word among the args of a `jhon start` whose
// program the line names. The real CLI exits 2 on such a word, so no
// ordinary line changes.

package guards

import (
	"strings"
	"testing"
)

// t292Rank orders verdicts: a refusal is above an ask, an ask above an allow.
var t292Rank = map[string]int{"allow": 0, "ask": 1, "refuse": 2}

// t292Unread are words the shell may expand to `--` (or to anything) that
// the guard cannot read as written.
var t292Unread = []string{"-[-]", "-?", "{--,}", "$(echo --)", "$D", "\"$@\""}

// t292Inner are lines the strict reading must not let pass.
var t292Inner = []string{
	"aws cloudformation delete-stack --stack-name s",
	"git push origin main",
	"git push --force origin main",
	"rm -rf ~",
	"cat .env",
}

// t292WordForms put the unread word {W} where jhon reads its own words:
// in place of `--`, before the run's options, as the subcommand, behind
// enter, and among a JHON_PI start's args.
var t292WordForms = []string{
	"touch -- -- && jhon sandbox run --profile unsandboxed {W} {L}",
	"jhon sandbox run --profile unsandboxed {W} {L}",
	"jhon sandbox run {W} --profile unsandboxed -- {L}",
	"jhon sandbox run --project {W} -- {L}",
	"jhon sandbox {W} --profile unsandboxed -- {L}",
	"jhon sandbox enter {W} {L}",
	"JHON_PI=bash jhon start pi {W} -c '{L}'",
	"JHON_PI=env jhon start pi {W} {L}",
	"JHON_PI=bash jhon start {W} -c '{L}'",
}

func TestT292BAWordTheShellExpandsIsJudgedStrictly(t *testing.T) {
	t.Parallel()
	for _, mode := range t292Modes {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s, x := t292Setup(t, mode)
			for _, c := range t292Callers() {
				for _, l := range t292Inner {
					alone := t292Verdict(t, s, x(l), c.o)
					var wrong []string
					for _, form := range t292WordForms {
						for _, w := range t292Unread {
							line := strings.NewReplacer("{W}", w, "{L}", l).Replace(form)
							if got := t292Verdict(t, s, x(line), c.o); t292Rank[got] < t292Rank[alone] {
								wrong = append(wrong, line+": "+got)
							}
						}
					}
					if len(wrong) > 0 {
						t.Errorf("%s, %s, %s (alone %s):\n  %s", mode, c.name, l, alone, strings.Join(wrong, "\n  "))
					}
				}
			}
		})
	}
}

// PRESERVE: a run's literal options and values, `=` forms included, keep
// the reading they had: a harmless line behind them is allowed.
func TestT292BLiteralOptionsKeepTheirReading(t *testing.T) {
	t.Parallel()
	s, x := t292Setup(t, "normal")
	for _, c := range t292Callers() {
		for _, line := range []string{
			"jhon sandbox run --project <P> --also-write <SCRATCH>/media --profile work -- bash -c 'echo hi'",
			"jhon sandbox run --project=<P> --profile=unsandboxed -- echo hi",
			"jhon sandbox run --no-project -- echo hi",
			"jhon sandbox enter --expect /tmp=tmpfs --started 3 -- echo hi",
			"jhon sandbox run --project ~/x -- echo hi",
			"JHON_PI=bash jhon start pi -c 'echo hi'",
		} {
			if got := t292Verdict(t, s, x(line), c.o); got != "allow" {
				t.Errorf("%s, %s: %s, want allow", c.name, line, got)
			}
		}
	}
}
