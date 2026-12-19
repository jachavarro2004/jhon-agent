package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
)

// tuiActivation owns one provisional release and its tool receipts. The
// wizard drains its commands before settling; failed attempts settle before
// returning to the Retry screen.
type tuiActivation struct {
	tx         *release.ActivationTransaction
	tools      toolRecoveryBatch
	coreErrors bytes.Buffer
	toolLines  bytes.Buffer
	success    string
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
	a := u.takeActivation()
	toolOnly := u.then == "update"
	u.then = ""
	cleanup := u.close()
	if a != nil {
		if !accept || cleanup != nil {
			return a.abort(cleanup)
		}
		if err := a.commit(); err != nil {
			return err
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
