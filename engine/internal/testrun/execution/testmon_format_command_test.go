package execution

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Planning and checkout happen at different times. Only the executable
// matching the private snapshot may be launched, even when both formats
// are recognized individually.
func TestCheckoutVerifiesPlannedTestmonAgainstSnapshot(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "history.db")
	readFixtureSQL(t, data, readFixture17)
	before, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	v15 := underTestmon("uv run --extra dev pytest", dir, data, "--testmon", false)
	if p, err := CheckOutIn(data, dir, v15); err == nil {
		p.Finish(nil, nil)
		t.Fatal("planned format 15 accepted on format 17 snapshot")
	}
	v17, _, err := MatchTestmon(v15, data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := CheckOutIn(data, dir, v17)
	if err != nil {
		t.Fatal(err)
	}
	p.Finish(nil, nil)
	after, err := os.ReadFile(data)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("checkout changed the original: %v", err)
	}
}
