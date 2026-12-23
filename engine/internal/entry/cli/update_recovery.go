package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
)

var errRollbackSelectionChanged = errors.New("the active release changed while preparing rollback; retry")

// Record the link entry, not just its text: an intervening activation and
// recovery can leave the same text in a different current link.
type rollbackCurrent struct {
	path, link string
	info       os.FileInfo
}

func readRollbackCurrent(r release.Roots) rollbackCurrent {
	path := filepath.Join(r.Share, "current")
	info, _ := os.Lstat(path)
	link, _ := os.Readlink(path)
	return rollbackCurrent{path: path, link: link, info: info}
}

func (c rollbackCurrent) unchanged() bool {
	now, err := os.Lstat(c.path)
	if c.info == nil {
		return os.IsNotExist(err)
	}
	link, _ := os.Readlink(c.path)
	return err == nil && os.SameFile(c.info, now) && c.info.ModTime().Equal(now.ModTime()) && c.link == link
}

type retainedRollback struct {
	*release.RollbackPreflight
	checkBeforeSwitch func() error
	checkSettings     func() error
}

// prepareRetainedRollback leaves independent settings resources free to run
// read-only checks concurrently. The exact selection and settings must still
// be valid once this caller has actually acquired the installation lock.
func prepareRetainedRollback(r release.Roots, current rollbackCurrent, k release.Kept, selectKept func() (release.Kept, bool), o *release.Out) (*retainedRollback, func(), error) {
	binary := filepath.Join(k.Dir, release.Binary)
	before, err := os.Stat(binary)
	if err != nil {
		return nil, nil, errRollbackSelectionChanged
	}
	settingsCheck, unlockSettings, err := k.PrepareRollback()
	if err != nil {
		return nil, nil, err
	}
	var unlockInstall func()
	unlock := func() {
		if unlockInstall != nil {
			unlockInstall()
		}
		unlockSettings()
	}
	keep := false
	defer func() {
		if !keep {
			unlock()
		}
	}()
	// If a previous attempt already created the file, avoid running a
	// renderer during another activation. Do not hold it through preflight.
	probe, err := r.LockExistingRollback()
	if err != nil {
		return nil, nil, err
	}
	probe()
	p := release.LocateForRollback().PreflightRollback(o, k, settingsCheck)
	if p == nil {
		return nil, nil, nil // diagnostics are in o, with the usual activation format
	}
	if err := settingsCheck.CheckBeforeActivation(); err != nil {
		return nil, nil, err
	}
	unlockInstall, err = r.LockRollback()
	if err != nil {
		return nil, nil, err
	}
	live, ok := selectKept()
	if !ok || k != live {
		return nil, nil, errRollbackSelectionChanged
	}
	check := func() error {
		if err := settingsCheck.CheckBeforeActivation(); err != nil {
			return err
		}
		if err := p.CheckSource(release.LocateForRollback()); err != nil {
			return err
		}
		now, err := os.Stat(binary)
		if !current.unchanged() || err != nil || !os.SameFile(before, now) || before.Mode() != now.Mode() ||
			before.Size() != now.Size() || !before.ModTime().Equal(now.ModTime()) {
			return errRollbackSelectionChanged
		}
		return settingsCheck.CheckUnchanged()
	}
	if err := check(); err != nil {
		return nil, nil, err
	}
	keep = true
	return &retainedRollback{p, check, settingsCheck.CheckUnchanged}, unlock, nil
}

// tuiActivation owns one provisional release and its tool receipts. The
// wizard drains its commands before settling; failed attempts settle before
// returning to the Retry screen.
type tuiActivation struct {
	tx            *release.ActivationTransaction
	tools         toolRecoveryBatch
	coreErrors    bytes.Buffer
	toolLines     bytes.Buffer
	success       string
	checkRollback func() error
}

func (u *tuiUpdater) beginActivation() (release.Roots, *tuiActivation) {
	u.then = ""
	r := u.r
	if u.locate != nil {
		r = u.locate()
	}
	r, tx := r.BeginActivation()
	return r, &tuiActivation{tx: tx}
}

func (u *tuiUpdater) takeActivation() *tuiActivation {
	a := u.pending
	u.pending = nil
	return a
}

func (a *tuiActivation) output() *release.Out {
	// Keep renderer diagnostics on either stream on a failed activation.
	return &release.Out{W: &a.coreErrors, E: &a.coreErrors}
}

func (a *tuiActivation) activationError() error {
	_ = a.tx.Finish(false) // InstallArtifact and Reactivate already reported recovery errors.
	return errors.New(strings.TrimSpace(a.coreErrors.String()))
}

func (a *tuiActivation) prepareTools(batch toolRecoveryBatch, err error) error {
	a.tools = batch
	if err != nil {
		return err
	}
	return batch.prepare()
}

func (a *tuiActivation) abort(original error) error {
	problems := append([]error{original}, a.tools.finish(true)...)
	return errors.Join(append(problems, a.tx.Finish(false))...)
}

func (a *tuiActivation) commit() error {
	var coreErr error
	if err := a.tx.Finish(true); err != nil {
		// Finish(true) is irreversible, including on a cleanup error. Do
		// not leave an activated core paired with the previous tool links.
		coreErr = fmt.Errorf("the previous core activation was not restored; tool links were kept: %w", err)
	}
	return errors.Join(append([]error{coreErr}, a.tools.finish(false)...)...)
}

// FinishUpdate is called once after the terminal has closed and its commands
// have stopped. Even a failed download cleanup can still abort both sides.
func (u *tuiUpdater) FinishUpdate(accept bool) error {
	defer u.releaseRollbackLock()
	a := u.takeActivation()
	toolOnly := u.then == "update"
	u.then = ""
	cleanup := u.close()
	if a != nil {
		if !accept || cleanup != nil {
			return a.abort(cleanup)
		}
		if a.checkRollback != nil {
			if err := a.checkRollback(); err != nil {
				return a.abort(err)
			}
		}
		if err := a.commit(); err != nil {
			return err
		}
		if a.checkRollback != nil {
			u.flushQueue()
		}
		o := out()
		fmt.Fprintln(o.W, a.success)
		o.W.Write(a.toolLines.Bytes())
		restartDashboards(io.Discard)
		return nil
	}
	if accept && cleanup == nil && toolOnly {
		o := out()
		o.E = io.Discard // updateTUI reports the returned error once.
		_, err := updateTools(o, u.running, false, nil)
		return err
	}
	return cleanup
}
