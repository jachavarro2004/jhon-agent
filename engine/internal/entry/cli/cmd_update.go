package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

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
// activation and tool batch, a dashboard proven Jhon's from another
// release is restarted (T15.16). A development build (installed by
// `jhon sync` from a source checkout) is never replaced by a release, a
// downgrade: update, --check, --json and the screens install nothing and
// say so in one line, exit 2 for an install, 0 for --check and --json.
//
// Then, unless jhon's own step failed, each optional cli integration that
// is on and released on GitHub (jhon-studio) is updated to its newest
// release that supports the jhon that now runs, verified the same way, or
// with --check only looked for (cmd_update_tools.go, T242); --json lists
// them under "tools". --rollback links each one's previous version again.
// Update and rollback recover activation and tool links together on a
// tool failure. The TUI keeps them provisional until accepted. Incomplete
// recovery or cleanup is reported.
func init() { register("update", runUpdate) }

const updateUsage = "usage: jhon update [--check] [--json] | jhon update --rollback\n"

func runUpdate(argv []string) (int, error) {
	flush := sync.OnceFunc(func() { flushEngramQueue("") })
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
			flush()
			fmt.Fprintf(wordsErr, "jhon update: unknown argument: %s\n%s", a, updateUsage)
			return 2, nil
		}
	}
	if rollback && (check || asJSON) {
		flush()
		fmt.Fprintf(wordsErr, "jhon update: --rollback takes no other option\n%s", updateUsage)
		return 2, nil
	}
	c := update.New()
	if rollback {
		return rollBack(c.Current, flush), nil
	}
	if !update.IsDev(c.Current) && !check && !asJSON && isTerminal(os.Stdin) && isTerminal(os.Stdout) {
		return updateTUI(c, flush)
	}
	flush()
	if update.IsDev(c.Current) {
		return devBuild(c.Current, check, asJSON), nil
	}
	if check {
		// Locate can migrate a legacy install record. A check needs no roots.
		return updatePlain(release.Roots{}, c, true, asJSON), nil
	}
	return updatePlain(release.Locate(), c, false, asJSON), nil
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

// rollBack is `jhon update --rollback`: check the previous release's
// settings compatibility before activation, then link each released tool's
// previous version again (T242). With no older jhon kept, the tools still
// roll back; with nothing to roll back at all, it says so and exits 1.
func rollBack(current string, flush func()) int {
	o := out()
	roots := release.SetupRoots()
	before := readRollbackCurrent(roots)
	selectKept := func() (release.Kept, bool) { return update.Previous(roots, current) }
	k, ok := selectKept()
	if !ok {
		unlock, err := roots.LockExistingRollback()
		if err != nil {
			return o.Die(err.Error())
		}
		defer unlock()
		if !before.unchanged() {
			return o.Die(errRollbackSelectionChanged.Error())
		}
		r, tx := release.Locate().BeginActivation()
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
		// The queue is flushed only once a tool was rolled back: a refusal
		// that changes nothing leaves it as it was.
		if rolled > 0 {
			flush()
		}
		fmt.Fprintf(o.W, "no release older than jhon %s is kept; jhon stays at %s\n", active, active)
		o.W.Write(lines.Bytes())
		if !toolsOK {
			return 1
		}
		return 0
	}
	from := activeTUIVersion(roots, current)
	var preflightLines, preflightErrors bytes.Buffer
	p, unlock, err := prepareRetainedRollback(roots, before, k, selectKept, &release.Out{W: &preflightLines, E: &preflightErrors})
	if err != nil {
		return o.Die(err.Error())
	}
	if p == nil {
		o.W.Write(preflightLines.Bytes())
		o.E.Write(preflightErrors.Bytes())
		return 1
	}
	defer unlock()
	// Preflight already found the source without migrating. Let activation
	// own any install-record write only after its last pre-switch check.
	r, tx := roots.BeginActivation()
	var activationLines, toolLines bytes.Buffer
	buffered := *o
	buffered.W = &activationLines
	if code := p.Reactivate(r, &buffered, p.checkBeforeSwitch); code != 0 {
		_ = tx.Finish(false) // Reactivate already reported its recovery errors.
		o.W.Write(activationLines.Bytes())
		return code
	}
	if err := p.checkSettings(); err != nil {
		return o.Die(errors.Join(err, tx.Finish(false)).Error())
	}
	if _, err := applyToolRollbacks(&toolLines, func(batch toolRecoveryBatch, err error) error {
		if err == nil {
			err = batch.prepare()
		}
		// Announce once a settings edit can no longer refuse the rollback,
		// even if a tool then does and the activation is undone.
		if changed := p.checkSettings(); changed == nil {
			fmt.Fprintf(o.W, "rolling back jhon %s -> %s\n", from, k.Version)
		} else if err == nil {
			err = changed
		}
		return finishToolBatch(o, batch, err, tx)
	}); err != nil {
		o.W.Write(toolLines.Bytes())
		return 1
	}
	flush()
	o.W.Write(activationLines.Bytes())
	fmt.Fprintf(o.W, "rolled back to jhon %s\n", k.Version)
	restartDashboards(o.W)
	o.W.Write(toolLines.Bytes())
	return 0
}

// updateTUI opens the setup TUI's update screens on the real updater.
func updateTUI(c *update.Client, flush func()) (int, error) {
	p, desktop := palette.Current()
	// Finding the available actions needs only Share. Resolve (and track
	// any migration of) the source record when an activation is attempted.
	r := release.SetupRoots()
	u := &tuiUpdater{c: c, r: r, locate: release.Locate, flush: flush}
	sys := newTUISystem(u)
	sys.Updates = queuedTUIUpdater{u}
	install := sys.Install
	sys.Install = func(c setupui.Choices) error {
		u.flushQueue() // Change setup chose an install, not a rollback.
		return install(c)
	}
	if err := setupui.Run(os.Stdin, os.Stdout, sys, setupui.ModeUpdate, setupui.Colors(palette.Semantic(p, desktop))); err != nil {
		return die(err.Error())
	}
	return 0, nil
}

