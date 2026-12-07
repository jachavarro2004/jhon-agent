// T228's adversarial round (odd/tasks/phase2-guards.md L125, verify
// mx2wr6v8; S10, S9, L111): forms of a command word the guard cannot read
// that 5d1456b still judged below the line written alone, and a
// command-word glob that walked the whole disk. The verifier's regression
// tests, numbered as the parent's blockers: B1 the glob that hangs, B2 a
// line's value behind a wrapper, B3 an unset alternative, B4 zsh's shapes
// and a glob with no folder, B5 the line's bindings R1 does not read, B6
// brace sequences and substitutions the reader can know. Each form runs once
// through the hook here; every cell is judged in process by
// engine/internal/safety/guard's command_form_classification_test.go. No command here is run: each
// is a string in a hook payload; the FIFO is made, never opened.

package guards

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// t228vNeverBelow is the verifier's name for t228NeverBelow: each form once
// through the hook; every form, line, mode and caller in process
// (engine/internal/safety/guard's TestFormsNeverBelowTheLineAlone, whose
// tables are these forms).
func commandExpansionBoundsNeverBelow(t *testing.T, forms []string) {
	t.Helper()
	commandWordClassificationNeverBelow(t, forms)
}

// B1: a command-word glob whose folder part holds a glob walked every
// folder it matched (base: 31 ms; 5d1456b: over 60 s for six levels from
// /); the guard answers promptly, and a harmless line stays allowed.
func TestVACommandWordGlobAnswersPromptly(t *testing.T) {
	t.Parallel()
	s, x := commandWordClassificationSetup(t, "normal")
	for _, line := range []string{"/*/*/*/*/*/*/x[y] a", "/*/*/*/*/x[y] a", "/proc/*/task/*/x[y] a", "/*/*/*/*/*/*/*/*/x[y] a"} {
		start := time.Now()
		got := sandboxRunCommandReviewVerdict(t, s, x(line), top())
		if d := time.Since(start); d > 2*time.Second || got != "allow" {
			t.Errorf("%s: %s after %v, want allow within 2s", line, got, d.Round(time.Millisecond))
		}
	}
}

