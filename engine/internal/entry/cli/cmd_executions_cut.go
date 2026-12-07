package cli

import (
	"fmt"

	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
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

// workersKeptNone is what a cut run whose output w watched kept of the tests
// its pytest-xdist workers finished, when none: why, and what keeps them; ""
// for a run without workers, or that finished none.
func workersKeptNone(w *execution.Watch) string {
	workers, finished := w.Workers()
	if workers < 1 || finished == 0 {
		return ""
	}
	tests := "the tests that finished"
	if finished == 1 {
		tests = "the 1 test that finished"
	} else if finished > 1 {
		tests = "the " + execution.Count(finished) + " tests that finished"
	}
	return "kept none of " + tests + ": under pytest-xdist, pytest-testmon writes a worker's tests only every 250 of them or at the session's end; run it once to its end (`jhon executions prime --timeout <minutes>`), or make its first run serial (its command without `-n`)"
}

// adoptedNote says the record of p is what a killed run left (execution.Adopt).
func adoptedNote(p string, c execution.Counts) string {
	ran := fmt.Sprintf("%s of %s tests ran", execution.Count(c.Ran), execution.Count(c.Total()))
	if c.Pending == 0 {
		ran = "all " + execution.Count(c.Total()) + " of its tests ran"
	}
	return fmt.Sprintf("%s: its pytest-testmon record is now what a run that was killed left beside it (%s)", p, ran)
}

// plantedNote says the files beside p's record that no run of Jhon's made
// (links, or not regular files) are left as they are (T299 B4).
func plantedNote(p string, names []string) string {
	return fmt.Sprintf("%s: left as they are, never kept or swept: %s beside its pytest-testmon record, not a file a run of Jhon's made (a link, or not a regular file)", p, listShort(names))
}

// partialNote says, before a run of pytest-testmon over the project p, that
// its partial record makes it run the tests a cut run never ran (T299).
func partialNote(p string, c execution.Counts) string {
	return fmt.Sprintf("%s: its pytest-testmon record is partial (a cut run kept the record of %s of %s tests): pytest-testmon also runs the %s it never ran, whatever changed; a run that ends, or is cut again, keeps what it ran",
		p, execution.Count(c.Ran), execution.Count(c.Total()), execution.Count(c.Pending))
}
