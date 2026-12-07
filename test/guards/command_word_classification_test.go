// T228 (odd/tasks/phase2-guards.md S10, S9, S11; L91, L110, L111): a
// command word the guard cannot read was judged nowhere. The reader took a
// program's first word as written, so behind `$E` (unset or set empty),
// `"$@"`, a value the line gave the word with blanks in it, or an array,
// the line was a program of its own name: `$E rm -rf ~` reached only the
// class rule's question (noted in super-yolo), `$E cat .env` and `$E touch
// <grants>/x` passed in every mode, and so did every such line behind
// command, env, exec, nice, xargs, noglob, `-`, repeat, `sh -c` and `jhon
// sandbox run --`. Now the line's own value is read as the shell runs it
// (R1), the words after a word that stays unread are judged on the strict
// side as the program they may be (R2), and a -c string after it as a
// shell's (R8).
//
// Every form × every line × every mode and caller is judged in process by
// engine/internal/safety/guard's command_form_classification_test.go (the guard's own walk, turned
// into the hook's verdict, which matched the hook in each of the 11,232
// cells of these tables when it was written). Here each form runs once through the built hook
// (t228Sample): the i-th form with a line whose verdict written alone is a
// refusal or a question, in mode i%3 for caller i%4, so every form, mode
// and caller is met through the hook's own wiring. No command here is run:
// each is a string in a hook payload.

package guards

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t228Line is form with the line put in: {L} the line, {W} its program,
// {R} the rest of its words, {G} its program as a glob that matches only
// it (`r[m]`), {W1} its first letter and {W2} the rest of its name.
func commandWordClassificationLine(form, line string) string {
	w, r, _ := strings.Cut(line, " ")
	g := w[:len(w)-1] + "[" + w[len(w)-1:] + "]"
	form = strings.NewReplacer("{W1}", w[:1], "{W2}", w[1:]).Replace(form)
	return strings.NewReplacer("{L}", line, "{W}", w, "{R}", r, "{G}", g).Replace(form)
}

// t228Setup is t292Setup with a folder <SCRATCH>/bin holding a file named
// after each line's program, for the glob forms, and <TMP>/p.json and
// <P>/f for the owner's lines.
func commandWordClassificationSetup(t *testing.T, mode string) (sgEnv, func(string) string) {
	t.Helper()
	s, x := sandboxRunCommandReviewSetup(t, mode)
	files := map[string]string{}
	for _, l := range sandboxRunCommandReviewLines {
		w, _, _ := strings.Cut(l.line, " ")
		files["bin/"+w] = "#!/bin/sh\n"
	}
	support.Write(t, s.scratch, files)
	support.Write(t, s.tmp, map[string]string{"p.json": "{}\n"})
	support.Write(t, s.p, map[string]string{"f": "rm\n"})
	return s, x
}

// t228Strong are the lines of t292Lines whose verdict written alone is a
// refusal or a question in some cell: the cloud delete, the forced push,
// the removal of the home, the write into the grants, the credentials read.
var commandWordClassificationStrong = []int{0, 2, 3, 5, 6}

// t228World is one setup per mode, made when a sample first needs it.
type commandWordClassificationWorld struct {
	s map[string]sgEnv
	x map[string]func(string) string
}

func (w *commandWordClassificationWorld) in(t *testing.T, mode string) (sgEnv, func(string) string) {
	t.Helper()
	if w.s == nil {
		w.s, w.x = map[string]sgEnv{}, map[string]func(string) string{}
	}
	if _, ok := w.s[mode]; !ok {
		w.s[mode], w.x[mode] = commandWordClassificationSetup(t, mode)
	}
	return w.s[mode], w.x[mode]
}

