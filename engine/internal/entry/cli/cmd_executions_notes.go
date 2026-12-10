package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

// testmonNotes say, for the projects pytest-testmon narrows, whose record is
// in states, which have a record that narrows this run, and, one by one with
// first's note (firstRunOf), which run all their tests because they have
// none, or one a crashed run left without fingerprints.
func testmonNotes(states map[string]string, projects []string, first map[string]string) []string {
	by := map[string][]string{}
	for _, p := range projects {
		by[states[p]] = append(by[states[p]], p)
	}
	var out []string
	for _, n := range []struct{ state, note string }{
		{execution.RecordUsable, "tests narrowed by pytest-testmon to those whose executed code changed: "},
		{execution.RecordNone, ""},
		{execution.RecordUnusable, ""},
		{newEnvironment, ""},
		{execution.RecordUnknown, "pytest-testmon's record could not be read (python3 is needed), so how far it narrows is unknown: "},
	} {
		if n.note == "" {
			for _, p := range by[n.state] {
				if first[p] != "" {
					out = append(out, first[p])
				}
			}
			continue
		}
		if len(by[n.state]) > 0 {
			out = append(out, n.note+strings.Join(by[n.state], ", "))
		}
	}
	return out
}

// firstRunOf is the first run of the project at projectPath under root,
// whose pytest-testmon record is in state (none or unusable): every test of
// it runs once (T255, L1723), and the note that says so, with how many test
// functions its test modules define (execution.CountTests) and, when long,
// its deadline.
func firstRunOf(root, projectPath, state string, long bool) (firstRunJSON, string) {
	tests, modules := execution.CountTests(root, projectPath)
	f := firstRunJSON{Record: state, Tests: tests, Modules: modules}
	count, deadline := "", ""
	if tests > 0 {
		count = fmt.Sprintf(" (%s in %s)", plural(tests, "test function"), plural(modules, "module"))
	}
	if long {
		f.DeadlineMinutes = execution.FirstRunMinutes
		deadline = fmt.Sprintf(", under the first-run deadline of %d min", execution.FirstRunMinutes)
	}
	if state == execution.RecordUnusable {
		return f, projectPath + ": pytest-testmon's record of it holds no file fingerprints (a run crashed while writing it), so all its tests run once" + count + " and repair it" + deadline + "; later runs are narrowed"
	}
	if state == newEnvironment {
		return f, projectPath + ": first run for this checkout's environment: " + newEnvironmentCause + ", so all its tests run once" + count + " and are recorded beside the other environments'" + deadline + "; later runs are narrowed"
	}
	return f, projectPath + ": pytest-testmon has no record of it yet, so all its tests run once" + count + " and become its record" + deadline + "; later runs are narrowed"
}

// newEnvironment is the state of a project whose pytest-testmon record holds
// tests of other environments only (execution.CurrentEnv, T336).
const newEnvironment = "new-environment"

// newEnvironmentSaid is what a run whole for a new environment is (T336 E5),
// and newEnvironmentCause why Jhon expects it before the run.
const (
	newEnvironmentSaid  = "first run for this checkout's environment: no compatible recorded environment was confirmed"
	newEnvironmentCause = "its packages differ from the ones the record knew (its uv.lock, .python-version or test command are new to the record)"
)

// newEnvironmentOf is firstRunOf for a checkout whose environment the record
// holds no test of (env.New): when a run pruned it, the note says so and why
// (T336), instead of a lock or a command new to the record.
func newEnvironmentOf(root, p string, env execution.Env, long bool) (firstRunJSON, string) {
	f, n := firstRunOf(root, p, newEnvironment, long)
	if env.Dropped != "" {
		n = strings.Replace(n, newEnvironmentCause, "its record was dropped, since "+env.Dropped, 1)
	} else if len(env.Known) > 0 {
		n = p + ": no matching checkout stamp; shared history contains " + listShort(env.Known) + ". At startup pytest-testmon narrows if the installed environment matches; otherwise it runs all collected tests."
	}
	return f, n
}

// newEnvironmentRan says, after the run, that p's run used an environment
// its record held no test of, which Jhon did not know before it.
func newEnvironmentRan(p string) string {
	return p + ": " + newEnvironmentSaid + ", so pytest-testmon ran all the tests it collected; they are recorded beside the other environments' and later runs are narrowed"
}