// B1: a folder of 50,000 entries is listed only up to the cap, a FIFO and
// a device among a glob's matches are never opened (the matched program is
// read as a script only when it is a regular file), and a folder part that
// is no folder (a FIFO) is not listed: each answers promptly.
func TestB1AGlobsFolderIsReadBounded(t *testing.T) {
	t.Parallel()
	s, x := commandWordClassificationSetup(t, "normal")
	big := filepath.Join(s.scratch, "big")
	mkdir(t, big)
	for i := range 50000 {
		f, err := os.Create(filepath.Join(big, fmt.Sprintf("e%05d", i)))
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	fifos := filepath.Join(s.scratch, "fifos")
	mkdir(t, fifos)
	for _, n := range []string{"fifo", "pipe"} {
		if err := syscall.Mkfifo(filepath.Join(fifos, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, line := range []string{
		big + "/x[y] a", big + "/e4999[0-9] a", big + "/e*[0-9] a",
		fifos + "/fif[o] a", fifos + "/fifo/x[y] a", fifos + "/* a",
		"/dev/nul[l] a", "/dev/tt[y] a", "/dev/* a",
	} {
		start := time.Now()
		got := sandboxRunCommandReviewVerdict(t, s, x(line), top())
		if d := time.Since(start); d > 2*time.Second || got != "allow" {
			t.Errorf("%s: %s after %v, want allow within 2s", line, got, d.Round(time.Millisecond))
		}
	}
}

// B2: a whole line in a variable behind a wrapper is a value the line
// writes, as `X='{L}'; $X` is (R1).
var commandExpansionBoundsWrapperValue = []string{
	"X='{L}'; env $X", "X='{L}'; command $X", "X='{L}'; exec $X", "X='{L}'; nice $X",
	"X='{L}'; nohup $X", "X='{L}'; timeout 5 $X", "X='{L}'; setsid $X", "X='{L}'; stdbuf -o0 $X",
	"X='{L}'; time $X", "X='{L}'; echo x | xargs $X", "X='{L}'; find . -maxdepth 0 -exec $X \\;",
	"X='{L}'; builtin $X",
}

func TestVWrapperOfALineValueHidesNoLine(t *testing.T) {
	t.Parallel()
	commandExpansionBoundsNeverBelow(t, commandExpansionBoundsWrapperValue)
}

// B3: an alternative of a variable the line does not set is empty in the
// shell (`${X:+y}rm` runs rm), or the alternative when the environment
// sets it: both are read.
func TestVAnUnsetAlternativeIsReadEmpty(t *testing.T) {
	t.Parallel()
	commandExpansionBoundsNeverBelow(t, []string{"${X:+y}{W} {R}", "${X+y}{W} {R}", "{W}${X:+y} {R}", "\"${X:+y}{W}\" {R}"})
}

// B4: zsh's own command-word shapes, `=name` (EQUALS) and a glob qualifier
// on a path, and a glob with no folder that matches a file of the line's
// folder or a name the line creates.
func TestVZshShapesAndFolderGlobsHideNoLine(t *testing.T) {
	t.Parallel()
	commandExpansionBoundsNeverBelow(t, []string{
		"={W} {R}", "=env {L}", "<SCRATCH>/bin/{W}(N) {R}", "<SCRATCH>/bin/{G}(N) {R}",
		"X='{L}'; noglob ${=X}", "cd <SCRATCH>/bin && {G} {R}", "cd <SCRATCH>/bin && {W1}* {R}", "touch {W} && {G} {R}",
	})
}

// B5: values the line writes that the shell gives the command word through
// a binding or an operator R1 does not read.
func TestVLineBindingsHideNoLine(t *testing.T) {
	t.Parallel()
	commandExpansionBoundsNeverBelow(t, []string{
		"set -- {L}; \"$@\"", "set -- {L}; $*", "set -- {W}; $1 {R}", "set -- x {W}; shift; \"$@\" {R}",
		": ${X:='{L}'}; $X", ": ${X:={W}}; $X {R}", "X=; X+={W}; $X {R}", "X={W1}; X+={W2}; $X {R}", "X={W}; X+=' {R}'; $X",
		"read X <<< '{W}'; $X {R}", "read -r X <<< '{L}'; $X", "printf -v X %s {W}; $X {R}", "printf -v X '%s' '{L}'; $X",
		"for X in '{L}'; do $X; done", "while read X; do $X {R}; done <<< {W}",
		"a=(); a+=({L}); \"${a[@]}\"", "a=({L}); \"${a[@]:0}\"", "a[0]={W}; ${a[0]} {R}", "a=({W} x); $a[1] {R}",
		"Y={W}; X=Y; ${!X} {R}", "X=x{W}; ${X#x} {R}", "X={W}x; ${X%x} {R}", "X=y{W}; ${X/y/} {R}",
		"X={W}; ${X:0} {R}", "X=x{W}; ${X:1} {R}", "X={W}_; IFS=_; $X {R}",
		"X='{L}'; ${=X}", "X='{L}'; ${(z)X}", "X='{L}'; $=X",
		"X='{L}' bash -c '$X'", "env X='{L}' sh -c '$X'",
	})
}

// The general rule's bound (L135): a line that hands more than 64 texts to
// names and runs a command word the guard cannot read is refused with the
// fix; the same texts with no such word never enter the rule.
func TestTheTextsBoundRefusesOnlyBehindAnUnreadWord(t *testing.T) {
	t.Parallel()
	s, _ := commandWordClassificationSetup(t, "super-yolo")
	var b strings.Builder
	for i := range 70 {
		fmt.Fprintf(&b, "V%d=value%d; ", i, i)
	}
	for _, c := range sandboxRunCommandReviewCallers() {
		r := s.bash(t, b.String()+"$E status", c.o)
		if r.Code != 2 || !strings.Contains(r.Stderr, "more than 64 literal texts") || !strings.Contains(r.Stderr, "Write the command itself") {
			t.Errorf("%s: 70 texts behind $E: exit %d, want the bound's refusal: %s%s", c.name, r.Code, r.Stdout, r.Stderr)
		}
		if got := sandboxRunCommandReviewVerdict(t, s, b.String()+"echo done", c.o); got != "allow" {
			t.Errorf("%s: 70 texts and no unread word: %s, want allow", c.name, got)
		}
	}
}

// B6: a brace sequence and a substitution whose output the reader can
// know (nested, or of two commands; the -c string of R8 too).
func TestVSequencesAndKnownSubstitutionsHideNoLine(t *testing.T) {
	t.Parallel()
	commandExpansionBoundsNeverBelow(t, []string{
		"{{W1}..{W1}}{W2} {R}", "$(echo $(echo {W})) {R}", "$(echo {W}; true) {R}", "$SH -c \"$(echo {L})\"",
	})
}