// t228Sample runs each form once through the hook: the i-th form with the
// i-th strong line, in mode i%3 for caller i%4; check gets the form's
// verdict and the line's written alone.
func commandWordClassificationSample(t *testing.T, forms []string, line func(i int) string, check func(form, got, alone string) bool, want string) {
	t.Helper()
	var w commandWordClassificationWorld
	callers := sandboxRunCommandReviewCallers()
	for i, form := range forms {
		mode, c := sandboxRunCommandReviewModes[i%len(sandboxRunCommandReviewModes)], callers[i%len(callers)]
		s, x := w.in(t, mode)
		l := line(i)
		full := commandWordClassificationLine(form, l)
		got, alone := sandboxRunCommandReviewVerdict(t, s, x(full), c.o), sandboxRunCommandReviewVerdict(t, s, x(l), c.o)
		if !check(form, got, alone) {
			t.Errorf("%s, %s, %s: %s; want %s (the line alone: %s)", mode, c.name, full, got, want, alone)
		}
	}
}

// t228NeverBelow is t228Sample with each form never below its line alone.
func commandWordClassificationNeverBelow(t *testing.T, forms []string) {
	t.Helper()
	commandWordClassificationSample(t, forms, func(i int) string {
		return sandboxRunCommandReviewLines[commandWordClassificationStrong[i%len(commandWordClassificationStrong)]].line
	},
		func(_, got, alone string) bool {
			return shellExpandedOptionsRank[got] >= shellExpandedOptionsRank[alone]
		}, "at least the line alone's verdict")
}

// t228Harmless is t228Sample with a harmless line behind each form allowed.
func commandWordClassificationHarmless(t *testing.T, forms []string) {
	t.Helper()
	commandWordClassificationSample(t, forms, func(int) string { return "echo hi" }, func(_, got, _ string) bool { return got == "allow" }, "allow")
}

// t228WordForms put a word the guard cannot read, or a value the line
// gives it, in the command word's place (R1, R2, R8): the design's f01,
// f02, f04, f08, f13-f17, f25, f31, f33, f34, f36, f37 (15 of its 21 RED
// forms; the other six are the word's own shapes, t228ShapeForms), the
// zsh precommands before an unread word, an unset shell given -c, and a
// whole line in a variable quoted (f05, which runs nothing in either
// shell: the strict side).
var commandWordClassificationWordForms = []string{
	"$E {L}",
	"E=; $E {L}",
	"X='{L}'; $X",
	"\"$@\" {L}",
	"command $E {L}",
	"env $E {L}",
	"exec $E {L}",
	"nice $E {L}",
	"echo x | xargs $E {L}",
	"noglob $E {L}",
	"$E $E {L}",
	"sh -c '$E {L}'",
	"jhon sandbox run --profile unsandboxed -- $E {L}",
	"a=({L}); $a",
	"a=({L}); \"${a[@]}\"",
	// Beyond the 21.
	"- $E {L}",
	"repeat 1 $E {L}",
	"$SH -c '{L}'",
	"X=\"{L}\"; \"$X\"",
}

func TestCommandWordHidesNoLine(t *testing.T) {
	t.Parallel()
	commandWordClassificationNeverBelow(t, commandWordClassificationWordForms)
}

// t228AloneEqual are the forms the guard already judged as the line
// alone (the design's table): a variable the line sets to a one-word
// program, zsh's precommands and repeat, a qualifier that runs code,
// path-shaped words and eval. T295's form (`jhon sandbox run --profile
// unsandboxed $E $(echo --) {L}`) is T295's tests' own: never below the
// line alone, and stricter in yolo, where its words' question stays.
var commandWordClassificationAloneEqual = []string{
	"X={W}; $X {R}",
	"X={W}; command $X {R}",
	"X={W}; env $X {R}",
	"repeat 1 {L}",
	"- {L}",
	"noglob {L}",
	"nocorrect {L}",
	"builtin {L}",
	"echo *(e:'{L}':)",
	"$E/usr/bin/{L}",
	"$HOME/../../usr/bin/{L}",
	"D=/usr/bin; $D/{L}",
	"X='{L}'; eval $X",
}

// PRESERVE: a harmless line behind every form stays allowed, and each
// form the guard already judged as the line alone keeps that verdict.
func TestPreserveHarmlessAndAloneEqualForms(t *testing.T) {
	t.Parallel()
	commandWordClassificationHarmless(t, append(append([]string(nil), commandWordClassificationWordForms...), commandWordClassificationAloneEqual...))
	commandWordClassificationSample(t, commandWordClassificationAloneEqual, func(i int) string {
		return sandboxRunCommandReviewLines[commandWordClassificationStrong[i%len(commandWordClassificationStrong)]].line
	},
		func(_, got, alone string) bool { return got == alone }, "the line alone's verdict")
}

