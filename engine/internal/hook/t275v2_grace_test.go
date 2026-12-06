package hook

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// lockedRecorder is telemetry as the process has it: one lock for the
// held record and the watchdog's own (telemetry.mu), a write that takes
// delay, and what was written before the process would have exited.
type lockedRecorder struct {
	mu      sync.Mutex
	delay   time.Duration
	exited  *atomic.Bool
	lmu     sync.Mutex
	written []recordedDecision // decisions written before the exit
}

type recordedDecision struct{ decision, status string }

func refusalRecordsOK(records []recordedDecision) bool {
	return len(records) == 0 || len(records) == 1 && (records[0].decision == "deny" ||
		records[0].decision == "allow" && records[0].status == "provisional")
}

func (l *lockedRecorder) Record(_, _ string, attrs map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if attrs["jhon.decision"] != "deny" { // the held record is slow; the watchdog's deny is not
		time.Sleep(l.delay)
	}
	if !l.exited.Load() {
		l.lmu.Lock()
		status, _ := attrs["jhon.decision.status"].(string)
		l.written = append(l.written, recordedDecision{attrs["jhon.decision"].(string), status})
		l.lmu.Unlock()
	}
}

func (l *lockedRecorder) decisions() []recordedDecision {
	l.lmu.Lock()
	defer l.lmu.Unlock()
	return append([]recordedDecision(nil), l.written...)
}

// watchedWithRecorder is watchedRun with the watchdog recording its deny
// through rec; exitAt is when the process would have exited.
func watchedWithRecorder(t *testing.T, deadlineMS string, errw *syncBuffer, rec Recorder, exited *atomic.Bool) (codes chan int, exitAt *atomic.Int64) {
	t.Helper()
	t.Setenv(DeadlineEnv, deadlineMS)
	codes, exitAt = make(chan int, 1), &atomic.Int64{}
	old := exitProcess
	exitProcess = func(code int) { exited.Store(true); exitAt.Store(time.Now().UnixNano()); codes <- code }
	current = nil
	judging.Store("")
	t.Cleanup(func() { Disarm(); exitProcess, current = old, nil; judging.Store("") })
	Watch("safety-guard", errw, func() Recorder { return rec })
	return codes, exitAt
}

// A record that takes longer than the grace: the run is refused within
// deadline + grace + the watchdog's record bound, nothing reaches stdout
// before the exit, and the records written before the exit are one or none.
func TestT275V2ARecordLongerThanTheGraceEndsInOneRefusal(t *testing.T) {
	for _, delay := range []time.Duration{400 * time.Millisecond, 2 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			var errw, out syncBuffer
			exited := &atomic.Bool{}
			rec := &lockedRecorder{delay: delay, exited: exited}
			codes, exitAt := watchedWithRecorder(t, "100", &errw, rec, exited)
			start := time.Now()
			done := make(chan int, 1)
			go func() {
				done <- Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(`{"ok":1}`)); return 0 },
					IO{strings.NewReader(`{"session_id":"s1"}`), &out, &errw}, rec)
			}()
			select {
			case code := <-codes:
				took := time.Duration(exitAt.Load() - start.UnixNano())
				if code != 2 || out.String() != "" || !strings.Contains(errw.String(), "did not answer") {
					t.Errorf("exit %d, stdout %q, stderr %q; want 2, nothing, the refusal", code, out.String(), errw.String())
				}
				if took > 100*time.Millisecond+recordGrace+expiryRecordTime+200*time.Millisecond {
					t.Errorf("exited %v after the start", took)
				}
				if d := rec.decisions(); !refusalRecordsOK(d) {
					t.Errorf("records written before the exit: %+v; want only a deny, only a provisional allow, or none: the runtime got the refusal", d)
				}
			case code := <-done:
				t.Errorf("Answer returned %d with stdout %q before any exit", code, out.String())
			case <-time.After(5 * time.Second):
				t.Fatal("no exit within 5 s")
			}
			<-done // the held write ends in the test process; Answer must not write stdout after the refusal
			if out.String() != "" {
				t.Errorf("stdout %q written after the refusal", out.String())
			}
		})
	}
}

// Disarm with no watch, twice, and an agent-hooks run that disarmed
// itself before Answer: no panic (no double close), the answer once, one record.
func TestT275V2DisarmTwiceAndAnswerAfterASelfDisarm(t *testing.T) {
	current = nil
	// Twice on purpose: a second Disarm is as good as the first.
	first, second := Disarm(), Disarm()
	ok, _ := beginRecord()
	if !first || !second || !ok {
		t.Fatal("unarmed Disarm or beginRecord is false")
	}
	var errw syncBuffer
	watchedRun(t, "agent-hooks", "200", &errw)
	rec := &recording{}
	var out syncBuffer
	code := Answer("agent-hooks", nil, func(_ []string, x IO) int { Disarm(); Disarm(); x.Out.Write([]byte(`{}`)); return 0 },
		IO{strings.NewReader(`{"hook_event_name":"Stop"}`), &out, &errw}, rec)
	if code != 0 || out.String() != "{}" || rec.calls != 1 || !Disarm() {
		t.Errorf("Answer %d, stdout %q, %d record(s)", code, out.String(), rec.calls)
	}
	time.Sleep(300 * time.Millisecond)
	if errw.String() != "" {
		t.Errorf("a refusal after a disarmed run: %q", errw.String())
	}
}
