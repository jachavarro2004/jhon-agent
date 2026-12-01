package hook

import (
	"strings"
	"testing"
	"time"
)

// blockingRecorder is a telemetry recorder that does not return until
// released: the day's telemetry file is a FIFO nobody reads, or a hung
// file system.
type blockingRecorder struct{ release chan struct{} }

func (b blockingRecorder) Record(string, string, map[string]any) { <-b.release }

// T275 verify (L193's claim, T301's bound): a gating run whose recorder
// blocks still ends within the watchdog's deadline, with the whole answer
// or the refusal alone; it never waits on the recorder past the deadline
// with neither on its way to the runtime.
func TestT275VABlockedRecorderNeverHoldsAGatingRunPastItsDeadline(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "safety-guard", "200", &errw)
	release, finished := make(chan struct{}), make(chan struct{})
	// Registered after watchedRun's, so it runs first: the run ends before
	// the watch is put back.
	t.Cleanup(func() { close(release); <-finished })
	var out syncBuffer
	done := make(chan int, 1)
	go func() {
		defer close(finished)
		done <- Answer("safety-guard", nil, func(_ []string, x IO) int { x.Out.Write([]byte(`{"ok":1}`)); return 0 },
			IO{strings.NewReader(`{"session_id":"s1","tool_name":"Bash"}`), &out, &errw}, blockingRecorder{release})
	}()
	select {
	case code := <-done:
		if code != 0 || out.String() != `{"ok":1}` {
			t.Errorf("answered %d with stdout %q; want 0 and the whole answer", code, out.String())
		}
	case code := <-exited:
		if code != 2 || out.String() != "" || !strings.Contains(errw.String(), "did not answer") {
			t.Errorf("refused with %d, stdout %q, stderr %q; want 2, nothing, the watchdog's refusal", code, out.String(), errw.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("3 s after a 200 ms deadline the run had given neither its answer nor a refusal (stdout %q, stderr %q): a blocked recorder holds it", out.String(), errw.String())
	}
}
