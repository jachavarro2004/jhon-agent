package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/palette"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/setupui"
)

// `jhon update` (T6, S1, S8): on a terminal, the setup TUI's update screens;
// otherwise plain lines: check the latest release, and install it when it
// is newer, verified (sha256 and the cosign keyless signature) before
// anything changes. Exit 0 up to date, updated, or no stable release
// published yet (only pre-releases, S11: --json status "no-release"), 1
// failed, 2 on a usage error. --check only reports; --json prints one
// object. --rollback
// re-activates the previous release kept on disk. After a successful
// activation and tool batch (outside the TUI), a dashboard proven Jhon's
// from another release is restarted (T15.16). A development build (installed by
// `jhon sync` from a source checkout) is never replaced by a release, a
// downgrade: update, --check, --json and the screens install nothing and
// say so in one line, exit 2 for an install, 0 for --check and --json.
//
// Then, unless jhon's own step failed, each optional cli integration that
// is on and released on GitHub (jhon-studio) is updated to its newest
// release that supports the jhon that now runs, verified the same way, or
// with --check only looked for (cmd_update_tools.go, T242); --json lists
// them under "tools". --rollback links each one's previous version again.
// Plain and JSON updates and --rollback recover activation and tool links
// together on a tool failure. Incomplete recovery or cleanup is reported.
func init() { register("update", runUpdate) }

const updateUsage = "usage: jhon update [--check] [--json] | jhon update --rollback\n"

func runUpdate(argv []string) (int, error) {
	check, asJSON, rollback := false, false, false
	for _, a := range argv {
		switch a {
		case "--check":
			check = true
		case "--json":
			asJSON = true
		case "--rollback":
			rollback = true
		default:
			fmt.Fprintf(wordsErr, "jhon update: unknown argument: %s\n%s", a, updateUsage)
			return 2, nil
		}
	}
	if rollback && (check || asJSON) {
		fmt.Fprintf(wordsErr, "jhon update: --rollback takes no other option\n%s", updateUsage)
		return 2, nil
	}
	c := update.New()
	if rollback {
		return rollBack(release.Locate(), c.Current), nil
	}
	if update.IsDev(c.Current) {
		return devBuild(c.Current, check, asJSON), nil
	}
	if check {
		// Locate can migrate a legacy install record. A check needs no roots.
		return updatePlain(release.Roots{}, c, true, asJSON), nil
	}
	r := release.Locate()
	if !asJSON && isTerminal(os.Stdin) && isTerminal(os.Stdout) {
		return updateTUI(r, c)
	}
	return updatePlain(r, c, false, asJSON), nil
}

func updatePlain(r release.Roots, c *update.Client, check, asJSON bool) int {
	o := out()
	if asJSON {
		// stdout is the one object; the install's lines go to stderr.
		o.W = os.Stderr
	}
	var tx *release.ActivationTransaction
	if !check {
		r, tx = r.BeginActivation()
	}
	var tools []toolReport
	report := func(status, latest string, err error) {
		if !asJSON {
			return
		}
		v := struct {
			Current string       `json:"current"`
			Latest  string       `json:"latest,omitempty"`
			Status  string       `json:"status"`
			Error   string       `json:"error,omitempty"`
			Tools   []toolReport `json:"tools,omitempty"`
		}{c.Current, latest, status, "", tools}
		if err != nil {
			v.Error = err.Error()
		}
		b, _ := json.Marshal(v)
		fmt.Println(string(b))
	}
	failed := func(latest string, err error) int {
		var recoveryErr error
		if tx != nil {
			recoveryErr = tx.Finish(false)
		}
		report("failed", latest, errors.Join(err, recoveryErr))
		if errors.Is(err, update.ErrInstall) {
			// InstallArtifact already reported its recovery errors.
			return o.Die("update failed: the install of " + latest + " stopped (above)")
		}
		if recoveryErr != nil {
			o.Die("update failed: " + err.Error())
			return o.Die(recoveryErr.Error())
		}
		return o.Die("update failed: " + err.Error() + "; nothing was changed")
	}
	// With no incoming activation, keep the core observation separate
	// from the tools' outcome (including in check mode).
	done := func(status, latest string) int {
		var err error
		tools, err = updateTools(o, c.Current, check, tx)
		report(status, latest, nil)
		if err != nil {
			return 1
		}
		return 0
	}
	ctx := context.Background()
	l, err := c.Latest(ctx)
	if errors.Is(err, update.ErrNoRelease) {
		if !asJSON {
			fmt.Fprintf(o.W, "no stable release is published yet; jhon %s is installed\n", c.Current)
		}
		return done("no-release", "")
	}
	if err != nil {
		return failed(l.Version, err)
	}
	if !update.Newer(c.Current, l.Version) {
		if !asJSON {
			fmt.Fprintf(o.W, "jhon %s is up to date (latest release %s)\n", c.Current, l.Version)
		}
		return done("up-to-date", l.Version)
	}
	if !asJSON {
		fmt.Fprintf(o.W, "update available: jhon %s -> %s (released %s)\n", c.Current, l.Version, l.Date)
	}
	if check {
		if !asJSON {
			fmt.Fprintln(o.W, "run 'jhon update' to install it")
		}
		return done("available", l.Version)
	}
	verified := func(signer string) { o.OK("sha256 and signature verified: signed by " + signer) }
	piFromSettings(c)
	var activationLines, toolLines bytes.Buffer
	buffered := *o
	buffered.W = &activationLines
	if _, err := c.Install(ctx, r, &buffered, l, verified); err != nil {
		o.W.Write(activationLines.Bytes())
		return failed(l.Version, err)
	}
	buffered.W = &toolLines
	tools, err = updateTools(&buffered, l.Version, false, tx)
	if err != nil {
		o.W.Write(toolLines.Bytes())
		report("failed", l.Version, err)
		return 1
	}
	o.W.Write(activationLines.Bytes())
	fmt.Fprintf(o.W, "updated jhon %s -> %s\n", c.Current, l.Version)
	restartDashboards(o.W)
	o.W.Write(toolLines.Bytes())
	report("updated", l.Version, nil)
	return 0
}

