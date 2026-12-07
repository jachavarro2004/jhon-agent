package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// T128f (L1352 F1, F2, D3): off Linux the default reads as off and doctor
// warns that the model's commands run unsandboxed; an explicit on keeps
// refusing every command, which doctor counts as a problem.
func TestDoctorOffLinuxWarnsOrFailsByTheMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	was := sandboxHost
	t.Cleanup(func() { sandboxHost = was })
	sandboxHost = func() sandbox.Host { return sandbox.Host{OS: "darwin", ReadFile: os.ReadFile, Stat: os.Stat} }
	const cannot = "it cannot run here: the sandbox does not run on this system (darwin); fix: none on this system: it needs Linux and bubblewrap"
	for _, c := range []struct {
		file, mode, source, row string
		failed                  int
	}{
		{"", "off", "default", "  warn  sandbox off; " + cannot + "; the model's commands run unsandboxed\n", 0},
		{"[sandbox]\nmode = \"off\"\n", "off", "settings", "  warn  sandbox off; " + cannot + "; the model's commands run unsandboxed\n", 0},
		{"[sandbox]\nmode = \"on\"\n", "on", "settings", "  FAIL  sandbox on; " + cannot + "; until then every command of the model is refused\n", 1},
	} {
		file := filepath.Join(home, "settings.toml")
		must(t, os.WriteFile(file, []byte(c.file), 0o644))
		t.Setenv("JHON_SETTINGS", file)
		if s := sandboxNow(""); s.Mode != c.mode || s.ModeSource != c.source || s.CanRun {
			t.Errorf("%q: status %+v; want %s (%s), unable to run", c.file, s, c.mode, c.source)
		}
		var out bytes.Buffer
		o := &release.Out{W: &out}
		doctor{o: o}.sandbox()
		if want := "\nsandbox\n" + c.row; out.String() != want || o.Failed != c.failed {
			t.Errorf("%q: doctor printed %q (%d failed); want %q", c.file, out.String(), o.Failed, want)
		}
	}
}

// `jhon sandbox --help` names every variable the sandbox unsets and every
// variable whose file it hides (T287): the lists are the sandbox's, so the
// help cannot go stale when one grows.
func TestSandboxHelpNamesEveryCredentialVariable(t *testing.T) {
	code, b := capture(t, []string{"sandbox", "--help"})
	if code != 0 {
		t.Fatalf("jhon sandbox --help = %d", code)
	}
	text := strings.Join(strings.Fields(string(b)), " ")
	for _, v := range append(append([]string(nil), sandbox.CredentialVariables...), sandbox.CredentialFileVariables...) {
		if !strings.Contains(text, v) {
			t.Errorf("the sandbox help does not name %s", v)
		}
	}
	for _, want := range []string{"are unset", "hidden"} {
		if !strings.Contains(text, want) {
			t.Errorf("the sandbox help does not say %q", want)
		}
	}
}

// T285 (L47): the owner's aws exited 253 on "Unable to locate credentials"
// in the sandbox and its run ended with no note, as the deploy note
// (runNote) was given only to an exit up to 128. An exit above 128+64 is
// the program's own, as for the git/gh note: it keeps the note. 129 to 192
// is how bubblewrap reports a signal's end, which gets none. No sandbox
// runs here: the supervised run of a plain sh.
func TestTheDeployNoteFollowsTheProgramsOwnExit(t *testing.T) {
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
