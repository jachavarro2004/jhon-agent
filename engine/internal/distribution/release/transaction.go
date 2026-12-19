package release

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
)

type recoveryReporter func(string, error)

// ActivationTransaction retains one InstallArtifact or Reactivate attempt in
// this process. The caller must serialize activation and settlement with its
// other managed writes; this is not a lock or a crash recovery journal.
type ActivationTransaction struct {
	started, finished bool
	preserveRelease   bool
	undo              func(recoveryReporter)
	closeCurrent      func(recoveryReporter)
	settlePair        func(bool, recoveryReporter)
	locate, dirs      *projectionBackup
	err               error
}

// BeginActivation returns roots that retain activation recovery state. Call
// Finish on every exit, including when a failure precedes activation. If the
// roots already belong to a transaction, it is returned unchanged. Sync is
// not part of this transaction.
func (r Roots) BeginActivation() (Roots, *ActivationTransaction) {
	if r.transaction == nil {
		r.transaction = &ActivationTransaction{locate: r.locateMigration}
	}
	return r, r.transaction
}

func (r Roots) beginTrackedAttempt(o *Out) bool {
	t := r.transaction
	if t == nil {
		return true
	}
	if t.started || t.finished {
		o.Die("activation transaction already used")
		return false
	}
	t.started = true
	return true
}

// Finish(true) keeps a successful activation and discards its backups.
// Finish(false) restores the exact prior state, without running an older
// installer. The first call settles the transaction; later calls return the
// same result. Incomplete recovery or cleanup is returned to the caller.
// An activation that fails itself still recovers and reports through Out
// immediately; Finish also returns any of those recovery errors.
func (t *ActivationTransaction) Finish(success bool) error {
	if !t.finished {
		t.finished = true
		t.settle(success, t.report)
	}
	return t.err
}

func (t *ActivationTransaction) report(path string, err error) {
	t.err = errors.Join(t.err, fmt.Errorf("activation recovery incomplete: cannot restore %s: %w", path, err))
}

func (t *ActivationTransaction) settle(success bool, report recoveryReporter) {
	if !success && t.undo != nil {
		t.undo(report)
	}
	if t.settlePair != nil && (success || !t.preserveRelease) {
		t.settlePair(success, report)
	}
	if !success && !t.preserveRelease && t.dirs != nil {
		t.dirs.restoreWith(report)
	}
	if !success && t.locate != nil {
		t.locate.restoreWith(report)
	}
	if t.closeCurrent != nil {
		t.closeCurrent(report)
	}
	t.undo, t.closeCurrent, t.settlePair, t.locate, t.dirs = nil, nil, nil, nil, nil
}

func (r Roots) endTrackedAttempt(o *Out, code *int) {
	if t := r.transaction; t != nil {
		if *code != 0 {
			t.settle(false, r.recoveryReporter(o))
		}
		return
	}
	r.recoverLocate(o, code)
}

func (r Roots) recoveryReporter(o *Out) recoveryReporter {
	return func(path string, err error) {
		recoveryError(o, path, err)
		if t := r.transaction; t != nil {
			t.report(path, err)
		}
	}
}

// Pin the symlink inode, not the release it names. Keeping the descriptor
// open prevents an unlinked inode number from being reused before settlement.
func pinCurrentLink(path string) (*os.File, error) {
	// As in tool recovery: O_PATH on Linux, O_SYMLINK on Darwin.
	const openLink = 0x200000
	flags := openLink | syscall.O_NONBLOCK
	switch runtime.GOOS {
	case "linux":
		flags |= syscall.O_NOFOLLOW
	case "darwin":
	default:
		return nil, errors.New("cannot pin current for activation recovery on " + runtime.GOOS)
	}
	pin, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return nil, err
	}
	info, err := pin.Stat()
	if err == nil && info.Mode()&os.ModeSymlink == 0 {
		err = errors.New("staged current is not a symbolic link")
	}
	if err != nil {
		pin.Close()
		return nil, err
	}
	return pin, nil
}

// Abort must not unlink or rename over a changed current entry, even if
// another symlink selects the same release with exactly the same text.
func expectCurrent(current string, published *os.File) error {
	if _, err := os.Readlink(current); err != nil {
		return err
	}
	before, err := published.Stat()
	if err != nil {
		return err
	}
	now, err := os.Lstat(current)
	if err != nil {
		return err
	}
	if !os.SameFile(before, now) {
		return errors.New("current changed after activation")
	}
	return nil
}

func expectRelease(path string, before os.FileInfo) error {
	now, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(before, now) {
		return errors.New("release directory changed after placement")
	}
	return nil
}
