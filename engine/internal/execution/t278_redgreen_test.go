package execution

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// T278 (R1 of the adversarial round): a run that ran nothing, no execution
// in a complete record (a run that selected nothing), neither creates nor
// erases a RED before GREEN. It is kept out of the history a later run
// keeps, and when it is the last run, the newest run before it stands in.

// writeRun writes change c's record in root: body's JSON members, then complete.
func writeRun(t *testing.T, root, body string) {
	t.Helper()
	file := filepath.Join(root, RecordPath(root, "c"))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"timestamp": "2026-12-01T00:00:09.000Z", "complete": true, `+body+`}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	passing = `{"timestamp": "2026-12-01T00:00:02.000Z", "passed": true}`
	failing = `{"timestamp": "2026-12-01T00:00:01.000Z", "passed": false}`
)

// (a) A run of nothing, then a change whose first run passes: no RED was
// ever seen, so the later run's history holds no failing run.
func TestT278ARunOfNothingCreatesNoRed(t *testing.T) {
	root := tempDir(t)
	writeRun(t, root, `"executions": []`)
	h := HistoryOf(root, "c")
	if len(h) != 0 {
		t.Errorf("history of a run of nothing: %+v", h)
	}
	b, _ := json.Marshal(h)
	writeRun(t, root, `"executions": [{"project": "a", "status": "pass"}], "history": `+string(b))
	if RedBeforeGreen(root, "c") {
		t.Error("a first passing run after a run of nothing reads as RED before GREEN")
	}
	// A member's run alike.
	if (RepoRun{Complete: true, Passed: true, Executions: []Execution{{Status: Pass}}, History: nil}).RedBeforeGreen() {
		t.Error("member: green with no history")
	}
}

// (b) A RED, a GREEN, then a run of nothing: the GREEN still stands.
func TestT278ARunOfNothingErasesNoGreen(t *testing.T) {
	root := tempDir(t)
	writeRun(t, root, `"executions": [], "history": [`+failing+`, `+passing+`]`)
	if !RedBeforeGreen(root, "c") {
		t.Error("a run of nothing after RED then GREEN hides the GREEN")
	}
	// And the history it passes on keeps the RED and the GREEN, without itself.
	if h := HistoryOf(root, "c"); len(h) != 2 || h[0].Passed || !h[1].Passed {
		t.Errorf("history: %+v", h)
	}
	// Nothing but a RED before it: no GREEN to keep.
	writeRun(t, root, `"executions": [], "history": [`+passing+`, `+failing+`]`)
	if RedBeforeGreen(root, "c") {
		t.Error("a run of nothing after a RED reads as a GREEN")
	}
	member := RepoRun{Complete: true, Executions: []Execution{}, History: []PastRun{{Passed: false}, {Passed: true}}}
	if !member.RedBeforeGreen() {
		t.Error("member: a run of nothing hides the GREEN")
	}
}

// As before: RED then GREEN reads as RED before GREEN, a GREEN alone or a
// last run that failed does not, and a failing run enters the history.
func TestT278OrdinaryRedGreenReadsAsBefore(t *testing.T) {
	root := tempDir(t)
	writeRun(t, root, `"executions": [{"project": "a", "status": "pass"}], "history": [`+failing+`]`)
	if !RedBeforeGreen(root, "c") {
		t.Error("RED then GREEN")
	}
	writeRun(t, root, `"executions": [{"project": "a", "status": "pass"}], "history": [`+passing+`]`)
	if RedBeforeGreen(root, "c") {
		t.Error("GREEN only")
	}
	writeRun(t, root, `"executions": [{"project": "a", "status": "fail"}], "history": [`+failing+`, `+passing+`]`)
	if RedBeforeGreen(root, "c") {
		t.Error("a last run that failed")
	}
	if h := HistoryOf(root, "c"); len(h) != 3 || h[2].Passed {
		t.Errorf("a failing run enters the history: %+v", h)
	}
	if !(RepoRun{Complete: true, Passed: true, Executions: []Execution{{Status: Pass}}, History: []PastRun{{Passed: false}}}).RedBeforeGreen() {
		t.Error("member: RED then GREEN")
	}
}
