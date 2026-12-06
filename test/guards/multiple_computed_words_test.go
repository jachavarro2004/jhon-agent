// T295 (odd/tasks/phase2-guards.md S10, S9; L102): T292's rule judges what
// follows a word the shell may rewrite (unreadWord) on the strict side, but
// it judged only from that first word, after it and after each literal
// `--`: a later unread word the shell may make `--` (`$E $(echo --)`,
// `$(echo unsandboxed) -[-]`, `"$P" -[-]`) hid the program behind it, so a
// line refused or asked written alone ran behind `jhon sandbox run
// --profile unsandboxed` with no judgement in super-yolo and only a later
// rule's ask in normal and yolo. No command here is run: each is a string
// in a hook payload.

package guards

import (
	"strings"
	"testing"
)

// t295Forms put two or more words the shell may rewrite before the line
// {L} wherever jhon reads its own words: among `sandbox run`'s options and
// values, around a literal `--`, behind `sandbox enter`, as jhon's or
// sandbox's subcommand, and among the args of a start whose program the
// line names (JHON_PI, JHON_CLAUDE).
var multipleComputedWordsForms = []string{
	// The verifier's forms (L102).
	"jhon sandbox run --profile unsandboxed $E $(echo --) {L}",
	"jhon sandbox run --profile unsandboxed \"$@\" $(echo --) {L}",
	"jhon sandbox run --profile $(echo unsandboxed) -[-] {L}",
	"jhon sandbox run --profile $(echo unsandboxed) $(echo --) {L}",
	"jhon sandbox run $(echo --profile unsandboxed) $(echo --) {L}",
	"jhon sandbox run --project \"$P\" -[-] {L}",
	"jhon sandbox run $E $E $(echo --) {L}",
	// Three unread words; unread words after a literal `--` the strict
	// reading reaches.
	"jhon sandbox run --profile unsandboxed $E $E $(echo --) {L}",
	"jhon sandbox run --profile unsandboxed $E {--,} $(echo --) {L}",
	"jhon sandbox run --profile $(echo unsandboxed) -- $E $(echo --) {L}",
	"jhon sandbox run $E -- $E $(echo --) {L}",
	// The options that open a folder or none.
	"jhon sandbox run --also-write \"$P\" -[-] {L}",
	"jhon sandbox run --no-project $E $(echo --) {L}",
	// enter and its options.
	"jhon sandbox enter $E $(echo --) {L}",
	"jhon sandbox enter --started \"$N\" -[-] {L}",
	"jhon sandbox enter --expect $(echo /tmp=tmpfs) $(echo --) {L}",
	"jhon sandbox enter --started 3 $E $E $(echo --) {L}",
	// An unread subcommand, jhon's and sandbox's.
	"jhon $(echo sandbox run --profile unsandboxed) $(echo --) {L}",
	"jhon sandbox $(echo run --profile unsandboxed) $(echo --) {L}",
	// A start whose program the line names, with two unread args.
	"JHON_PI=env jhon start pi $E $(echo --) {L}",
	"JHON_PI=bash jhon start pi $E $(echo --) -c '{L}'",
	"JHON_PI=env jhon start $E $E $(echo --) {L}",
	"JHON_CLAUDE=env jhon start $E $(echo --) {L}",
}

// Each form gets at least the verdict its line gets written alone, in
// every mode, for every caller.
func TestALaterUnreadWordHidesNoProgram(t *testing.T) {
	t.Parallel()
	for _, mode := range sandboxRunCommandReviewModes {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s, x := sandboxRunCommandReviewSetup(t, mode)
			for _, c := range sandboxRunCommandReviewCallers() {
				for _, l := range sandboxRunCommandReviewLines {
					alone := sandboxRunCommandReviewVerdict(t, s, x(l.line), c.o)
					var wrong []string
					for _, form := range multipleComputedWordsForms {
						line := strings.ReplaceAll(form, "{L}", l.line)
						if got := sandboxRunCommandReviewVerdict(t, s, x(line), c.o); shellExpandedOptionsRank[got] < shellExpandedOptionsRank[alone] {
							wrong = append(wrong, line+": "+got)
						}
					}
					if len(wrong) > 0 {
						t.Errorf("%s, %s, %s (alone %s):\n  %s", mode, c.name, l.name, alone, strings.Join(wrong, "\n  "))
					}
				}
			}
		})
	}
}

// PRESERVE: a harmless line behind the same words stays allowed, and the
// argv after a run's own literal `--` keeps the verdict it gets written
// alone, unread words and all (T292's rule: the CLI runs it as argv, so
// what the shell makes of it is what it makes of the line alone).
func TestAHarmlessLineBehindTheWordsStaysAllowed(t *testing.T) {
	t.Parallel()
	for _, mode := range sandboxRunCommandReviewModes {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s, x := sandboxRunCommandReviewSetup(t, mode)
			for _, c := range sandboxRunCommandReviewCallers() {
				for _, form := range multipleComputedWordsForms {
					line := strings.ReplaceAll(form, "{L}", "echo hi")
					if got := sandboxRunCommandReviewVerdict(t, s, x(line), c.o); got != "allow" {
						t.Errorf("%s, %s, %s: %s, want allow", mode, c.name, line, got)
					}
				}
				for _, l := range sandboxRunCommandReviewLines {
					argv := "$E $(echo --) " + l.line
					if got, want := sandboxRunCommandReviewVerdict(t, s, x("jhon sandbox run --profile unsandboxed -- "+argv), c.o), sandboxRunCommandReviewVerdict(t, s, x(argv), c.o); got != want {
						t.Errorf("%s, %s, jhon sandbox run --profile unsandboxed -- %s: %s, want %s, the argv's alone", mode, c.name, argv, got, want)
					}
				}
			}
		})
	}
}
