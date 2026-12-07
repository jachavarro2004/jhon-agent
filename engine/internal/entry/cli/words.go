package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
)

// wordsOut and wordsErr are the CLI's words on stdout and stderr (T317,
// odd/tasks/phase2-guards.md): a value a project or a sandboxed command
// chose (a change's folder, a path, a branch, a test command) that reaches
// a message holding a control or format character gets it escaped as Go
// writes it (typed.Prose), so it draws nothing over the message. A value
// shown inside a line goes through typed.Shown too, which escapes its line
// ends as well: these writers keep the message's own.
//
// Not through them, as each was before: a --json document (the encoder
// escapes every control itself), the output of a command the owner asked
// Jhon to run (the test command's own output is the owner's program's,
// streamed or held as it wrote it), what a terminal program draws on
// purpose (help's colours through release.Out, setup's screen, the
// palette's CSS) and what a child of Jhon's writes to the file it inherits.
var wordsOut, wordsErr = typed.Words(osFile{&os.Stdout}), typed.Words(osFile{&os.Stderr})

// valueOut is stdout for a bare value a script reads with `$(…)` (T317 B1):
// `jhon settings get <key>`, `jhon version`, `jhon contract`'s shell
// version. It prints the value as stored, as a --json document does: a
// joiner, a tab or a backslash in a path is the path's.
var valueOut io.Writer = osFile{&os.Stdout}

// osFile writes to the file *f holds at the time of the write: a test that
// replaces os.Stdout gets the words too.
type osFile struct{ f **os.File }

func (o osFile) Write(p []byte) (int, error) { return (*o.f).Write(p) }

var _ io.Writer = osFile{}

// shownLines is lines, each one line of a message, joined: a value in a
// line holding a control or format character, a line end too, shows it
// escaped (typed.Shown).
func shownLines(lines []string) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = typed.Shown(l)
	}
	return strings.Join(out, "\n")
}

// shownf is fmt.Sprintf for a message of one line, each string or error
// argument typed.Shown: a value in it holding a control or format
// character, a line end too, shows it escaped.
func shownf(format string, args ...any) string {
	for i, a := range args {
		switch v := a.(type) {
		case string:
			args[i] = typed.Shown(v)
		case error:
			args[i] = typed.Shown(v.Error())
		}
	}
	return fmt.Sprintf(format, args...)
}

// SayError is how the binary says the error a command or a hook returned,
// in the CLI's words: `jhon: <error>` on stderr.
func SayError(err error) {
	fmt.Fprintf(wordsErr, "jhon: %v\n", err)
}
