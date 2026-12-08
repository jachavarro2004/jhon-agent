package audit

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
)

// per100 is n per 100 of total, to three decimals; NaN for no total.
func per100(n, total int) float64 {
	if total == 0 {
		return math.NaN()
	}
	return math.Round(100_000*float64(n)/float64(total)) / 1000
}

// frictionRow is one kind, by and class, and its count.
type frictionRow struct {
	kind, by, class string
	n               int
}

// FrictionCount is what friction sums: tool results and the events among
// them, as the report states them.
type FrictionCount struct {
	ToolResults, Routing, MergeNoRed int
	rows                             map[[3]string]int
}

func (c *FrictionCount) add(e FrictionEvent) {
	if c.rows == nil {
		c.rows = map[[3]string]int{}
	}
	c.rows[[3]string{e.Kind, e.By, e.Class}]++
}

// Count is f's events and tool results, summed.
func (f *Friction) Count() FrictionCount {
	c := FrictionCount{ToolResults: f.ToolResults, Routing: f.Routing, MergeNoRed: f.MergeNoRed}
	for _, e := range f.Events {
		c.add(e)
	}
	return c
}

// Rows are the counts by kind (in frictionKinds' order), the most first.
func (c FrictionCount) Rows() []frictionRow {
	var out []frictionRow
	for k, n := range c.rows {
		out = append(out, frictionRow{k[0], k[1], k[2], n})
	}
	slices.SortFunc(out, func(a, b frictionRow) int {
		return cmp.Or(cmp.Compare(slices.Index(frictionKinds, a.kind), slices.Index(frictionKinds, b.kind)), cmp.Compare(b.n, a.n),
			cmp.Compare(a.by, b.by), cmp.Compare(a.class, b.class))
	})
	return out
}

// Stops are the phase gate's stops among the counts: in total, by guard
// and by class.
func (c FrictionCount) Stops() (total int, byGuard, byClass map[string]int) {
	byGuard, byClass = map[string]int{}, map[string]int{}
	for k, n := range c.rows {
		if g, cls, ok := (FrictionEvent{Kind: k[0], By: k[1], Class: k[2]}).stop(); ok {
			total += n
			byGuard[g] += n
			byClass[cls] += n
		}
	}
	return total, byGuard, byClass
}

// Value is the counts as `--json` prints them: the phase gate's counting
// rule, the tool results, the stops in total, per 100 tool results, by
// guard and by class, writer mode's routing, and every row: each kind, by
// and class with its count and its rate per 100 tool results.
func (c FrictionCount) Value() *jscompat.Object {
	total, byGuard, byClass := c.Stops()
	guards := jscompat.NewObject()
	for _, g := range slices.Sorted(maps.Keys(byGuard)) {
		guards.Set(g, float64(byGuard[g]))
	}
	classes := jscompat.NewObject()
	for _, k := range slices.Sorted(maps.Keys(byClass)) {
		classes.Set(k, jscompat.Obj("stops", float64(byClass[k]), "per_100", measure(per100(byClass[k], c.ToolResults))))
	}
	rows := []any{}
	for _, r := range c.Rows() {
		rows = append(rows, jscompat.Obj("kind", r.kind, "by", null(r.by), "class", r.class, "count", float64(r.n), "per_100", measure(per100(r.n, c.ToolResults))))
	}
	return jscompat.Obj("counting", float64(FrictionCounting), "tool_results", float64(c.ToolResults), "stops", float64(total),
		"per_100", measure(per100(total, c.ToolResults)), "routing", float64(c.Routing), "merges_refused_no_red", float64(c.MergeNoRed), "per_guard", guards, "per_class", classes, "rows", rows)
}

// HumanLines are the counts as the human output states them, each line
// opened by lead: the tool results and the stops, then a line per row.
func (c FrictionCount) HumanLines(lead string) []string {
	total, _, _ := c.Stops()
	rate := "-"
	if x := per100(total, c.ToolResults); !math.IsNaN(x) {
		rate = jscompat.NumberString(x)
	}
	line := fmt.Sprintf("%s%d tool result(s)  stops %d (%s per 100)", lead, c.ToolResults, total, rate)
	if c.Routing > 0 {
		line += fmt.Sprintf("  writer routing %d", c.Routing)
	}
	out := []string{line, fmt.Sprintf("%smerges refused for no RED before GREEN %d", lead, c.MergeNoRed)}
	for _, r := range c.Rows() {
		rate := "-"
		if x := per100(r.n, c.ToolResults); !math.IsNaN(x) {
			rate = jscompat.NumberString(x)
		}
		out = append(out, fmt.Sprintf("%s%s  %s  %s  %d  (%s per 100)", lead, jscompat.PadEnd(r.kind, 8), dash(r.by), r.class, r.n, rate))
	}
	return out
}

