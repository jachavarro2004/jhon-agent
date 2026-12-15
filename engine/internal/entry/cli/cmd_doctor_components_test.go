package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/version"
)

// T234 S4 (contracts/components.md): doctor's components section says the
// installed profile, each component's version and a version difference as
// a warning with its fix; nothing in it is a failure, so doctor's exit code
// is what the other sections make it.

// componentsDoctor runs the components section over a release tree whose
// binary speaks binary (vocabulary shell_contract) and whose jhon-shell
// speaks shell, with settings holding settingsText (none: no file) and no
// runtime on PATH or under HOME: the section, and doctor's failures.
func componentsDoctor(t *testing.T, binary, shell, settingsText string) (string, int) {
	t.Helper()
	root := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(root, "prose", "contracts"), 0o755))
	must(t, os.MkdirAll(filepath.Join(root, "shell"), 0o755))
	must(t, os.WriteFile(filepath.Join(root, "prose", "contracts", "vocabulary.yaml"), []byte("shell_contract: ["+binary+"]\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(root, "shell", "package.json"), []byte(`{"name":"jhon-shell","version":"0.2.0","jhon":{"contract":"`+shell+`"}}`), 0o644))
	t.Setenv("JHON_ROOT", root)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	file := filepath.Join(t.TempDir(), "settings.toml")
	if settingsText != "" {
		must(t, os.WriteFile(file, []byte(settingsText), 0o644))
	}
	t.Setenv("JHON_SETTINGS", file)
	var b strings.Builder
	o := &release.Out{W: &b, E: &b}
	doctor{o: o, r: release.Roots{Runtime: root}}.components()
	return b.String(), o.Failed
}

// integrationRows are the components section's row of each integration
// with context7 on and Microsoft 365 and jhon-studio off.
func integrationRows(t *testing.T, studio string) string {
	t.Helper()
	pin := func(name string) string {
		m, ok := integrations.Get(name)
		if !ok || m.Doctor.Version == "" {
			t.Fatalf("no declared version for %s", name)
		}
		return m.Doctor.Version
	}
	return "  Engram: required, jhon.integration/v1, pins " + pin("engram") + " (the versions section compares the installed one)\n" +
		"  CodeGraph: required, jhon.integration/v1, pins " + pin("codegraph") + " (the versions section compares the installed one)\n" +
		"  Context7: on, jhon.integration/v1, no declared version\n" +
		"  Microsoft 365: off, jhon.integration/v1, no declared version\n" +
		"  jhon-studio: " + studio + ", jhon.integration/v1, tested with " + pin("studio") + ", never a pin\n"
}

func TestDoctorShowsTheComponentsOfEachProfile(t *testing.T) {
	const both = "schema = 1\n\n[runtimes]\nclaude_code = true\npi = true\n"
	core := "  ok    core: jhon " + version.Version + ", settings schema 1\n"
	shellOK := "  ok    pi (jhon-shell) 0.2.0 speaks jhon.shell/v1, as this jhon does\n"
	dashboard := "  dashboard: no declared version; it ships in the release, and jhon dashboard serves it\n"
	for _, c := range []struct {
		name, settings, want string
	}{
		{"both runtimes", both,
			"\ncomponents\n  profile: Claude Code and pi with jhon-shell; optional tools on: Context7; off: Microsoft 365, jhon-studio\n" +
				core + shellOK + dashboard + integrationRows(t, "off")},
		{"Claude Code only", "schema = 1\n\n[runtimes]\nclaude_code = true\npi = false\n",
			"\ncomponents\n  profile: Claude Code only; optional tools on: Context7; off: Microsoft 365, jhon-studio\n" + core +
				"  pi (jhon-shell) 0.2.0 is not loaded: pi is off (runtimes.pi = false) — run 'jhon setup' and pick pi to load it\n" +
				dashboard + integrationRows(t, "off")},
		{"pi only, with every optional tool on", "schema = 1\n\n[runtimes]\nclaude_code = false\npi = true\n\n[integrations]\nstudio = true\n\n[claude_code]\nconnectors = true\n",
			"\ncomponents\n  profile: pi with jhon-shell only; optional tools on: Context7, Microsoft 365, jhon-studio; off: none\n" + core + shellOK + dashboard +
				strings.Replace(integrationRows(t, "on"), "Microsoft 365: off", "Microsoft 365: on", 1)},
		// The settings refuse both runtimes off; neither found, none is on.
		{"no runtime found, every optional tool off", "schema = 1\n\n[integrations]\ncontext7 = false\n",
			"\ncomponents\n  profile: no runtime (neither Claude Code nor pi is on; 'jhon setup' picks one); optional tools on: none; off: Context7, Microsoft 365, jhon-studio\n" + core +
				"  pi (jhon-shell) 0.2.0 is not loaded: pi was not found (no ~/.pi, no pi on PATH) and runtimes.pi is not set — install pi, then run 'jhon setup' and pick it\n" +
				dashboard + strings.Replace(integrationRows(t, "off"), "Context7: on", "Context7: off", 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, failed := componentsDoctor(t, "jhon.shell/v1", "jhon.shell/v1", c.settings)
			if got != c.want || failed != 0 {
				t.Errorf("got (failed %d):\n%s\nwant:\n%s", failed, got, c.want)
			}
		})
	}
}

// S2: a contract version that differs is one warning with the fix, never a
// failure; the shell's own refusal stays (S6) and the row says so.
func TestDoctorWarnsOfAShellContractMismatchWithoutFailing(t *testing.T) {
	got, failed := componentsDoctor(t, "jhon.shell/v1", "jhon.shell/v2", "schema = 1\n\n[runtimes]\npi = true\n")
	want := "  warn  pi (jhon-shell) 0.2.0 speaks jhon.shell/v2, and this jhon speaks jhon.shell/v1: the shell refuses every guarded call until they match — run 'jhon sync'\n"
	if !strings.Contains(got, want) || failed != 0 {
		t.Errorf("a shell contract mismatch, got (failed %d):\n%s\nwant the row %q", failed, got, want)
	}
}

// A vocabulary.yaml this jhon cannot read is its own problem, not the
// shell's: one warning naming the file, the error and the fix, never a
// failure.
func TestDoctorWarnsWhenItCannotReadItsOwnShellContract(t *testing.T) {
	got, failed := componentsDoctor(t, "jhon.shell/v1, jhon.shell/v2", "jhon.shell/v1", "schema = 1\n\n[runtimes]\npi = true\n")
	want := "  warn  this jhon cannot read its own shell contract from contracts/vocabulary.yaml (contracts/vocabulary.yaml: shell_contract must declare 1 values, found 2), so pi (jhon-shell) 0.2.0's contract, jhon.shell/v1, cannot be checked — run 'jhon sync'\n"
	if !strings.Contains(got, want) || failed != 0 {
		t.Errorf("an unreadable shell contract, got (failed %d):\n%s\nwant the row %q", failed, got, want)
	}
}

// R4: pi absent (no setting, not found) is a note with the fix, never a
// warning or a failure.
func TestDoctorNotesAnAbsentPiWithTheFix(t *testing.T) {
	got, failed := componentsDoctor(t, "jhon.shell/v1", "jhon.shell/v1", "")
	want := "  pi (jhon-shell) 0.2.0 is not loaded: pi was not found (no ~/.pi, no pi on PATH) and runtimes.pi is not set — install pi, then run 'jhon setup' and pick it\n"
	if !strings.Contains(got, want) || strings.Contains(got, "warn") || failed != 0 {
		t.Errorf("pi absent, got (failed %d):\n%s\nwant the row %q", failed, got, want)
	}
}

// T233 S29: with pi on and no shell/package.json in the release (a core
// installed alone), the row's fix fits the install: jhon setup, whose
// install step fetches the release's shell, on an install with no source
// checkout; jhon sync from a checkout. Never a failure.
func TestDoctorNamesTheFixThatFitsTheInstallWhenTheReleaseHasNoShell(t *testing.T) {
	for _, c := range []struct {
		name     string
		checkout bool
		fix      string
	}{
		{"an install with no source checkout", false, "run 'jhon setup'"},
		{"a source checkout", true, "run 'jhon sync'"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, source := t.TempDir(), t.TempDir()
			if c.checkout {
				marker := filepath.Join(source, release.SourceMarker)
				must(t, os.MkdirAll(filepath.Dir(marker), 0o755))
				must(t, os.WriteFile(marker, []byte("package main\n"), 0o644))
			}
			t.Setenv("HOME", t.TempDir())
			t.Setenv("PATH", t.TempDir())
			file := filepath.Join(t.TempDir(), "settings.toml")
			must(t, os.WriteFile(file, []byte("schema = 1\n\n[runtimes]\npi = true\n"), 0o644))
			t.Setenv("JHON_SETTINGS", file)
			var b strings.Builder
			o := &release.Out{W: &b, E: &b}
			doctor{o: o, r: release.Roots{Runtime: root, Source: source}}.shellComponent()
			pkg := filepath.Join(root, "shell", "package.json")
			want := "  warn  pi (jhon-shell): " + pkg + " cannot be read (open " + pkg + ": no such file or directory), so pi has no jhon-shell to load — " + c.fix + "\n"
			if b.String() != want || o.Failed != 0 {
				t.Errorf("got (failed %d):\n%s\nwant:\n%s", o.Failed, b.String(), want)
			}
		})
	}
}

// T231 S6: a package.json that cannot be read is the row of pi (jhon-shell)
// too: one warning naming the file and the fix, never a failure. A file
// that is there but not valid JSON keeps jhon sync, also on an install
// with no source checkout: jhon setup fetches only a missing one (T233
// S25, S29).
func TestDoctorWarnsWhenTheShellPackageCannotBeRead(t *testing.T) {
	got, failed := componentsDoctor(t, "jhon.shell/v1", `bad"}`, "schema = 1\n\n[runtimes]\npi = true\n")
	want := regexp.MustCompile(`(?m)^  warn  pi \(jhon-shell\): \S+package\.json cannot be read \(.+\), so pi has no jhon-shell to load — run 'jhon sync'$`)
	if !want.MatchString(got) || failed != 0 {
		t.Errorf("an unreadable package.json, got (failed %d):\n%s\nwant a row matching %s", failed, got, want)
	}
}
