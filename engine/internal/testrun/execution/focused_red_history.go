package execution

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// A pending RED is not the last execution record. Keep it outside the
// working tree so it neither changes the tested tree nor becomes input to
// suite/DB guards. Another worktree or slice must not inherit it.
func focusedRedFile(root, change, base string) (string, error) {
	dir, err := CommonChangeDir(root, change)
	if err != nil {
		return "", err
	}
	key := sha256.Sum256([]byte(root + "\x00" + base))
	return filepath.Join(dir, fmt.Sprintf("focused-red-%x.json", key[:16])), nil
}

func SaveFocusedRed(root, change, base string, run PastRun) error {
	file, err := focusedRedFile(root, change, base)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	// Keep the latest proof for this slice. Neither a focused pass nor an
	// administrative failure ever enters this file.
	return WriteRecord(file, &Record{History: []PastRun{run}})
}

func PendingFocusedRed(root, change, base string) []PastRun {
	if base == "" {
		return nil
	}
	file, err := focusedRedFile(root, change, base)
	if err != nil {
		return nil
	}
	pending := historyAt(file)
	if len(pending) != 1 {
		return nil
	}
	r := pending[0]
	if r.Passed || r.Timestamp == "" || r.WorkingTree == "" || len(r.Tests) == 0 {
		return nil
	}
	for _, t := range r.Tests {
		if t.Project == "" || len(t.Failed) == 0 {
			return nil
		}
	}
	history := historyAt(RecordFile(root, change))
	if len(history) >= HistoryLimit && history[0].Timestamp >= r.Timestamp {
		return nil
	}
	if slices.ContainsFunc(history, func(p PastRun) bool { return p.Timestamp == r.Timestamp && p.WorkingTree == r.WorkingTree }) {
		return nil
	}
	return pending
}

// Import the RED only in a later ordinary closing run which actually ran
// the relevant projects. Its own executions, candidate and DB evidence are
// exclusively the closing run's, never the focused run's.
func IncludeFocusedRed(r *Record, pending []PastRun) {
	if len(pending) == 0 || !r.Complete || r.Dirty || r.Timestamp <= pending[0].Timestamp {
		return
	}
	for _, t := range pending[0].Tests {
		if !slices.ContainsFunc(r.Executions, func(e Execution) bool {
			return e.Project == t.Project && e.Kind == "" && !e.Reused && e.Status == Pass
		}) {
			return
		}
	}
	h := withRunsBefore(pending, r.History)
	r.History = h[max(0, len(h)-HistoryLimit):]
}
