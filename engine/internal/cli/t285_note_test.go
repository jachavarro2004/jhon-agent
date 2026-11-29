package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/sandbox"
)

// T285 (L47): the owner's aws exited 253 on "Unable to locate credentials"
// in the sandbox and its run ended with no note, as the deploy note
// (runNote) was given only to an exit up to 128. An exit above 128+64 is
// the program's own, as for the git/gh note: it keeps the note. 129 to 192
// is how bubblewrap reports a signal's end, which gets none. No sandbox
// runs here: the supervised run of a plain sh.
func TestT285TheDeployNoteFollowsTheProgramsOwnExit(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("skipped: no sh on PATH")
	}
	dir := t.TempDir()
	const note = "aws ran in the sandbox, not outside it: the note"
	for _, c := range []struct {
		code int
		note bool
	}{{0, true}, {1, true}, {128, true}, {129, false}, {143, false}, {192, false}, {193, true}, {253, true}, {255, true}} {
		out, err := os.Create(filepath.Join(dir, "out-"+strconv.Itoa(c.code)))
		if err != nil {
			t.Fatal(err)
		}
		errs, err := os.Create(filepath.Join(dir, "err-"+strconv.Itoa(c.code)))
		if err != nil {
			t.Fatal(err)
		}
		stdout, stderr := os.Stdout, os.Stderr
		os.Stdout, os.Stderr = out, errs
		code, runErr := sandboxSupervised(shell, []string{"sh", "-c", "echo 'Unable to locate credentials' >&2; exit " + strconv.Itoa(c.code)}, os.Environ(), sandbox.Work, "", note, "", sandbox.RefusalNote, nil, nil)
		os.Stdout, os.Stderr = stdout, stderr
		out.Close()
		errs.Close()
		got, _ := os.ReadFile(errs.Name())
		want := "Unable to locate credentials\n"
		if c.note {
			want += note + "\n"
		}
		if runErr != nil || code != c.code || string(got) != want {
			t.Errorf("exit %d: code %d (%v), stderr %q; want %d and %q", c.code, code, runErr, got, c.code, want)
		}
		if c.note && !strings.HasSuffix(string(got), note+"\n") {
			t.Errorf("exit %d: the note is not the stderr's last line: %q", c.code, got)
		}
	}
}
