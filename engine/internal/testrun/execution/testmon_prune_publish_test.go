package execution

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPreparingCandidateDoesNotPruneSharedHistory(t *testing.T) {
	dir := t.TempDir()
	shared, candidate := filepath.Join(dir, "record.db"), filepath.Join(dir, "private.db")
	const old, current = "aaaaaaaaaaaa", "bbbbbbbbbbbb"
	envRecordOf(t, shared, old, current)
	envRecordOf(t, candidate, old, current)
	remembered(t, shared, "0123456789abcdef", "/old", old, EnvAge+time.Hour)
	if _, ok := mergeEnvironments(shared, candidate, "", current, nil); !ok {
		t.Fatal("candidate preparation failed")
	}
	if _, ok := siblingRows(t, candidate)[old]; ok {
		t.Fatal("fixture did not prune the old environment from the candidate")
	}
	if len(memories(shared)) != 1 {
		t.Fatal("unpublished candidate deleted the shared checkout memory")
	}
	if _, err := os.Lstat(prunedFile(shared)); !os.IsNotExist(err) {
		t.Fatalf("unpublished candidate changed pruning log: %v", err)
	}
}
