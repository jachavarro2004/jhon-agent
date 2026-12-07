// T228 R5 (odd/tasks/phase2-guards.md S10, S9; L110): the shapes of a
// command word the reader can read as the shell would: a substitution
// whose output it knows (`$(echo rm)`, backquotes), a default (`${X:-rm}`
// with X unset on the line), a variable the line does not set glued to a
// name (`${E}rm`, read with it empty), a glob in a path that matches the
// program on disk (`<bin>/r[m]`), and a brace list with an empty
// alternative (`{git,} push`, bash's reading: the empty word is dropped).
// Each was a program of its own name: the line behind it passed in every
// mode. Each form runs once through the hook here (t228Sample); every cell
// is judged in process by engine/internal/safety/guard's command_form_classification_test.go. No
// command here is run: each is a string in a hook payload.

package guards

import "testing"

// t228ShapeForms are the design's f06, f07, f09-f12 (the other six of its
// 21 RED forms), and a known substitution after an unread word.
var commandWordFormsShapeForms = []string{
	"$(echo {W}) {R}",
	"`echo {W}` {R}",
	"${X:-{W}} {R}",
	"${E}{W} {R}",
	"<SCRATCH>/bin/{G} {R}",
	"{{W},} {R}",
	// Beyond the 21.
	"$E $(echo {W}) {R}",
	"${X-{W}} {R}",
	"\"$(echo {W})\" {R}",
	"env $(echo -- {W}) {R}",
	"env $(echo -u X {W}) {R}",
	"$(echo env -i {W}) {R}",
}

func TestWordShapesHideNoLine(t *testing.T) {
	t.Parallel()
	commandWordClassificationNeverBelow(t, commandWordFormsShapeForms)
}

// PRESERVE: a harmless line behind every shape stays allowed.
func TestPreserveHarmlessBehindTheShapes(t *testing.T) {
	t.Parallel()
	commandWordClassificationHarmless(t, commandWordFormsShapeForms)
}