// queuedTUIUpdater also handles an accepted tool-only update; merely opening
// the wizard or refusing a retained rollback must leave the queue alone.
type queuedTUIUpdater struct{ *tuiUpdater }

func (u queuedTUIUpdater) FinishUpdate(accept bool) error {
	if accept && u.then == "update" {
		u.flushQueue()
	}
	return u.tuiUpdater.FinishUpdate(accept)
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
	locate   func() release.Roots
	flush    func()
	pending  *tuiActivation
	undoErr  error // a failed, already-settled undo must not retry as a standalone rollback

	rollbackUnlock func() // retained by the update wizard through core and tool settlement
	// When there is no core update, run the tools alone on intentional
	// exit unless Change setup already ran the selected tool installs.
	then, running string
}

func (u *tuiUpdater) flushQueue() {
	if u.flush != nil {
		u.flush()
	}
}

func (u *tuiUpdater) close() error {
	if u.dir != "" {
		if err := os.RemoveAll(u.dir); err != nil {
			return fmt.Errorf("cannot clean up the update download at %s: %w", u.dir, err)
		}
		u.dir, u.artifact = "", ""
	}
	return nil
}

func (u *tuiUpdater) Latest() (setupui.Release, error) {
	current := activeTUIVersion(u.r, u.c.Current)
	rel := setupui.Release{Current: current, Latest: current, Source: update.Source}
	u.then, u.running, u.undoErr = "", current, nil
	if err := u.close(); err != nil {
		return rel, err
	}
	if k, ok := update.Previous(u.r, current); ok {
		rel.Previous = k.Version
	}
	l, err := u.c.Latest(context.Background())
	if errors.Is(err, update.ErrNoRelease) {
		rel.NoStable = true
		u.then = "update"
		return rel, nil
	}
	if err != nil {
		return rel, err
	}
	rel.Date, rel.Notes = l.Date, l.Notes
	if !update.Newer(current, l.Version) {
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

// The running executable can be older than current. The screens and tools
// use the active release; only an installation without a kept active
// release falls back to the executing binary's version.
func activeTUIVersion(r release.Roots, fallback string) string {
	for _, kept := range release.KeptReleases(r) {
		if kept.Active {
			return kept.Version
		}
	}
	return fallback
}

func (u *tuiUpdater) Update(rel setupui.Release) error {
	if u.pending != nil {
		return errors.New("an update is already awaiting completion")
	}
	if u.fetchErr != nil {
		return fmt.Errorf("%w; nothing was changed", u.fetchErr)
	}
	if u.artifact == "" {
		return errors.New("no verified release to install")
	}
	u.flushQueue()
	r, attempt := u.beginActivation()
	previous := activeTUIVersion(r, rel.Current)
	if release.InstallArtifact(r, attempt.output(), u.artifact) != 0 {
		return attempt.activationError()
	}
	attempt.success = "updated jhon " + previous + " -> " + rel.Latest
	if _, err := applyToolUpdates(&release.Out{W: &attempt.toolLines, E: &attempt.coreErrors}, rel.Latest, false, attempt.prepareTools); err != nil {
		return attempt.abort(err)
	}
	u.pending = attempt
	return nil
}

func (u *tuiUpdater) releaseRollbackLock() {
	if unlock := u.rollbackUnlock; unlock != nil {
		u.rollbackUnlock = nil
		unlock()
	}
}

func (u *tuiUpdater) Rollback(version string) error {
	u.then = ""
	if a := u.takeActivation(); a != nil {
		defer u.releaseRollbackLock()
		// Roll back from the provisional Update screen by undoing that
		// attempt, not by installing another core over its recovery state
		// or choosing a predecessor of the tool links it replaced.
		u.undoErr = a.abort(nil)
		return u.undoErr
	}
	if u.undoErr != nil {
		return u.undoErr
	}
	before := readRollbackCurrent(u.r)
	selectKept := func() (release.Kept, bool) { return update.Find(u.r, version) }
	k, ok := selectKept()
	if !ok {
		return fmt.Errorf("jhon %s is not kept on disk; nothing was changed", version)
	}
	var diagnostics bytes.Buffer
	p, unlock, err := prepareRetainedRollback(u.r, before, k, selectKept, &release.Out{W: &diagnostics, E: &diagnostics})
	if err != nil {
		return err
	}
	if p == nil {
		return errors.New(strings.TrimSpace(diagnostics.String()))
	}
	keepLock := false
	defer func() {
		if !keepLock {
			unlock()
		}
	}()
	r, tx := u.r.BeginActivation()
	attempt := &tuiActivation{tx: tx}
	if p.Reactivate(r, attempt.output(), p.checkBeforeSwitch) != 0 {
		return attempt.activationError()
	}
	attempt.checkRollback = p.checkSettings
	if err := attempt.checkRollback(); err != nil {
		return attempt.abort(err)
	}
	attempt.success = "rolled back to jhon " + k.Version
	if _, err := applyToolRollbacks(&attempt.toolLines, attempt.prepareTools); err != nil {
		return attempt.abort(err)
	}
	if err := attempt.checkRollback(); err != nil {
		return attempt.abort(err)
	}
	u.rollbackUnlock, keepLock = unlock, true
	u.pending = attempt
	return nil
}