// FrictionTally is sessions, tool results and the stops among them.
type FrictionTally struct{ Sessions, ToolResults, Stops int }

// FleetFriction is the friction of many sessions, counted as the phase
// gate counts it (counting rule 2): each tool call once, by its id, pi's
// sessions first, so a Claude Code copy of a pi call (the Claude Agent
// SDK's, on pi-claude-bridge) is a bridge copy and any other copy (a
// resumed session's) is repeated; Jhon's own development (a project folder
// whose name holds jhon), scratch folders, and the SDK's transcripts of a
// pi session (first entrypoint sdk-ts) left out, each counted apart.
type FleetFriction struct {
	Sessions   int
	Count      FrictionCount
	PerRuntime map[string]*FrictionTally
	LeftOut    map[string]*FrictionTally
	// StopsAsT270 are the counted results the phase gate's own classify
	// counts as stops (phaseGateStop), and Files the transcript files (main and
	// sub-agents') of the sessions counted, near what the phase gate calls
	// its sessions (BaselineDifferences says how they differ).
	StopsAsT270, Files int
}

// The keys of FleetFriction.LeftOut.
const (
	leftJhon     = "jhon"
	leftScratch  = "scratch"
	bridgeMirror = "bridge_mirror"
	bridgeCopy   = "bridge_copy"
	repeatedCopy = "repeated"
)

// scratchPrefixes are the starts of a transcript folder's name, its dashes
// trimmed, that make it a scratch folder (tools/phasegate).
var scratchPrefixes = []string{"tmp", "var-tmp", "private-tmp", "private-var-folders", "dev-shm"}

// leftOutFolder is why a project's transcript folder is left out: "jhon",
// "scratch", or "" to count it.
func leftOutFolder(folder string) string {
	name := strings.ToLower(strings.Trim(folder, "-"))
	if strings.Contains(name, "jhon") {
		return leftJhon
	}
	for _, p := range scratchPrefixes {
		if name == p || strings.HasPrefix(name, p+"-") {
			return leftScratch
		}
	}
	return ""
}

