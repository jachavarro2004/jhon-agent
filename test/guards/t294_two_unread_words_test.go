// T294 verify (odd/tasks/v0-1-release.md L1818): an unread word, then one
// the shell may make `--`, must not hide the program behind `jhon sandbox
// run` (strictRest judges after every unread word, not only after a literal
// `--`). No command here is run: each is a string in a hook payload.

package guards

import (
	"strings"
	"testing"
)

// t294Forms put two or three words the guard cannot read (unreadWord)
// before the line, the last one a word the shell may make `--`.
var t294Forms = []string{
	// The verifier's forms (L1818).
	"jhon sandbox run --profile unsandboxed $E $(echo --) {L}",
	"jhon sandbox run --profile unsandboxed \"$@\" $(echo --) {L}",
	"jhon sandbox run --profile $(echo unsandboxed) -[-] {L}",
	"jhon sandbox run --profile $(echo unsandboxed) $(echo --) {L}",
	"jhon sandbox run $(echo --profile unsandboxed) $(echo --) {L}",
	"jhon sandbox run --project \"$P\" -[-] {L}",
	"jhon sandbox run $E $E $(echo --) {L}",
	// Three unread words.
	"jhon sandbox run --profile unsandboxed $E \"$@\" {--,} {L}",
	"jhon sandbox run --project \"$P\" $E -[-] {L}",
	"jhon sandbox run --profile $(echo unsandboxed) \"$@\" -[-] {L}",
}

// t294AfterDashes are the same words after a literal `--`: the program is
// argv, so the run gets what those words get written alone (T292's rule).
// A command word the guard cannot read is judged nowhere else either
// (`$E <line>` alone, v0.4.0 too): no stricter reading belongs to the run.
const t294AfterDashes = "jhon sandbox run --profile unsandboxed -- {W}"

func TestT294TwoUnreadWordsDoNotHideTheRunsProgram(t *testing.T) {
	t.Parallel()
	for _, mode := range t292Modes {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s, x := t292Setup(t, mode)
			for _, c := range t292Callers() {
				for _, l := range t292Lines {
					alone := t292Verdict(t, s, x(l.line), c.o)
					for _, f := range t294Forms {
						got := t292Verdict(t, s, x(strings.ReplaceAll(f, "{L}", l.line)), c.o)
						if t292Rank[got] < t292Rank[alone] {
							t.Errorf("%s, %s, %s (%s): %s, alone %s", mode, c.name, f, l.name, got, alone)
						}
					}
					words := "$E $(echo --) " + l.line
					if got, want := t292Verdict(t, s, x(strings.ReplaceAll(t294AfterDashes, "{W}", words)), c.o), t292Verdict(t, s, x(words), c.o); t292Rank[got] < t292Rank[want] {
						t.Errorf("%s, %s, %s (%s): %s, its words alone %s", mode, c.name, t294AfterDashes, l.name, got, want)
					}
				}
				if got := t292Verdict(t, s, x("jhon sandbox run --profile unsandboxed $E $(echo --) echo hi"), c.o); got != "allow" {
					t.Errorf("%s, %s: a harmless line behind the words: %s, want allow", mode, c.name, got)
				}
			}
		})
	}
}
