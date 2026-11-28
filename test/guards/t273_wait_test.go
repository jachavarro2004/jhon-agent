// T273: a sub-agent's processes end with it, so its wait loop runs. The
// unbounded-wait refusal (a sub-agent that ends or is stopped leaves the
// loop sleeping) holds only where nothing ends the loop with the agent: a
// pi child says its commands end with it (shell/lib/sandbox.ts,
// endWithAgent) through JHON_LINES_END_WITH_AGENT in the environment the
// guard inherits, never through a command's.

package guards

import (
	"slices"
	"strings"
	"testing"
)

const t273Wait = "while ! grep -q '^EXIT' /tmp/verify.log; do sleep 20; done; tail -15 /tmp/verify.log"

func TestT273AWaitLoopRunsWhereTheAgentsCommandsEndWithIt(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	ending := s
	ending.env = append(slices.Clone(s.env), "JHON_LINES_END_WITH_AGENT=foreground")
	for _, o := range []sgOpts{{}, top()} {
		if r := ending.bash(t, t273Wait, o); r.Code != 0 || strings.Contains(r.Stderr, "unbounded") || strings.Contains(r.Stdout, "unbounded") {
			t.Errorf("top %v: the wait loop of an agent whose commands end with it: %d %q %q", o.top, r.Code, r.Stderr, r.Stdout)
		}
	}
}

func TestT273AWaitLoopIsStillRefusedWhereNothingEndsItWithTheSubAgent(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, env := range [][]string{s.env, append(slices.Clone(s.env), "JHON_LINES_END_WITH_AGENT=1"), append(slices.Clone(s.env), "JHON_LINES_END_WITH_AGENT=")} {
		e := s
		e.env = env
		r := e.bash(t, t273Wait, sgOpts{})
		code(t, r, 2, "a sub-agent's unbounded wait")
		if !strings.Contains(r.Stderr, "an `until` or `while` loop that sleeps with nothing bounding it") {
			t.Errorf("the refusal: %q", r.Stderr)
		}
	}
	// A line cannot say it for itself.
	r := s.bash(t, "JHON_LINES_END_WITH_AGENT=sandbox; "+t273Wait, sgOpts{})
	code(t, r, 2, "a line that sets the variable itself")
	// The top level was never refused.
	s.code(t, t273Wait, top(), 0, "the top level")
}
