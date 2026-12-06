package telemetry

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureLegacy = `{"time":"2026-10-29T10:00:00.000Z","name":"jhon.hook","severity":"INFO","attributes":{"jhon.decision":"allow","jhon.duration_ms":10,"jhon.hook.name":"safety-guard"}}` + "\n"

func TestProvisionalDecisionAccounting(t *testing.T) {
	at := `2026-10-29T10:00:00Z`
	file := decisionFixture(t)
	for _, row := range []struct {
		decision string
		ms       int
	}{
		{"allow", 90}, {"deny", 30}, {"ask", 40}, {"context", 50},
	} {
		a := map[string]any{"jhon.hook.name": "safety-guard", "jhon.decision": row.decision, "jhon.duration_ms": row.ms}
		if row.decision == "allow" {
			a["jhon.decision.status"] = "provisional"
		}
		Record(ev(at, "jhon.hook", a))
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	wantLine := `{"time":"2026-10-29T10:00:00.000Z","name":"jhon.hook","severity":"INFO","attributes":{"jhon.decision":"allow","jhon.decision.status":"provisional","jhon.duration_ms":90,"jhon.hook.name":"safety-guard"}}` + "\n"
	if !strings.HasPrefix(string(before), fixtureLegacy+wantLine) {
		t.Errorf("written records: %s", before)
	}
	s := Last(1)
	want := `{"days":1,"events":5,"skipped":0,"hooks":[{"name":"safety-guard","count":5,"allow":1,"provisional_allow":1,"deny":1,"ask":1,"context":1,"error":0,"p50_ms":40,"p95_ms":90}],"denials":[{"time":"2026-10-29T10:00:00.000Z","hook":"safety-guard","agent":"","tool":"","reason":""}],"commands":[],"tests":{"green":0,"runs":0},"deliveries":{"checks":0,"ready":0},"subagents":[],"compactions":[],"per_day":[{"day":"2026-10-29","events":5,"denies":1}]}`
	if got := s.JSON(); got != want {
		t.Errorf("JSON\n got %s\nwant %s", got, want)
	}
	want = fmt.Sprintf("telemetry  last 1 day(s)  5 event(s)  %s\n  hook      %-16s %5d  allow 1  provisional allow 1  deny 1  ask 1  context 1  error 0  p50 40ms  p95 90ms\n  denied    2026-10-29T10:00:00.000Z  safety-guard     ", Dir(), "safety-guard", 5)
	if got := s.Human(); got != want {
		t.Errorf("text\n got %q\nwant %q", got, want)
	}
	if after, err := os.ReadFile(file); err != nil || string(after) != string(before) {
		t.Errorf("summary rewrote event file: %v: %s", err, after)
	}
}

func TestProvisionalDecisionCompatibility(t *testing.T) {
	file := decisionFixture(t)
	t.Setenv("JHON_TELEMETRY", "off")
	Record(ev("2026-10-29T10:00:00Z", "jhon.hook", map[string]any{"jhon.decision": "allow", "jhon.decision.status": "provisional"}))
	s := Last(1)
	want := `{"days":1,"events":1,"skipped":0,"hooks":[{"name":"safety-guard","count":1,"allow":1,"deny":0,"ask":0,"context":0,"error":0,"p50_ms":10,"p95_ms":10}],"denials":[],"commands":[],"tests":{"green":0,"runs":0},"deliveries":{"checks":0,"ready":0},"subagents":[],"compactions":[],"per_day":[{"day":"2026-10-29","events":1,"denies":0}]}`
	if got := s.JSON(); got != want {
		t.Errorf("legacy JSON\n got %s\nwant %s", got, want)
	}
	want = fmt.Sprintf("telemetry  last 1 day(s)  1 event(s)  %s\n  hook      %-16s %5d  allow 1  deny 0  ask 0  context 0  error 0  p50 10ms  p95 10ms", Dir(), "safety-guard", 1)
	if got := s.Human(); got != want {
		t.Errorf("legacy text\n got %q\nwant %q", got, want)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != fixtureLegacy {
		t.Errorf("legacy file changed with recording off: %v: %s", err, b)
	}
}

func decisionFixture(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JHON_TELEMETRY", "on")
	fixed := ev("2026-10-29T12:00:00Z", "", nil).Time
	old := now
	t.Cleanup(func() { now = old })
	now = func() time.Time { return fixed }
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(Dir(), "2026-10-29.jsonl")
	if err := os.WriteFile(file, []byte(fixtureLegacy), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}
