package hook

import (
	"strings"
	"testing"
)

// T275 (L193 A2): the telemetry record of a gating run says what the
// runtime got. A run whose git read stalled is refused (exit 2, the
// refusal on stderr, nothing on stdout): its record is that deny, with
// exit 2 and the refusal as its reason, never the guards' allow.
func TestT275AGitStallsRecordIsTheRefusalTheRuntimeGot(t *testing.T) {
	var errw syncBuffer
	watchedRun(t, "safety-guard", "", &errw)
	old := gitStalls
	gitStalls = func() []string { return []string{"git status (in /p) did not answer in 5s"} }
	t.Cleanup(func() { gitStalls = old })
	rec := &recording{}
	var out syncBuffer
	code := Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(`{"allow":true}`)); return 0 },
		IO{strings.NewReader(`{"session_id":"s1","tool_name":"Bash"}`), &out, &errw}, rec)
	a := rec.attrs
	if code != 2 || out.String() != "" || rec.calls != 1 || rec.severity != "WARN" || a["jhon.decision"] != "deny" || a["process.exit.code"] != 2 ||
		a["jhon.hook.stalled"] != true || !strings.Contains(a["jhon.reason"].(string), "could not read the repository: git status (in /p) did not answer in 5s") ||
		a["jhon.hook.name"] != "safety-guard" || a["session.id"] != "s1" {
		t.Errorf("Answer %d, stdout %q; recorded %d %s %v; want 2, nothing, one WARN deny with exit 2 and the refusal", code, out.String(), rec.calls, rec.severity, a)
	}
}

// PRESERVE: a run with no stall records the decision it answered, once:
// a note is context with exit 0.
func TestT275AnAnsweredRunRecordsItsOwnDecision(t *testing.T) {
	var errw syncBuffer
	watchedRun(t, "safety-guard", "", &errw)
	rec := &recording{}
	var out syncBuffer
	answer := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"advisory (not a refusal; the call ran): x"}}`
	code := Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(answer)); return 0 }, IO{strings.NewReader("{}"), &out, &errw}, rec)
	if code != 0 || out.String() != answer || rec.calls != 1 || rec.attrs["jhon.decision"] != "context" || rec.attrs["process.exit.code"] != 0 || rec.attrs["jhon.hook.stalled"] != nil {
		t.Errorf("Answer %d, stdout %q; recorded %d %v", code, out.String(), rec.calls, rec.attrs)
	}
}
