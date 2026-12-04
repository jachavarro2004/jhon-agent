package audit

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/hook"
)

// T275 verify: the watchdog's and a stalled git read's refusals are
// timeouts of their kind whatever is judging when they come: "the sandbox
// wrap" (pretool.go's judgeNow, every Bash call with sandbox.mode on), or a
// git whose command line holds a parenthesis. T343: with the words before
// it (a transcript's) and with today's, which say the call may be run once
// more, each counts the same.
func TestT275VEveryWatchdogAndGitStallRefusalIsATimeoutOfItsKind(t *testing.T) {
	before := "; the call is refused, as every call no guard judged is. Do not run the same call again: it would wait the same way."
	for _, tail := range []string{before, hook.RefusedTail} {
		for _, c := range []struct{ text, class string }{
			{"jhon: the sandbox wrap (jhon hook pre-tool) did not answer in 9s" + tail, timeoutWatchdog},
			{"jhon: the sandbox wrap (jhon hook pre-tool) could not read the repository: git rev-parse --show-toplevel (in /p) did not answer in 5s and was stopped" + tail, timeoutGitStall},
			{"jhon: route-guard (jhon hook pre-tool) did not answer in 9s (git -C /p/a(1) status --porcelain was still running)" + tail, timeoutWatchdog},
		} {
			e, ok := classifyResult(c.text)
			if !ok || e.Kind != KindTimeout || e.Class != c.class {
				t.Errorf("%.80q: got ok=%v %s|%s|%s; want a %s timeout", c.text, ok, e.Kind, e.By, e.Class, c.class)
			}
		}
	}
}

// T275 verify (counting rule 2): a resumed session copies the call its
// first session ended on; the owner never answered that call's ask, so it
// has no result. The ask counts once across the two sessions.
func TestT275VAnUnansweredAskCopiedByAResumeCountsOnce(t *testing.T) {
	root := t.TempDir()
	lines := `{"type":"user","entrypoint":"cli","timestamp":"2026-11-20T10:00:01.000Z","message":{"role":"user","content":"go"}}
{"type":"assistant","entrypoint":"cli","timestamp":"2026-11-20T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"true"}}]}}
{"type":"user","entrypoint":"cli","timestamp":"2026-11-20T10:00:03.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok","is_error":false}]}}
{"type":"assistant","entrypoint":"cli","timestamp":"2026-11-20T10:00:04.000Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"true"}}]}}
{"type":"attachment","entrypoint":"cli","uuid":"u5","timestamp":"2026-11-20T10:00:05.000Z","attachment":{"type":"hook_success","hookName":"PreToolUse:Bash","hookEvent":"PreToolUse","toolUseID":"t2","content":"","stdout":"{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"ask\",\"permissionDecisionReason\":\"push: a push\"}}"}}
`
	var results []Audited
	for _, folder := range []string{"-work-a", "-work-b"} {
		p := filepath.Join(root, folder, "s.jsonl")
		must(t, os.MkdirAll(filepath.Dir(p), 0o700))
		must(t, os.WriteFile(p, []byte(lines), 0o600))
		results = append(results, Audited{Path: p, Friction: SessionFriction(p)})
	}
	ff := aggregateFriction(results, math.Inf(-1))
	asks := 0
	for _, r := range ff.Count.Rows() {
		if r.kind == KindAsk {
			asks += r.n
		}
	}
	if ff.Count.ToolResults != 1 || asks != 1 {
		t.Errorf("tool results %d, asks %d; want 1 and 1 (the second session is a resumed copy)", ff.Count.ToolResults, asks)
	}
}
