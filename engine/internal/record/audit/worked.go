package audit

import (
	"fmt"
	"math"
	"slices"
)

// Worked is one thing the session did right, with what shows it: the
// audit's other half beside its findings. Kind is delivery, tests, verify,
// agents, records, or guards; Change is "" for the session.
type Worked struct {
	Kind     string
	Change   string
	What     string
	Evidence string
}

// whatWorked reads what went right from what the audit already measured:
// each change's ready delivery check, its passing execution record, its
// verify verdicts, its agents, and its records. The owner's authorizations
// have their own list (Result's). A guard's stop is never one: it was
// credited as "<guard> stopped N call(s) and the agent went on" when the
// next call went through, which counted a stop that cost the agent a call
// as a success (L1764); a stop is friction, counted with its class and what
// it cost (Result.Friction, the guards' lost time in --all). Nothing here
// is a judgement the findings do not also rest on: each item names its
// evidence.
func whatWorked(ev evidence, o *Outcomes, ldd []ChangeLDD) []Worked {
	out := []Worked{}
	if o != nil {
		for _, c := range o.Changes {
			if c.Change != "" {
				out = append(out, changeWorked(ev, c, ldd)...)
			}
		}
	}
	return out
}

func changeWorked(ev evidence, c *ChangeOutcome, ldd []ChangeLDD) []Worked {
	var out []Worked
	add := func(kind, what, evidence string) { out = append(out, Worked{kind, c.Change, what, evidence}) }
	if k, ok := deliveryEvidence(ev, c.Change); ok {
		evidence := "jhon deliver check at " + k.at
		if k.commit != "" {
			evidence += " on " + k.commit[:min(8, len(k.commit))]
		}
		if k.testedTree != "" && k.testedTree == k.tree {
			evidence += ", the tested tree is HEAD's"
		}
		add("delivery", k.action+" ready", evidence)
	}
	if r := c.Record; r != nil && r.Passed {
		add("tests", fmt.Sprintf("%d execution(s) passed on a committed tree", r.Executions),
			fmt.Sprintf("execution record at %s, %s", r.Timestamp, Duration(r.DurationMs)))
	}
	if t := c.TestRuns; t.Failed > 0 && c.Record != nil && c.Record.Passed {
		add("tests", fmt.Sprintf("%d failing run(s) were fixed before the last one passed", t.Failed), fmt.Sprintf("%d run(s) in the session", t.Count))
	}
	if pass, fail := c.Verdicts[0], c.Verdicts[1]; pass > 0 {
		what := "verify passed"
		if fail > 0 {
			what = fmt.Sprintf("verify caught %d failure(s), then passed", fail)
		}
		add("verify", what, fmt.Sprintf("%d of %d verify run(s) passed", pass, c.VerifyRuns))
	}
	if c.Agents > 0 && c.Unfinished == 0 {
		evidence := fmt.Sprintf("%d agent(s), none stopped before returning", c.Agents)
		if c.Relaunches > 0 {
			evidence += fmt.Sprintf(", %d relaunch(es)", c.Relaunches)
		}
		add("agents", "every agent finished its part", evidence)
	}
	if i := slices.IndexFunc(ldd, func(l ChangeLDD) bool { return l.Change == c.Change }); i >= 0 {
		l := ldd[i]
		if l.ByHand == 0 && c.TestRuns.Count > 0 {
			add("records", "the tests ran only through jhon executions", fmt.Sprintf("%d run(s), none by hand", c.TestRuns.Count))
		}
	}
	return out
}

// deliveryEvidence is the ready check that shows change's delivery worked:
// its last ready check; but when its command moved the default branch, a
// ready merge check is evidence only for a move it came before (T220 S3):
// the last one before the last move, and none when any move had none before
// it. ok is false when no check shows it.
func deliveryEvidence(ev evidence, change string) (readyCheck, bool) {
	i := lastIndex(ev.checks, func(k readyCheck) bool { return k.change == change })
	if i < 0 {
		return readyCheck{}, false
	}
	if ev.checks[i].action != "merge" {
		return ev.checks[i], true
	}
	cited, last := -1, math.Inf(-1)
	for _, m := range ev.moves {
		if m.change != change {
			continue
		}
		at := dateParse(m.at)
		j := lastIndex(ev.checks, func(k readyCheck) bool { return k.change == change && k.action == "merge" && dateParse(k.at) <= at })
		if j < 0 {
			return readyCheck{}, false
		}
		if at >= last {
			cited, last = j, at
		}
	}
	if cited >= 0 {
		return ev.checks[cited], true
	}
	return ev.checks[i], true
}

// lastIndex is the index of the last x in xs that f holds for, or -1.
func lastIndex[T any](xs []T, f func(T) bool) int {
	for i := len(xs) - 1; i >= 0; i-- {
		if f(xs[i]) {
			return i
		}
	}
	return -1
}
