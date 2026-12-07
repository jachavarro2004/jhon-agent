package execution

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// T272: a run's real-database reach is an optional, additive field of the
// record. A record carrying it reads as one without it does, but for the
// reach itself; one without it reads as a run whose reach is not on record.
func TestDataReachIsAnOptionalRecordField(t *testing.T) {
	plain := `{"timestamp":"2026-01-01T00:01:00.000Z","complete":true,"scope":"full","working_tree":"t1","after_working_tree":"t1","executions":[{"project":"a","command":"true","status":"pass","exit_code":0}]}`
	with := plain[:len(plain)-1] + `,"data_reach":{"checked":true,"reached":["app/repo.py"]}}`
	a, err := ParseLastRun([]byte(plain))
	if err != nil || a == nil {
		t.Fatalf("a record with no reach: %v %v", a, err)
	}
	b, err := ParseLastRun([]byte(with))
	if err != nil || b == nil {
		t.Fatalf("a record with its reach: %v %v", b, err)
	}
	if a.DataReach != nil {
		t.Errorf("a record with no reach has none on record: %+v", a.DataReach)
	}
	if want := (&DataReach{Checked: true, Reached: []string{"app/repo.py"}}); !reflect.DeepEqual(b.DataReach, want) {
		t.Errorf("the reach read: %+v, want %+v", b.DataReach, want)
	}
	b.DataReach = nil
	if !reflect.DeepEqual(a, b) {
		t.Errorf("the reach changes nothing else read:\n %+v\n %+v", a, b)
	}
	// The record's own reader keeps it, and reuses its passes as before.
	var r Record
	if err := json.Unmarshal([]byte(with), &r); err != nil || r.DataReach == nil || !r.DataReach.Checked {
		t.Errorf("Record keeps the reach: %+v %v", r.DataReach, err)
	}
	root := t.TempDir()
	for name, body := range map[string]string{"plain": plain, "with": with} {
		abs := filepath.Join(root, name+".json")
		if err := os.WriteFile(abs, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if run, err := readRunAt(abs); err != nil || run == nil || !run.Passed {
			t.Errorf("%s: readRunAt %+v %v", name, run, err)
		}
	}
	// No reader of the record refuses a field it does not know.
	out, _ := json.Marshal(r)
	var back map[string]any
	if json.Unmarshal(out, &back) != nil || back["data_reach"] == nil {
		t.Errorf("the reach is written back: %s", out)
	}
}