// piFromSettings sets c.Pi as the settings say, right before every
// updater's fetch (the plain update, --json, the update screens and
// setup's, T233 S39): with pi on the fetch brings the shell beside a core
// that has none, and the pair is installed or nothing is (S31). Settings
// that cannot be read leave pi at its default, settings.RuntimeOn's
// detection (~/.pi or pi on PATH), so the shell is then fetched when pi is
// there.
func piFromSettings(c *update.Client) { c.Pi, _ = settings.RuntimeOn("pi") }

// devBuild is `jhon update` on a development build: no release is read,
// nothing is installed.
func devBuild(current string, check, asJSON bool) int {
	if asJSON {
		b, _ := json.Marshal(struct {
			Current string `json:"current"`
			Status  string `json:"status"`
			Dev     bool   `json:"dev"`
			Update  bool   `json:"update"`
		}{current, "dev", true, false})
		fmt.Println(string(b))
		return 0
	}
	line := "jhon: this is a development build (" + current + ") installed by `jhon sync`; `jhon update` installs only published releases. Run `jhon sync` in the source checkout to update it." + devToolsNote() + "\n"
	if check {
		fmt.Fprint(wordsOut, line)
		return 0
	}
	fmt.Fprint(wordsErr, line)
	return 2
}

// rollBack is `jhon update --rollback`: re-activate the previous release,
// then link each released tool's previous version again (T242). With no
// older jhon kept, the tools still roll back; with nothing to roll back at
// all, it says so and exits 1, as before.
func rollBack(r release.Roots, current string) int {
	o := out()
	r, tx := r.BeginActivation()
	k, ok := update.Previous(r, current)
	if !ok {
		active := current
		for _, k := range release.KeptReleases(r) {
			if k.Active {
				active = k.Version
			}
		}
		var lines bytes.Buffer
		rolled, toolsOK := rollBackTools(&lines, o, nil)
		if err := tx.Finish(rolled > 0 && toolsOK); err != nil {
			o.W.Write(lines.Bytes())
			return o.Die(err.Error())
		}
		if rolled == 0 && toolsOK {
			o.W.Write(lines.Bytes())
			return o.Die("no release older than jhon " + active + " is kept; nothing was changed")
		}
		fmt.Fprintf(o.W, "no release older than jhon %s is kept; jhon stays at %s\n", active, active)
		o.W.Write(lines.Bytes())
		if !toolsOK {
			return 1
		}
		return 0
	}
	from := current
	for _, a := range release.KeptReleases(r) {
		if a.Active {
			from = a.Version
		}
	}
	fmt.Fprintf(o.W, "rolling back jhon %s -> %s\n", from, k.Version)
	var activationLines, toolLines bytes.Buffer
	buffered := *o
	buffered.W = &activationLines
	if code := release.Reactivate(r, &buffered, k); code != 0 {
		_ = tx.Finish(false) // Reactivate already reported its recovery errors.
		o.W.Write(activationLines.Bytes())
		return code
	}
	if _, ok := rollBackTools(&toolLines, o, tx); !ok {
		o.W.Write(toolLines.Bytes())
		return 1
	}
	o.W.Write(activationLines.Bytes())
	fmt.Fprintf(o.W, "rolled back to jhon %s\n", k.Version)
	restartDashboards(o.W)
	o.W.Write(toolLines.Bytes())
	return 0
}

