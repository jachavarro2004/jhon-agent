// T234 S4 (prose/contracts/components.md): `jhon doctor` shows a
// components section: the installed profile, each component's version, and
// a component that is not loaded as a note with its fix. Nothing in it is a
// failure, so doctor's exit code is what the other sections make it.
package cli

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestDoctorShowsTheInstalledComponents(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	doctor := func(pi string) (string, int) {
		t.Helper()
		support.Write(t, m.home, map[string]string{".config/jhon/settings.toml": "schema = 1\n\n[runtimes]\nclaude_code = true\npi = " + pi + "\n"})
		r := support.Jhon(t, m.plain, m.env, "doctor")
		before, section, ok := strings.Cut(r.Stdout, "\ncomponents\n")
		if !ok {
			t.Fatalf("doctor has no components section: exit %d\n%s", r.Code, r.Out())
		}
		section, _, _ = strings.Cut(section, "\n\n")
		// The context7 row has no heading of its own: it stays in the
		// versions section, before components.
		if strings.Contains(section, "context7 is ") || !strings.Contains(before, "context7 is ") {
			t.Errorf("the context7 row is not before the components section:\n%s", r.Stdout)
		}
		if strings.Contains(section, "FAIL") {
			t.Errorf("a components row fails doctor:\n%s", section)
		}
		return section + "\n", r.Code
	}
	on, onCode := doctor("true")
	for _, row := range []string{
		"  profile: Claude Code and pi with jhon-shell; optional tools on: Context7; off: Microsoft 365, jhon-studio\n",
		"  ok    pi (jhon-shell) ",
		" speaks jhon.shell/v1, as this jhon does\n",
		"  dashboard: no declared version; it ships in the release, and jhon dashboard serves it\n",
		"  Context7: on, jhon.integration/v1, no declared version\n",
		"  jhon-studio: off, jhon.integration/v1, tested with ",
	} {
		if !strings.Contains(on, row) {
			t.Errorf("pi on, the components section lacks %q:\n%s", row, on)
		}
	}
	off, offCode := doctor("false")
	if want := " is not loaded: pi is off (runtimes.pi = false) — run 'jhon setup' and pick pi to load it\n"; !strings.Contains(off, "\n  pi (jhon-shell) ") || !strings.Contains(off, want) || strings.Contains(off, "warn") {
		t.Errorf("pi off, the components section lacks the note %q or warns:\n%s", want, off)
	}
	if offCode != onCode {
		t.Errorf("pi off changed doctor's exit code: %d, with pi on %d", offCode, onCode)
	}
}
