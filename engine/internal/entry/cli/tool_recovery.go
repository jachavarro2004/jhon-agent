package cli

import (
	"fmt"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
)

// toolRecoveryBatch owns just the receipts for tool command links. Call
// finish once after attempting the batch, before reporting its outcome.
type toolRecoveryBatch []toolRecoveryEntry

type toolRecoveryEntry struct {
	name    string
	receipt *update.ToolRecovery
}

func (b *toolRecoveryBatch) capture(t update.Tool, p update.Place) (*update.ToolRecovery, error) {
	r, err := update.CaptureToolRecovery(t, p)
	if err != nil {
		return nil, err
	}
	// Record before the operation: a publication can move the link and then fail.
	*b = append(*b, toolRecoveryEntry{t.Binary, r})
	return r, nil
}

// prepare does fallible cleanup without discarding the ability to restore.
// Cleanup retains an open pin for each witness it removes, until finish.
func (b toolRecoveryBatch) prepare() error {
	for _, entry := range b {
		if err := entry.receipt.Cleanup(); err != nil {
			return fmt.Errorf("%s: cannot clean up tool recovery: %w", entry.name, err)
		}
	}
	return nil
}

// finish keeps recovery errors separate from the operation error so callers
// can report them all without implying that core activation was undone.
func (b toolRecoveryBatch) finish(restore bool) []error {
	var problems []error
	var cleanupErr error
	if !restore {
		cleanupErr = b.prepare()
	}
	if restore || cleanupErr != nil {
		for i := len(b) - 1; i >= 0; i-- {
			entry := b[i]
			if err := entry.receipt.Restore(); err != nil {
				problems = append(problems, fmt.Errorf("%s: %w", entry.name, err))
			}
		}
	}
	if cleanupErr != nil {
		problems = append(problems, cleanupErr)
	}
	for _, entry := range b {
		if err := entry.receipt.Close(); err != nil {
			problems = append(problems, fmt.Errorf("%s: cannot clean up tool recovery: %w", entry.name, err))
		}
	}
	return problems
}
