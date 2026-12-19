package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/version"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/palette"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/setupui"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// `jhon setup` (T5, S1, S4): the setup wizard (internal/entry/setupui) on the
// terminal: the runtimes, the opt-in integrations, the checks, then it
// writes the settings and installs the runtimes from the active release,
// and each chosen tool from its signed release (installTool, T242).
// Without a terminal it exits 2 and writes nothing.
func init() { register("setup", runSetup) }

const setupUsage = "usage: jhon setup\n"

func runSetup(argv []string) (int, error) {
	if len(argv) > 0 {
		fmt.Fprintf(wordsErr, "jhon setup: unknown argument: %s\n%s", argv[0], setupUsage)
		return 2, nil
	}
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		fmt.Fprintln(wordsErr, setupui.ErrNoTerminal)
		return 2, nil
	}
	p, desktop := palette.Current()
	u := &tuiUpdater{c: update.New(), r: release.SetupRoots()}
	defer u.close()
	sys := newTUISystem(u)
	if err := setupui.Run(os.Stdin, os.Stdout, sys, setupui.ModeSetup, setupui.Colors(palette.Semantic(p, desktop))); err != nil {
		if errors.Is(err, setupui.ErrNoTerminal) {
			fmt.Fprintln(wordsErr, err)
			return 2, nil
		}
		return die(err.Error())
	}
	return 0, nil
}

func newTUISystem(u *tuiUpdater) *setupui.System {
	r := release.SetupRoots()
	var tx *release.ActivationTransaction
	var sys *setupui.System
	sys = setupui.NewSystem(settings.Path(), filepath.Join(project.Home(), ".local", "bin", "jhon"), setupPins(), func(setupui.Choices) error {
		current := r.Share + "/current"
		if !release.Exists(current + "/" + release.Binary) {
			return errors.New("no active release at " + release.Tilde(current) + "\nRun 'jhon sync' or install a release, then retry.")
		}
		var source string
		var err error
		tx, source, err = release.BeginSetupInstall(current)
		if err != nil {
			return err
		}
		// The active release may have changed since opening the wizard or retrying.
		sys.Jhon = r.SetupVersion(version.Version)
		var out bytes.Buffer
		if !release.InstallTo(current, source, &out, &out) {
			return errors.New("the install of the runtimes failed\n" + strings.TrimSpace(out.String()))
		}
		return nil
	})
	sys.Updates = u
	sys.Jhon = r.SetupVersion(version.Version)
	var tools toolRecoveryBatch
	tools.bindSetup(sys)
	finish := sys.FinishTools
	sys.FinishTools = func(restore bool) []error {
		attempted := len(tools) != 0
		problems := finish(restore)
		if (attempted || tx != nil) && !restore && len(problems) == 0 && u.then == "update" {
			// Change setup already applied the chosen tool set. Do not run
			// update's automatic tool pass after committing the wizard.
			u.then = ""
		}
		return problems
	}
	sys.FinishRuntime = func(restore bool) error {
		if tx == nil {
			return nil
		}
		defer func() { tx = nil }()
		return tx.Finish(!restore)
	}
	return sys
}

// bindSetup gives each wizard attempt its own batch; Retry starts fresh.
func (b *toolRecoveryBatch) bindSetup(sys *setupui.System) {
	sys.InstallTool = func(m integrations.Manifest) error { return b.installSetupTool(m, sys.Jhon) }
	sys.PrepareTools = func() error { return b.prepare() }
	sys.FinishTools = func(restore bool) []error {
		problems := b.finish(restore)
		*b = nil
		return problems
	}
}

// installTool runs the setup tool installer as a standalone operation.
func installTool(m integrations.Manifest) error {
	var tools toolRecoveryBatch
	err := tools.installSetupTool(m, version.Version)
	if problems := tools.finish(err != nil); len(problems) != 0 {
		return errors.Join(append([]error{err}, problems...)...)
	}
	return err
}

// installSetupTool installs the signed release supporting the requested Jhon
// version. Its link receipt belongs to the attempt; clones are left alone.
func (b *toolRecoveryBatch) installSetupTool(m integrations.Manifest, jhon string) error {
	t, ok := update.ToolOf(m)
	if !ok {
		return errors.New(m.Doctor.Binary + " is not released where jhon installs from")
	}
	receipt, err := b.capture(t, t.PlaceIn(project.Home()))
	if err != nil {
		return err
	}
	res, err := receipt.InstallTool(context.Background(), toolClient(), jhon)
	if err == nil && res.Status == update.ToolForeign {
		// Asked for this tool alone, a place jhon did not make is a refusal.
		return errors.New(res.Note + "; move it away for jhon to install " + t.Binary + " there; nothing was changed")
	}
	return err
}

// setupPins are the versions setup installs: render's versions table (T50g).
func setupPins() setupui.Pins {
	return setupui.Pins{ClaudeCode: render.ClaudeCodeVersion, Engram: render.EngramVersion, CodeGraph: render.CodeGraphVersion}
}
