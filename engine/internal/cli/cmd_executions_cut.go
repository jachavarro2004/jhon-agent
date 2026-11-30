package cli

import (
	"fmt"

	"github.com/jachavarro2004/jhon-agent/engine/internal/execution"
)

// What a cut run kept of a pytest-testmon record (T299): a run cut by its
// deadline, a stop or a SIGKILL of jhon keeps the tests pytest-testmon
// finished (execution.CutBuild, execution.Private.Cut, execution.Adopt),
// says what it kept and what is left, and the next prime goes on from it.

// cutKept says what a run of p cut as how kept of its pytest-testmon
// record, and what goes on from there (T299).
func cutKept(p, how string, c execution.Counts) string {
	return p + ": " + how + "; " + keptWhat(c)
}

// keptWhat is what a cut run kept of a record (cutKept).
func keptWhat(c execution.Counts) string {
	if c.Pending == 0 {
		return "kept the record of all " + execution.Count(c.Total()) + " of its tests"
	}
	return fmt.Sprintf("kept the record of %s of %s tests; `jhon executions prime --timeout <minutes>` goes on from there", execution.Count(c.Ran), execution.Count(c.Total()))
}

// adoptedNote says the record of p is what a killed run left (execution.Adopt).
func adoptedNote(p string, c execution.Counts) string {
	ran := fmt.Sprintf("%s of %s tests ran", execution.Count(c.Ran), execution.Count(c.Total()))
	if c.Pending == 0 {
		ran = "all " + execution.Count(c.Total()) + " of its tests ran"
	}
	return fmt.Sprintf("%s: its pytest-testmon record is now what a run that was killed left beside it (%s)", p, ran)
}

// partialWide is whether a partial record's tests not run yet are at least
// execution.EnvFailureMin and at least execution.WideShare of its tests: a
// run of them is about a first run, which no recorded duration estimates.
func partialWide(c execution.Counts) bool {
	return c.Pending >= execution.EnvFailureMin && float64(c.Pending) >= execution.WideShare*float64(c.Total())
}

// partialWhy is why the run of p is wide: its record is a cut run's
// (execution.Counts.Partial) and most of its tests never ran, which
// pytest-testmon would run whatever changed (T299).
func partialWhy(p string, c execution.Counts) string {
	return fmt.Sprintf("its pytest-testmon record is partial: a cut run kept the record of %s of %s tests, and pytest-testmon runs the %s it never ran whatever changed, which no recorded duration estimates (`jhon executions prime --timeout <minutes>` goes on from there; or the same run with `--timeout <minutes>`)",
		execution.Count(c.Ran), execution.Count(c.Total()), execution.Count(c.Pending))
}

// partialNote says, before a run of pytest-testmon over the project p, that
// its partial record makes it run the tests a cut run never ran (T299).
func partialNote(p string, c execution.Counts) string {
	return fmt.Sprintf("%s: its pytest-testmon record is partial (a cut run kept the record of %s of %s tests): pytest-testmon also runs the %s it never ran, whatever changed; a run that ends, or is cut again, keeps what it ran",
		p, execution.Count(c.Ran), execution.Count(c.Total()), execution.Count(c.Pending))
}
