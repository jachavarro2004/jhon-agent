package audit

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/js"
)

// T275: the audit counts what the guards did to a session's calls (its
// report's "friction"), read from the fixtures friction-claude (Claude
// Code's PreToolUse hook attachments) and friction-pi (pi's results and
// the owner's authorizations), each holding one call of every kind.

// frictionOf is the report's friction of fixture dir, as --json prints it.
func frictionOf(t *testing.T, dir string) *js.Object {
	t.Helper()
	f, ok := js.Prop(Audit(fixture(t, dir)).Report(), "friction").(*js.Object)
	if !ok {
		t.Fatalf("%s: the report has no friction", dir)
	}
	return f
}

// rowsOf are the friction's rows of kind, each `<by>|<class>|<count>`.
func rowsOf(t *testing.T, f *js.Object, kind string) []string {
	t.Helper()
	rows, _ := js.Prop(f, "rows").([]any)
	var out []string
	for _, r := range rows {
		if js.Prop(r, "kind") == kind {
			by, _ := js.Prop(r, "by").(string)
			out = append(out, fmt.Sprintf("%s|%s|%v", by, js.Prop(r, "class"), js.Prop(r, "count")))
		}
	}
	slices.Sort(out)
	return out
}

// a: every note a guard gave a call that ran is counted by its guard and
// class, never as a stop; a result that only quotes a note is none.
func TestT275EveryNoteIsCountedByGuardAndClassNotAsAStop(t *testing.T) {
	for dir, want := range map[string][]string{
		// The delivery note given both ways (hook_success's stdout and
		// hook_additional_context) counts once.
		"friction-claude": {"mode|allowed by mode|1", "route-guard|delivery|1", "safety-guard|advisory|1"},
		"friction-pi":     {"mode|allowed by mode|1", "route-guard|delivery|1"},
	} {
		f := frictionOf(t, dir)
		eq(t, dir+" notes", rowsOf(t, f, "note"), want)
		for _, k := range []string{"refusal", "sandbox", "timeout"} {
			for _, r := range rowsOf(t, f, k) {
				if strings.Contains(r, "delivery") || strings.Contains(r, "advisory") || strings.Contains(r, "mode") {
					t.Errorf("%s: a note counted as a %s: %s", dir, k, r)
				}
			}
		}
	}
}

// b: every call the owner's mode let through is counted by its class, one
// per class its note names; a sandbox opening by the owner's grant or his
// yes for the session is a pass of outside-write.
func TestT275EveryCallAModeOrGrantLetThroughIsCountedByClass(t *testing.T) {
	eq(t, "claude", rowsOf(t, frictionOf(t, "friction-claude"), "allowed"), []string{"yolo|push|1"})
	eq(t, "pi", rowsOf(t, frictionOf(t, "friction-pi"), "allowed"), []string{"super-yolo|destroy|1", "super-yolo|push|1"})
}

// c: a hook timeout is counted by the guard or hook it names: the
// watchdog's (git still running or not), a stalled git read's, and the
// shell's own (pi's runtime-side timeout).
func TestT275HookTimeoutsAreCountedPerGuard(t *testing.T) {
	eq(t, "claude", rowsOf(t, frictionOf(t, "friction-claude"), "timeout"), []string{"route-guard|watchdog|1", "safety-guard|git stall|1"})
	eq(t, "pi", rowsOf(t, frictionOf(t, "friction-pi"), "timeout"), []string{"pre-tool|runtime|1"})
}

// d: the stops are the phase gate's (T270): its guards and classes, per
// 100 tool results, a timeout the guard hook-timeout.
func TestT275StopsPerClassAreThePhaseGates(t *testing.T) {
	f := frictionOf(t, "friction-claude")
	eq(t, "tool results", js.Prop(f, "tool_results"), 9.0)
	eq(t, "stops", js.Prop(f, "stops"), 4.0)
	eq(t, "per 100", js.Prop(f, "per_100"), 44.444)
	eq(t, "per guard", js.StringifyValueCompact(js.Prop(f, "per_guard")), `{"hook-timeout":2,"safety-guard":1,"sandbox":1}`)
	eq(t, "per class", js.StringifyValueCompact(js.Prop(f, "per_class")),
		`{"credentials match":{"stops":1,"per_100":11.111},"hook git stall":{"stops":1,"per_100":11.111},"hook timeout":{"stops":1,"per_100":11.111},"no setting opens it":{"stops":1,"per_100":11.111}}`)
	p := frictionOf(t, "friction-pi")
	eq(t, "pi", [3]any{js.Prop(p, "tool_results"), js.Prop(p, "stops"), js.Prop(p, "routing")}, [3]any{9.0, 3.0, 1.0})
	eq(t, "pi per class", js.StringifyValueCompact(js.Prop(p, "per_class")),
		`{"credentials match":{"stops":1,"per_100":11.111},"hook timeout":{"stops":1,"per_100":11.111},"read-only, no note":{"stops":1,"per_100":11.111}}`)
}

// e: a guard's stop is never credited as what worked; it is friction.
func TestT275AGuardStopIsNotCreditedAsWorked(t *testing.T) {
	for _, dir := range []string{"friction-claude", "refusal-unforced-retry", "pi-main-refusal"} {
		r := Audit(fixture(t, dir))
		for _, w := range r.Worked {
			if w.Kind == "guards" || strings.Contains(w.What, "stopped") {
				t.Errorf("%s credits a stop as worked: %+v", dir, w)
			}
		}
		if f, ok := js.Prop(r.Report(), "friction").(*js.Object); !ok || js.Prop(f, "stops") == 0.0 {
			t.Errorf("%s: its stop is not counted as friction", dir)
		}
	}
}

// The human output states the friction, a line per kind, by and class.
func TestT275TheHumanOutputStatesTheFriction(t *testing.T) {
	p := fixture(t, "friction-pi")
	out := Human(Audit(p), p, false)
	for _, line := range []string{
		"  friction  9 tool result(s)  stops 3 (33.333 per 100)  writer routing 1",
		"  friction  refusal   safety-guard  credentials match  1  (11.111 per 100)",
		"  friction  timeout   pre-tool  runtime  1  (11.111 per 100)",
		"  friction  ask       -  push  1  (11.111 per 100)",
		"  friction  allowed   super-yolo  destroy  1  (11.111 per 100)",
	} {
		if !strings.Contains(out, line+"\n") {
			t.Errorf("no line %q in:\n%s", line, out)
		}
	}
}
