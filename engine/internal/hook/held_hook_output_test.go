package hook

import (
	"strings"
	"testing"
)

// armedCheck is a runtime's stdout that notes whether a byte reached it
// while the run's watch was still armed.
type armedCheck struct {
	syncBuffer
	early bool
}

func (a *armedCheck) Write(p []byte) (int, error) {
	if w := current; w != nil {
		w.mu.Lock()
		if !w.disarmed {
			a.early = true
		}
		w.mu.Unlock()
	}
	return a.syncBuffer.Write(p)
}

type heldHookOutputRecorder struct{ attrs []map[string]any }

func (r *heldHookOutputRecorder) Record(_, _ string, attrs map[string]any) {
	r.attrs = append(r.attrs, attrs)
}

// T307 (verifier): no byte of a gating hook's answer reaches stdout while
// its watch is armed, with and without a recorder; the answer is given
// whole, with the hook's code (a deny's 2 included), and the recorder reads
// the same answer the runtime gets.
func TestVNoByteReachesStdoutWhileTheWatchIsArmed(t *testing.T) {
	chunk := strings.Repeat("x", 256<<10)
	for _, code := range []int{0, 2} {
		for _, rec := range []*heldHookOutputRecorder{nil, {}} {
			var errw syncBuffer
			watchedRun(t, "pre-tool", "", &errw)
			var out armedCheck
			h := func(_ []string, x IO) int {
				for i := 0; i < 4; i++ {
					x.Out.Write([]byte(chunk))
				}
				x.Out.Write([]byte(`{"permissionDecision":"allow"}`))
				return code
			}
			var r Recorder
			if rec != nil {
				r = rec
			}
			got := Answer("pre-tool", nil, h, IO{strings.NewReader("{}"), &out, &errw}, r)
			want := strings.Repeat(chunk, 4) + `{"permissionDecision":"allow"}`
			if got != code || out.String() != want || out.early {
				t.Errorf("code %d recorder %v: Answer %d, %d bytes, early %v; want %d, %d bytes, none early", code, rec != nil, got, len(out.String()), out.early, code, len(want))
			}
			if rec != nil && (len(rec.attrs) != 1 || rec.attrs[0]["process.exit.code"] != code) {
				t.Errorf("recorded %v", rec.attrs)
			}
		}
	}
}

// agent-hooks off PreToolUse disarms its own watch mid-run: its answer is
// then given whole and as it was written, and a git read that stalls
// afterwards refuses nothing (it gates no call), as on main.
func TestVAgentHooksOffPreToolUseAnswersAfterItsOwnDisarm(t *testing.T) {
	var errw syncBuffer
	exited := watchedRun(t, "agent-hooks", "", &errw)
	old := gitStalls
	gitStalls = func() []string { return []string{"git status (in /p) did not answer in 5s"} }
	t.Cleanup(func() { gitStalls = old })
	var out syncBuffer
	code := Answer("agent-hooks", nil, func(_ []string, x IO) int {
		Disarm()
		x.Out.Write([]byte(`{"hookSpecificOutput":{"hookEventName":"SessionStart"}}`))
		return 0
	}, IO{strings.NewReader("{}"), &out, &errw}, nil)
	if code != 0 || out.String() != `{"hookSpecificOutput":{"hookEventName":"SessionStart"}}` || errw.String() != "" {
		t.Errorf("Answer %d, stdout %q, stderr %q", code, out.String(), errw.String())
	}
	select {
	case c := <-exited:
		t.Errorf("exited %d", c)
	default:
	}
}
