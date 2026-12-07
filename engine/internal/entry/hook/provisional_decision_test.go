package hook

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

const fixtureAllow = `{"hookSpecificOutput":{"permissionDecision":"allow"}}`

func TestProvisionalDecisionAccounting(t *testing.T) {
	testDecisionAnswer(t, "safety-guard", true, false, false, true,
		fixtureAllow, "", 0, fixtureAllow, "", 0, "allow", "provisional")
}

func TestProvisionalDecisionCompatibility(t *testing.T) {
	for _, tt := range []struct {
		name, hook                     string
		armed, selfDisarm, stall, save bool
		out, err                       string
		code                           int
		decision                       string
	}{
		{"no-watch", "safety-guard", false, false, false, true, fixtureAllow, "", 0, "allow"},
		{"self-disarmed", "agent-hooks", true, true, false, true, "{}", "", 0, "allow"},
		{"non-gating", "format-edit", true, false, false, true, "{}", "", 0, "allow"},
		{"opted-out", "safety-guard", true, false, false, false, fixtureAllow, "", 0, ""},
		{"deny", "safety-guard", true, false, false, true, "", "fixture refusal\n", 2, "deny"},
		{"ask", "safety-guard", true, false, false, true, `{"permissionDecision":"ask"}`, "", 0, "ask"},
		{"context", "safety-guard", true, false, false, true, `{"additionalContext":"fixture note"}`, "", 0, "context"},
		{"stalled-deny", "safety-guard", true, false, true, true, fixtureAllow, "", 0, "deny"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, stderr, code := tt.out, tt.err, tt.code
			if tt.stall {
				out, stderr, code = "", StallRefusal("jhon hook safety-guard", []string{"fixture read"})+"\n", 2
			}
			testDecisionAnswer(t, tt.hook, tt.armed, tt.selfDisarm, tt.stall, tt.save,
				tt.out, tt.err, tt.code, out, stderr, code, tt.decision, "")
		})
	}
	for _, tt := range []struct {
		name    string
		records []recordedDecision
		ok      bool
	}{
		{"none", nil, true},
		{"single-deny", []recordedDecision{{"deny", ""}}, true},
		{"single-provisional-allow", []recordedDecision{{"allow", "provisional"}}, true},
		{"unmarked-allow", []recordedDecision{{"allow", ""}}, false},
		{"definitive-allow", []recordedDecision{{"allow", "definitive"}}, false},
		{"extra-record", []recordedDecision{{"allow", "provisional"}, {"deny", ""}}, false},
		{"ask-not-a-refusal", []recordedDecision{{"ask", ""}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := refusalRecordsOK(tt.records); got != tt.ok {
				t.Fatalf("refusal records %+v: accepted %v, want %v", tt.records, got, tt.ok)
			}
		})
	}
}

func testDecisionAnswer(t *testing.T, name string, armed, selfDisarm, stall, save bool,
	handlerOut, handlerErr string, handlerCode int, wantOut, wantErr string, wantCode int, decision, status string) {
	t.Helper()
	oldWatch, oldStalls := current, gitStalls
	oldJudge, _ := judging.Load().(string)
	judgeNow("") // The synthetic handler does not select a named guard.
	t.Cleanup(func() {
		current, gitStalls = oldWatch, oldStalls
		judgeNow(oldJudge)
	})
	current = nil
	gitStalls = func() []string { return nil }
	if armed {
		// No expiry callback is registered: this only supplies an armed snapshot.
		timer := time.NewTimer(time.Hour)
		t.Cleanup(func() { timer.Stop() })
		current = &watchdog{timer: timer}
	}
	if stall {
		gitStalls = func() []string { return []string{"fixture read"} }
	}
	rec := &recording{}
	var recorder Recorder
	if save {
		recorder = rec
	}
	var out, errw bytes.Buffer
	code := Answer(name, nil, func(_ []string, x IO) int {
		if selfDisarm {
			Disarm()
		}
		io.WriteString(x.Out, handlerOut)
		io.WriteString(x.Err, handlerErr)
		return handlerCode
	}, IO{strings.NewReader(`{"session_id":"fixture"}`), &out, &errw}, recorder)
	if code != wantCode || out.String() != wantOut || errw.String() != wantErr {
		t.Errorf("answer (%d, %q, %q), want (%d, %q, %q)", code, out.String(), errw.String(), wantCode, wantOut, wantErr)
	}
	if !save {
		if rec.calls != 0 {
			t.Errorf("opted-out Answer recorded %d events", rec.calls)
		}
		return
	}
	a := rec.attrs
	severity := "INFO"
	if decision == "deny" {
		severity = "WARN"
	}
	if rec.calls != 1 || rec.name != "jhon.hook" || rec.severity != severity ||
		a["jhon.hook.name"] != name || a["jhon.decision"] != decision || a["process.exit.code"] != wantCode ||
		a["session.id"] != "fixture" {
		t.Errorf("record: %+v", rec)
	}
	if value, set := a["jhon.decision.status"]; status == "" && set || status != "" && value != status {
		t.Errorf("decision status %v (present %v), want %q", value, set, status)
	}
	if ms, ok := a["jhon.duration_ms"].(int64); !ok || ms < 0 {
		t.Errorf("record duration: %v", a["jhon.duration_ms"])
	}
	if stall && (a["jhon.hook.stalled"] != true || a["jhon.reason"] != clip(strings.TrimSpace(wantErr), 300)) {
		t.Errorf("stalled denial: %v", a)
	}
}