// siblingNote names the candidate before the plugin can check compatibility.
func siblingNote(p, env string) string {
	return p + ": this checkout has no tests of its own in pytest-testmon's record: candidate environment " + env + " was last used with the same uv.lock, .python-version and test command. To narrow from it, Python must match, both package lists must confirm matching versions for every shared package, and the record must identify which tests were skipped (even if none)."
}

// narrowedNote says, after the run, which environment p's run narrowed from,
// how their packages differ, and how many tests that one's runs skipped run
// here once.
func narrowedNote(p string, n execution.Narrowed) string {
	out := fmt.Sprintf("%s: narrowed from pytest-testmon environment %s (same uv.lock, .python-version and test command): %s present only here, %d only there, no version differs", p, n.From, plural(n.OnlyHere, "package"), n.OnlyThere)
	if n.Skipped > 0 {
		verb := "run"
		if n.Skipped == 1 {
			verb = "runs"
		}
		out += "; " + plural(n.Skipped, "test") + " the sibling skipped " + verb + " here once (skipped there for a missing package, a skip marker or any other reason)"
	}
	return out
}

// adoptedDefault says p's record from before environments were named (T336
// E7) is now the environment of the packages it recorded.
func adoptedDefault(p string) string {
	return p + ": its pytest-testmon record from before environments were named (`default`) is kept as the environment of the packages it recorded: a checkout with those packages narrows from it, one with other packages runs all its tests once, beside it"
}

// unreadNote says which test modules p's record named that the end of its
// run did not read (outside the project, not a regular file, or over the
// limit, T324), whose tests were not kept; "" when none.
func unreadNote(p string, private *execution.Private) string {
	if private == nil {
		return ""
	}
	n, first := private.Unread()
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%s: its pytest-testmon record named %s Jhon does not read (%s: outside the project, reached through a link, not a regular file, or over 1 MiB), so their tests were not kept and pytest-testmon runs them as new", p, plural(n, "test module"), first)
}

// plural is n things.
func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return strconv.Itoa(n) + " " + thing + "s"
}

// mostlyFailedNote says a project's pytest-testmon record marks most of its
// tests failed (execution.Reach.MostlyFailed), why, and how to drop it.
func mostlyFailedNote(p string, r execution.Reach) string {
	return fmt.Sprintf("%s: pytest-testmon's record marks %d of its %d tests failed, and pytest-testmon runs every failed test again whatever changed: a run while the test services were down (connection refused) leaves such a record; with them up, a run that ends repairs it, or %s drops it and the next run builds it again", p, r.Failed, r.Total, forgetLine(p))
}

// unheldWhy is why the run of the project at p is wide: its record holds no
// test of collected test modules that define at least
// execution.EnvFailureMin test functions and at least half the project's
// (execution.Unheld.Wide), with the commands that let it end once (T291,
// L70, L75).
func unheldWhy(p string, u execution.Unheld) string {
	return fmt.Sprintf("its pytest-testmon record holds tests of %d of the %d test modules pytest collects in it, and pytest-testmon would run every test of %d more (%s of its %d) whatever changed, which no recorded duration estimates: a run its deadline cuts writes no record, so every run would run them all again (the same run with `--timeout <minutes>` gives it the time to end once and complete the record; or %s drops it, and `jhon executions prime --timeout <minutes>` builds it whole)",
		u.Held, u.All, len(u.Modules), plural(u.Tests, "test function"), u.AllTests, forgetLine(p))
}

// forgetLine is `jhon executions forget <p>` for the project folder p,
// which the repository names: typed.Word's, literal in fish, bash, zsh and
// sh, or no line for a name that cannot be typed safely (T308, B1 of the
// round).
func forgetLine(p string) string {
	return typed.Code("jhon executions forget "+typed.Word(p), p)
}

// unheldNote says pytest-testmon runs whole the test modules of p its record
// holds no test of (execution.Unheld.Named), when they do not make the run
// wide or the run names its deadline.
func unheldNote(p string, u execution.Unheld) string {
	return fmt.Sprintf("%s: pytest-testmon also runs every test of the %s pytest collects that its record holds none of (%s; new to it, or never run to the end under it) whatever changed, which no recorded duration estimates; a run that ends and whose record is kept records them: %s",
		p, plural(len(u.Modules), "test module"), plural(u.Tests, "test function"), listShort(u.Modules))
}

// refusedNote says a project's run kept no pytest-testmon record, why being
// its failures the test environment's (execution.Watch.Refusal).
func refusedNote(p, why string) string {
	return p + ": the record pytest-testmon wrote in this run is not kept: " + why + ", which points at the test environment, not the change: are the test services (a database, a cache) up? The record stays as it was"
}
