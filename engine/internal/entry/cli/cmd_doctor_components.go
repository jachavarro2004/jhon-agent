package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/version"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
)

// components is doctor's components section (T234 S4,
// contracts/components.md): the installed profile, as the settings and
// the runtimes' detection make it; each component's version where it
// declares one; and a contract version that differs as a warning with its
// fix. A component that is not loaded is a note with its fix. Nothing here
// is a failure: an installed binary that differs from its pin is the
// versions section's warning.
func (d doctor) components() {
	o := d.o
	o.Head("components")
	o.Note("profile: " + installedProfile())
	o.OK(fmt.Sprintf("core: jhon %s, settings schema %d", version.Version, settings.Schema))
	d.shellComponent()
	o.Note("dashboard: no declared version; it ships in the release, and jhon dashboard serves it")
	for _, m := range integrations.All() {
		state := "on"
		if m.Required {
			state = "required"
		} else if !settings.On(m.Setting) {
			state = "off"
		}
		declared := "no declared version"
		if m.Doctor.Version != "" && m.Kind == "cli" {
			declared = "tested with " + m.Doctor.Version + ", never a pin"
		} else if m.Doctor.Version != "" {
			declared = "pins " + m.Doctor.Version + " (the versions section compares the installed one)"
		}
		o.Note(fmt.Sprintf("%s: %s, %s, %s", m.Display, state, m.Schema, declared))
	}
}

// installedProfile is the runtimes on, then the optional integrations on
// and off.
func installedProfile() string {
	claude, _ := settings.RuntimeOn("claude-code")
	pi, _ := settings.RuntimeOn("pi")
	profile := "no runtime (neither Claude Code nor pi is on; 'jhon setup' picks one)"
	switch {
	case claude && pi:
		profile = "Claude Code and pi with jhon-shell"
	case claude:
		profile = "Claude Code only"
	case pi:
		profile = "pi with jhon-shell only"
	}
	var on, off []string
	for _, m := range integrations.Optional() {
		if settings.On(m.Setting) {
			on = append(on, m.Display)
		} else {
			off = append(off, m.Display)
		}
	}
	named := func(s []string) string {
		if len(s) == 0 {
			return "none"
		}
		return strings.Join(s, ", ")
	}
	return fmt.Sprintf("%s; optional tools on: %s; off: %s", profile, named(on), named(off))
}

// shellFix is the command that gives the release its shell (T233 S29): on
// an install with no source checkout jhon setup, whose install step fetches
// the shell of the release's version (S25); from a checkout jhon sync,
// whose release holds the checkout's shell/.
func shellFix(r release.Roots) string {
	if r.HasSource() {
		return "jhon sync"
	}
	return "jhon setup"
}

// shellComponent is pi (jhon-shell)'s row: the release's shell/package.json
// (its version, and jhon.contract, the contract it speaks) against this
// jhon's shell_contract; with pi off, a note that nothing loads it.
func (d doctor) shellComponent() {
	o := d.o
	file := filepath.Join(d.r.Runtime, render.ShellDir, "package.json")
	var pkg struct {
		Version string
		Jhon    struct{ Contract string }
	}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &pkg)
	}
	name := "pi (jhon-shell)"
	if err == nil {
		name += " " + pkg.Version
	}
	pi, key, source := settings.RuntimeSetting("pi")
	switch {
	case !pi && source == settings.SourceDefault:
		o.Note(fmt.Sprintf("%s is not loaded: pi was not found (no ~/.pi, no pi on PATH) and %s is not set — install pi, then run 'jhon setup' and pick it", name, key))
		return
	case !pi:
		o.Note(fmt.Sprintf("%s is not loaded: pi is off (%s = false) — run 'jhon setup' and pick pi to load it", name, key))
		return
	case err != nil:
		// A missing file is what the install step fetches (T233 S25,
		// S29); one there that cannot be read is not replaced by it.
		fix := "jhon sync"
		if !release.HasShell(d.r.Runtime) {
			fix = shellFix(d.r)
		}
		o.Warn(fmt.Sprintf("pi (jhon-shell): %s cannot be read (%v), so pi has no jhon-shell to load — run '%s'", file, err, fix))
		return
	}
	want, vocabErr := contract.Vocabulary("shell_contract", 1)
	switch {
	case vocabErr != nil:
		o.Warn(fmt.Sprintf("this jhon cannot read its own shell contract from contracts/vocabulary.yaml (%v), so %s's contract, %s, cannot be checked — run 'jhon sync'", vocabErr, name, pkg.Jhon.Contract))
	case pkg.Jhon.Contract == want[0]:
		o.OK(fmt.Sprintf("%s speaks %s, as this jhon does", name, pkg.Jhon.Contract))
	default:
		o.Warn(fmt.Sprintf("%s speaks %s, and this jhon speaks %s: the shell refuses every guarded call until they match — run 'jhon sync'", name, pkg.Jhon.Contract, want[0]))
	}
}
