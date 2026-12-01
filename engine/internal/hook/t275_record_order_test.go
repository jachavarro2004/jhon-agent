package hook

import (
	"strings"
	"testing"
	"time"
)

// slowRecorder records after a delay.
type slowRecorder struct {
	delay time.Duration
	rec   *recording
}

func (s slowRecorder) Record(name, severity string, attrs map[string]any) {
	time.Sleep(s.delay)
	s.rec.Record(name, severity, attrs)
}

// T275 (its round's B1): the record is given while the watch is armed.
// A watchdog that fired first is the run's only record: Answer gives none.
func TestT275AWatchdogThatFiredFirstLeavesNoHeldRecord(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "safety-guard", "", &errw)
	rec := &recording{}
	var out syncBuffer
	h := func(_ []string, x IO) int { x.Out.Write([]byte(`{"ok":1}`)); current.expire(); return 0 }
	code := Answer("safety-guard", nil, h, IO{strings.NewReader("{}"), &out, &errw}, rec)
	if code != 2 || <-exited != 2 || out.String() != "" || rec.calls != 0 || !strings.Contains(errw.String(), "did not answer") {
		t.Errorf("Answer %d, stdout %q, stderr %q, %d held record(s); want 2, nothing, the refusal and none", code, out.String(), errw.String(), rec.calls)
	}
}

// An expiry that comes while the record is being given waits for it and
// the disarm after it: the run answers whole and its record is the only one.
func TestT275AnExpiryDuringTheRecordWaitsForIt(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "safety-guard", "100", &errw)
	rec := &recording{}
	var out syncBuffer
	code := Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(`{"ok":1}`)); return 0 },
		IO{strings.NewReader("{}"), &out, &errw}, slowRecorder{150 * time.Millisecond, rec})
	time.Sleep(recordGrace)
	select {
	case c := <-exited:
		t.Errorf("exited %d", c)
	default:
	}
	if code != 0 || out.String() != `{"ok":1}` || rec.calls != 1 || rec.attrs["jhon.decision"] != "allow" || errw.String() != "" {
		t.Errorf("Answer %d, stdout %q, stderr %q, %d record(s) %v", code, out.String(), errw.String(), rec.calls, rec.attrs)
	}
}

// PRESERVE: a run that never answers, with no record of its own under way,
// is refused with the watchdog's deny as its one record.
func TestT275AWatchdogRefusalWithNoHeldRecordRecordsItsDeny(t *testing.T) {
	var errw syncBuffer
	t.Setenv(DeadlineEnv, "100")
	exited := make(chan int, 1)
	old := exitProcess
	exitProcess = func(code int) { exited <- code }
	current = nil
	judging.Store("")
	never, finished := make(chan struct{}), make(chan struct{})
	// The run ends before the watch is put back.
	t.Cleanup(func() { close(never); <-finished; Disarm(); exitProcess, current = old, nil; judging.Store("") })
	rec := &recording{}
	Watch("safety-guard", &errw, func() Recorder { return rec })
	go func() {
		defer close(finished)
		Answer("safety-guard", nil, func([]string, IO) int { <-never; return 0 }, IO{strings.NewReader("{}"), &syncBuffer{}, &errw}, &recording{})
	}()
	select {
	case code := <-exited:
		if code != 2 || rec.calls != 1 || rec.attrs["jhon.decision"] != "deny" || rec.attrs["jhon.hook.timeout"] != true {
			t.Errorf("exit %d, %d record(s) %v; want 2 and the watchdog's deny", code, rec.calls, rec.attrs)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no refusal within 3 s")
	}
}
