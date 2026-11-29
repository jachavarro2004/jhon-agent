package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// T285 (L47): in Claude Code the note of a work run reaches the model as
// the end of the Bash call's stderr, which Claude Code puts in the tool
// result, a failure's too. The line the wrap hands Claude Code's shell
// (wrappedLine), with the folder it ends in followed or not, ends with
// whatever `jhon sandbox run` printed on stderr, its note last, and exits
// with its code: here a fake jhon that runs the command, as the sandbox
// would, then prints a note. No sandbox runs.
func TestT285TheWrappedLineEndsWithTheRunsNoteOnAFailure(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("skipped: no bash on PATH")
	}
	dir := t.TempDir()
	jhon := filepath.Join(dir, "jhon")
	const note = "aws ran in the sandbox, not outside it: the note"
	if err := os.WriteFile(jhon, []byte("#!/bin/sh\nwhile [ \"$1\" != \"--\" ]; do shift; done\nshift\n\"$@\"\ncode=$?\necho '"+note+"' >&2\nexit $code\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	command := "echo 'Unable to locate credentials' >&2; exit 253"
	for _, file := range []string{"", filepath.Join(dir, "last-dir")} {
		cmd := exec.Command(bash, "-c", wrappedLine(shellWord(jhon), dir, "", "work", shellWord(bash), command, file))
		cmd.Dir = dir
		var stderr strings.Builder
		cmd.Stderr = &stderr
		err := cmd.Run()
		code := 0
		if e, ok := err.(*exec.ExitError); ok {
			code = e.ExitCode()
		}
		if want := "Unable to locate credentials\n" + note + "\n"; code != 253 || stderr.String() != want {
			t.Errorf("following the folder %v: exit %d (%v), stderr %q; want 253 and %q", file != "", code, err, stderr.String(), want)
		}
	}
}