// aggregateFriction counts the friction of every audited session from
// since on (the zero time: all of it).
func aggregateFriction(results []Audited, since float64) FleetFriction {
	ff := FleetFriction{PerRuntime: map[string]*FrictionTally{}, LeftOut: map[string]*FrictionTally{}}
	for _, k := range []string{leftJhon, leftScratch, bridgeMirror, bridgeCopy, repeatedCopy} {
		ff.LeftOut[k] = &FrictionTally{}
	}
	of := func(a Audited) *Friction {
		if a.Friction == nil && a.Result != nil {
			return a.Result.Friction
		}
		return a.Friction
	}
	order := make([]int, 0, len(results))
	for i, a := range results {
		if of(a) != nil {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(x, y int) int {
		return cmp.Compare(boolInt(of(results[x]).runtime != "pi"), boolInt(of(results[y]).runtime != "pi"))
	})
	from := func(at string) bool { return math.IsInf(since, -1) || dateParse(at) >= since }
	counted := map[string]string{} // call id -> the runtime that counted it
	// given are the events counted with a call id, by kind, id, by and
	// class, and the runtime that counted each: a resumed copy of a call
	// with no result (an ask the owner never answered) is a copy too.
	given := map[string]string{}
	copyOf := func(first, runtime string) string {
		if first == "pi" && runtime != "pi" {
			return bridgeCopy
		}
		return repeatedCopy
	}
	for _, i := range order {
		f := of(results[i])
		out := leftOutFolder(filepath.Base(filepath.Dir(results[i].Path)))
		if out == "" && f.runtime == "claude-code" && f.entrypoint == "sdk-ts" {
			out = bridgeMirror
		}
		// copies are this session's calls another session counted, by key.
		copies := map[string]string{}
		key := ""
		for _, r := range f.results {
			if !from(r.at) {
				continue
			}
			if first, seen := counted[r.id]; out == "" && r.id != "" && seen {
				copies[r.id] = copyOf(first, f.runtime)
			}
		}
		tally := ff.PerRuntime[f.runtime]
		if tally == nil {
			tally = &FrictionTally{}
			ff.PerRuntime[f.runtime] = tally
		}
		if out != "" {
			tally = ff.LeftOut[out]
		}
		all, copied := 0, 0
		for _, r := range f.results {
			if !from(r.at) {
				continue
			}
			all++
			if c := copies[r.id]; c != "" {
				copied++
				key = cmp.Or(key, c)
				if c == bridgeCopy {
					key = bridgeCopy
				}
				ff.LeftOut[c].ToolResults++
				continue
			}
			tally.ToolResults++
			if out == "" {
				ff.Count.ToolResults++
				if r.t270 {
					ff.StopsAsT270++
				}
				if r.id != "" {
					counted[r.id] = f.runtime
				}
			}
		}
		// The calls the session gave twice: the phase gate's repeated
		// copies, or its left-out folder's.
		dup := ff.LeftOut[cmp.Or(out, repeatedCopy)]
		dup.ToolResults += f.dupResults
		dup.Stops += f.dupStops
		switch {
		case all > 0 && copied == all:
			ff.LeftOut[key].Sessions++
		default:
			tally.Sessions++
			if out == "" {
				ff.Sessions++
				ff.Files += f.files
			}
		}
		for _, r := range f.routed {
			if from(r.at) && out == "" && copies[r.id] == "" {
				ff.Count.Routing++
			}
		}
		for _, r := range f.mergeNoRed {
			if from(r.at) && out == "" && copies[r.id] == "" {
				ff.Count.MergeNoRed++
			}
		}
		for _, e := range f.Events {
			if !from(e.At) {
				continue
			}
			_, _, stop := e.stop()
			ek := e.Kind + "\x00" + e.ID + "\x00" + e.By + "\x00" + e.Class
			c := copies[e.ID]
			if first, seen := given[ek]; c == "" && out == "" && e.ID != "" && seen {
				c = copyOf(first, f.runtime)
			}
			if c != "" {
				if stop {
					ff.LeftOut[c].Stops++
				}
				continue
			}
			if out == "" && e.ID != "" {
				given[ek] = f.runtime
			}
			if stop {
				tally.Stops++
			}
			if out == "" {
				ff.Count.add(e)
			}
		}
	}
	return ff
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Value is the fleet's friction as `jhon audit --all --json` prints it:
// the counts (FrictionCount.Value) with the sessions, each runtime's and
// what was left out.
func (ff FleetFriction) Value() *jscompat.Object {
	v := ff.Count.Value()
	tally := func(t *FrictionTally) any {
		return jscompat.Obj("sessions", float64(t.Sessions), "tool_results", float64(t.ToolResults), "stops", float64(t.Stops), "per_100", measure(per100(t.Stops, t.ToolResults)))
	}
	runtimes := jscompat.NewObject()
	for _, k := range slices.Sorted(maps.Keys(ff.PerRuntime)) {
		runtimes.Set(k, tally(ff.PerRuntime[k]))
	}
	left := jscompat.NewObject()
	for _, k := range slices.Sorted(maps.Keys(ff.LeftOut)) {
		left.Set(k, tally(ff.LeftOut[k]))
	}
	out := jscompat.Obj("sessions", float64(ff.Sessions))
	for _, k := range v.Keys() {
		out.Set(k, jscompat.Prop(v, k))
	}
	out.Set("per_runtime", runtimes)
	out.Set("left_out", left)
	out.Set("baseline", jscompat.Obj("stops_as_t270", float64(ff.StopsAsT270), "per_100_as_t270", measure(per100(ff.StopsAsT270, ff.Count.ToolResults)),
		"files_of_counted_sessions", float64(ff.Files), "differences", strs(BaselineDifferences)))
	return out
}

// BaselineDifferences are the known differences between this count and
// the phase gate's (tools/phasegate countFriction, T270), whose baseline
// the phase gate compares with; stops_as_t270 counts the same results
// with its classify.
var BaselineDifferences = []string{
	"timeouts: the phase gate counts `did not answer in <n>s; the call is refused` in a result's first 90 characters only; this count also takes the watchdog's refusal up to 600 characters into a Claude Code hook-error result, the one that names the git still running, and a stalled git read's (T301), all after its baseline",
	"since: the phase gate keeps each transcript file changed since the date, sub-agents' by their own time, and a result with no timestamp at its file's time; this count keeps the sessions whose main file changed since it and drops a result with no timestamp",
	"sessions: the phase gate counts each transcript file, a sub-agent's included, as a session, judging each file alone: a file with no tool result is one of its sessions, and a file whose results are all copies is not; this count counts main sessions and judges a session whole, and files_of_counted_sessions is the main and sub-agent files of the sessions it counted: a file with no result in a session whose results are all copies, or a file of copies in a counted session, sits on different sides of the two counts (on the repository's fixtures 43 here, 47 there)",
	"files read: the phase gate reads every .jsonl under the transcript folders; this count reads the sessions `jhon audit --all` lists and their sub-agents",
	"notes: the phase gate counts a delivery note at a line's start in any result; this count reads notes only where the guards give them (a PreToolUse hook's additionalContext, a pi result's note part)",
	"asks, notes and the calls a mode or grant let through have no counterpart in the phase gate's record",
}