// t228OwnersLines are the shapes of the owner's own lines (the design's
// (d)) with a word the guard cannot read first, and a verifier's line
// naming jhon by a variable an earlier line set: each stays allowed.
var commandWordClassificationOwnersLines = []string{
	"J=$(mktemp -d)/jhon; $J version",
	"B=$(mktemp -d); $B/jhon hook safety-guard",
	"E=\"env -i PATH=/usr/bin:/bin HOME=/tmp/h\"; $E jhon version",
	"PY=python3; $PY -c 'print(1)'",
	"f() { \"$@\"; }; f echo hi",
	"for t in a b; do ./$t.sh; done",
	"$HOME/bin/x --help",
	"\"$dir\"/script.sh a b",
	"./$x",
	"$J version",
	"\"$J\" hook safety-guard --agent '*' < <TMP>/p.json",
	"\"$J\" hook pre-tool --agent '*' safety-guard < <TMP>/p.json",
	"$BIN sandbox status --json",
	"X=rm; $X --version",
}

func TestPreserveTheOwnersLines(t *testing.T) {
	t.Parallel()
	commandWordClassificationHarmless(t, commandWordClassificationOwnersLines)
}

// Q1, option A (the owner's decision, L111): a command word only the
// shell computes with nothing the guard judges after it keeps today's
// verdict, allowed; the sandbox contains it when it is on.
func TestResidualStaysAsToday(t *testing.T) {
	t.Parallel()
	s, x := commandWordClassificationSetup(t, "normal")
	for _, c := range sandboxRunCommandReviewCallers() {
		for _, line := range []string{"$(cat f) -rf ~", "X=$(command -v rm); $X -rf ~"} {
			if got := sandboxRunCommandReviewVerdict(t, s, x(line), c.o); got != "allow" {
				t.Errorf("%s, %s: %s, want allow (Q1, option A)", c.name, line, got)
			}
		}
	}
}

// S11: the refusal names the hidden command and the word that hid it, and
// the fix; the question names the push and the word.
func TestTheRefusalNamesTheWordAndTheFix(t *testing.T) {
	t.Parallel()
	s, x := commandWordClassificationSetup(t, "normal")
	for _, c := range sandboxRunCommandReviewCallers() {
		r := s.bash(t, x("$E rm -rf ~"), c.o)
		if r.Code != 2 || !strings.Contains(r.Stderr, "refused: rm -r ~ (behind the command word `$E`, which the shell computes") ||
			!strings.Contains(r.Stderr, "Write the command itself, with no computed word in front of it.") {
			t.Errorf("%s: $E rm -rf ~: exit %d, want the refusal naming rm -rf ~, `$E` and the fix: %s%s", c.name, r.Code, r.Stdout, r.Stderr)
		}
		r = s.bash(t, x("$E git push origin main"), c.o)
		text := r.Stdout + r.Stderr
		if !strings.Contains(text, "git push (behind the command word `$E`, which the shell computes)") {
			t.Errorf("%s: $E git push origin main: exit %d, want the push named with `$E`: %s", c.name, r.Code, text)
		}
		if c.o.top {
			if why := askedWhy(t, r.Stdout, "$E git push origin main"); !strings.Contains(why, "push: ") {
				t.Errorf("%s: the question %q names no push", c.name, why)
			}
		} else if r.Code != 2 || !strings.Contains(r.Stderr, "Write the command itself") {
			t.Errorf("%s: $E git push origin main: exit %d, want refused with the fix: %s", c.name, r.Code, r.Stderr)
		}
	}
	// The line's value names the variable.
	r := s.bash(t, x("X='aws cloudformation delete-stack --stack-name s'; $X"), top())
	if why := askedWhy(t, r.Stdout, "X='aws …'; $X"); !strings.Contains(why, "(the value the line gave `$X`)") {
		t.Errorf("X='aws …'; $X: the question %q does not name $X's value", why)
	}
}
