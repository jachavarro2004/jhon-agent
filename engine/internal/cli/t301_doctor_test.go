package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/render"
)

// T301, backported to 0.4.x (T305): doctor warns, never fails, when the
// installed Claude Code is older than the first that honours a hook's
// onFailure "block", with the fix; from that version on it says nothing of
// it. The fix is the update itself (T305, B2 of L178): `jhon setup`
// installs Claude Code only where it is absent. (Main's row for
// 2.1.295-rc.1 is not ported: 0.4.x's doctor reads only the x.y.z of
// `claude --version`.)
func TestDoctorWarnsOfAClaudeCodeThatIgnoresOnFailure(t *testing.T) {
	warn := "is older than 2.1.295, the first Claude Code that honours a hook's onFailure \"block\": there a guard hook that times out, fails, is killed or cannot start lets its call through, and only Jhon's own 9s deadline refuses a hook that hangs — update Claude Code to 2.1.295 or later (installed with npm: `npm install -g @anthropic-ai/claude-code@" + render.ClaudeCodeVersion + "`)"
	for version, warns := range map[string]bool{"2.1.273": true, "2.0.999": true, "1.9.400": true, "2.1.295": false, "2.1.310": false, render.ClaudeCodeVersion: false, "3.0.0": false} {
		saved := probeVersion
		probeVersion = func(command string) (string, bool) {
			if command == "claude" {
				return version + " (Claude Code)\n", true
			}
			return "", false
		}
		var b strings.Builder
		o := &release.Out{W: &b, E: &b}
		doctor{o: o}.versions()
		probeVersion = saved
		got := b.String()
		if want := "  warn  claude " + version + " " + warn + "\n"; strings.Contains(got, want) != warns {
			t.Errorf("claude %s: warns %v; want %v:\n%s", version, !warns, warns, got)
		}
		if !warns && strings.Contains(got, "onFailure") {
			t.Errorf("claude %s: speaks of onFailure:\n%s", version, got)
		}
		if o.Failed != 0 {
			t.Errorf("claude %s failed doctor: %d", version, o.Failed)
		}
	}
}

// A doctor section that reads the working folder and does not answer (a
// FIFO planted where Jhon or git reads) is a problem named with the command
// that lists such files, and doctor goes on to its next section; one that
// answers is printed as it was, with its problems counted.
func TestADoctorSectionThatDoesNotAnswerIsAProblemAndDoctorGoesOn(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	saved := doctorSectionTime
	t.Cleanup(func() { doctorSectionTime = saved })
	doctorSectionTime = 200 * time.Millisecond
	var b strings.Builder
	o := &release.Out{W: &b, E: &b}
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	start := time.Now()
	d := doctor{o: o}
	d.bounded("sandbox", func(d doctor) { d.o.Head("sandbox"); <-never })
	d.bounded("versions", func(d doctor) { d.o.Head("versions"); d.o.Bad("x"); d.o.OK("y") })
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("took %v", took)
	}
	want := "\nsandbox\n  FAIL  the sandbox check did not answer in 200ms: a file Jhon or git reads for this folder may be a FIFO, a socket or a device that a command made; " +
		"list them with `find '" + dir + "' \\( -type p -o -type s -o -type b -o -type c \\) -print` and remove the ones a command made that do not belong there\n" +
		"\nversions\n  FAIL  x\n  ok    y\n"
	if got := b.String(); got != want || o.Failed != 2 {
		t.Errorf("doctor printed %q (%d failed);\nwant %q (2)", got, o.Failed, want)
	}
}