// updateTUI opens the setup TUI's update screens on the real updater.
func updateTUI(r release.Roots, c *update.Client) (int, error) {
	p, desktop := palette.Current()
	u := &tuiUpdater{c: c, r: r}
	defer u.close()
	sys := newTUISystem(u)
	if err := setupui.Run(os.Stdin, os.Stdout, sys, setupui.ModeUpdate, setupui.Colors(palette.Semantic(p, desktop))); err != nil {
		return die(err.Error())
	}
	return u.finishTools(out()), nil
}

// The tools follow jhon once the screens are closed, in plain lines:
// updated after jhon is current or updated, rolled back after a
// roll-back; nothing when the check failed or the owner left.
func (u *tuiUpdater) finishTools(o *release.Out) int {
	switch u.then {
	case "update":
		if _, err := updateTools(o, u.running, false, nil); err != nil {
			return 1
		}
	case "rollback":
		if _, ok := rollBackTools(o.W, o, nil); !ok {
			return 1
		}
	}
	return 0
}

// tuiUpdater is setupui's Updater on internal/distribution/update: Latest also downloads
// and verifies a newer release, so the screen can say it is verified, and
// Update installs that verified download. The install's output is kept for
// the failure screen, never drawn over the TUI.
type tuiUpdater struct {
	c        *update.Client
	r        release.Roots
	dir      string
	artifact string
	fetchErr error
	// then is what the tools do once the screens close (updateTUI):
	// "update" against running, "rollback", or nothing.
	then, running string
}

func (u *tuiUpdater) close() {
	if u.dir != "" {
		os.RemoveAll(u.dir)
		u.dir = ""
	}
}

func (u *tuiUpdater) Latest() (setupui.Release, error) {
	u.close()
	rel := setupui.Release{Current: u.c.Current, Latest: u.c.Current, Source: update.Source}
	if k, ok := update.Previous(u.r, u.c.Current); ok {
		rel.Previous = k.Version
	}
	l, err := u.c.Latest(context.Background())
	u.then, u.running = "", u.c.Current
	if errors.Is(err, update.ErrNoRelease) {
		rel.NoStable = true
		u.then = "update"
		return rel, nil
	}
	if err != nil {
		return rel, err
	}
	rel.Date, rel.Notes = l.Date, l.Notes
	if !update.Newer(u.c.Current, l.Version) {
		u.then = "update"
		return rel, nil
	}
	rel.Latest = l.Version
	if u.dir, err = os.MkdirTemp("", "jhon-update-"); err != nil {
		return rel, err
	}
	piFromSettings(u.c)
	artifact, signer, err := u.c.Fetch(context.Background(), l, u.dir)
	u.artifact, u.fetchErr = artifact, err
	if err == nil {
		rel.Verified, rel.Signature = true, "cosign keyless · "+signer
	}
	return rel, nil
}

func (u *tuiUpdater) Update(rel setupui.Release) error {
	if u.fetchErr != nil {
		return fmt.Errorf("%v; nothing was changed", u.fetchErr)
	}
	if u.artifact == "" {
		return errors.New("no verified release to install")
	}
	var b bytes.Buffer
	if release.InstallArtifact(u.r, &release.Out{W: &b, E: &b}, u.artifact) != 0 {
		return errors.New(strings.TrimSpace(b.String()))
	}
	u.then, u.running = "update", rel.Latest
	restartDashboards(io.Discard)
	return nil
}

func (u *tuiUpdater) Rollback(version string) error {
	k, ok := update.Find(u.r, version)
	if !ok {
		return fmt.Errorf("jhon %s is not kept on disk; nothing was changed", version)
	}
	var b bytes.Buffer
	if release.Reactivate(u.r, &release.Out{W: &b, E: &b}, k) != 0 {
		return errors.New(strings.TrimSpace(b.String()))
	}
	u.then = "rollback"
	restartDashboards(io.Discard)
	return nil
}
