package cli

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

const executionsPrimeUsage = "usage: jhon executions prime [--timeout <minutes>] [--root <project>]"

// runExecutionsPrime builds the pytest-testmon records a run narrows with
// (T133): `jhon executions prime [--timeout <minutes>]` runs, one after
// another, the whole test command of each uv-run pytest project whose record
// is missing or holds no fingerprints, collecting it (execution.Collect), a
// first run its deadline cut included, which `jhon executions run` does not
// try again; and for a project whose record a cut run kept
// (execution.Counts.Partial), the command under pytest-testmon on a private
// copy, which runs the tests the cut run never ran (and those a change since
// reaches): it goes on from the cut (T299). A run cut again keeps what it ran
// (execution.CutBuild, execution.Private.Cut) and says so. Its deadline is
// the first-run deadline (execution.FirstRunMinutes) unless --timeout names
// another (T255, L1725). A run whose failures are the test environment's
// (execution.Watch.Refusal) keeps no record. It belongs to no change and
// writes no execution record. Exit 0 when every missing or partial record
// was built whole or none was, 1 otherwise, 2 on a usage error, 128 + the
// signal when interrupted.
func runExecutionsPrime(argv []string) (int, error) {
	var rootArg, timeoutArg *string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if a != "--timeout" && a != "--root" || i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "-") && a != "--timeout" {
			fmt.Fprintln(wordsErr, executionsPrimeUsage)
			return 2, nil
		}
		i++
		v := argv[i]
		if a == "--root" {
			rootArg = &v
		} else {
			timeoutArg = &v
		}
	}
	minutes, ok := timeoutMinutes(timeoutArg, executionsPrimeUsage)
	if !ok {
		return 2, nil
	}
	if timeoutArg == nil {
		minutes = execution.FirstRunMinutes
	}
	root := discover.FindRoot(cwd())
	if rootArg != nil {
		root = project.Resolve(cwd(), *rootArg)
	}
	resolved, err := discover.ProjectsFor(root)
	if err != nil {
		return 1, err
	}
	top := vcs.GitTopLevel(root)
	// partial is a record a cut run kept, which this run goes on from.
	// stamp is what the checkout's environment is made of (T336).
	type build struct {
		project, command, data string
		partial                *execution.Counts
		notes                  []string
		stamp                  string
	}
	var builds []build
	var all []string
	for _, p := range resolved.Projects {
		all = append(all, p.Path)
		if p.Testability != discover.Testable() || p.Command == nil {
			continue
		}
		cov := execution.PytestCov(filepath.Join(root, p.Path))
		c, ok := execution.Collect(*p.Command, top, p.Path, cov)
		if !ok {
			continue
		}
		c, versionNote, err := execution.MatchTestmon(c, execution.TestmonReadable(top, p.Path))
		if err != nil {
			return 1, err
		}
		data := execution.TestmonData(top, p.Path)
		var notes []string
		if versionNote != "" {
			notes = append(notes, p.Path+": "+versionNote)
		}
		if kept, ok := execution.Adopt(data); ok {
			notes = append(notes, adoptedNote(p.Path, kept))
		}
		if names := execution.Planted(data); len(names) > 0 {
			notes = append(notes, plantedNote(p.Path, names))
		}
		stamp := execution.EnvStamp(root, top, p.Path, *p.Command)
		if needsFirstRun(execution.TestmonRecord(data)) {
			builds = append(builds, build{p.Path, c, data, nil, notes, stamp})
			continue
		}
		precise, _ := execution.Precise(*p.Command, top, p.Path, cov)
		precise, _, err = execution.MatchTestmon(precise, data)
		if err != nil {
			return 1, err
		}
		// An environment new to the record builds its part of it (T336).
		env := execution.CurrentEnv(data, stamp, top)
		if env.New {
			_, note := newEnvironmentOf(root, p.Path, env, false)
			builds = append(builds, build{p.Path, precise, data, &execution.Counts{}, append(notes, note), stamp})
			continue
		}
		if counts, ok := execution.TestmonCountsIn(data, env.Name); ok && counts.Partial() {
			notes = append(notes, fmt.Sprintf("%s: its pytest-testmon record is partial: a cut run kept the record of %s of %s tests; this run goes on from there: pytest-testmon runs the %s it never ran, and any test a change since reaches", p.Path, execution.Count(counts.Ran), execution.Count(counts.Total()), execution.Count(counts.Pending)))
			builds = append(builds, build{p.Path, precise, data, &counts, notes, stamp})
		}
	}
	if len(builds) == 0 {
		fmt.Fprintln(wordsOut, "jhon executions prime: every pytest project has its pytest-testmon record; nothing to build")
		return 0, nil
	}
	configSrc := ""
	if b, err := project.ReadLddConfig(root); err == nil {
		configSrc = b
	}
	groups, _ := exclusiveGroups(configSrc, all)
	// A first signal gives the running pytest its grace to end its session; a
	// second ends it at once.
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	built, timedOut := 0, false
	var mu sync.Mutex
	fmt.Fprintf(wordsOut, "jhon executions prime: each first run's deadline is %s min (--timeout sets another)\n", jscompat.NumberString(minutes))
	for _, b := range builds {
		// A project's exclusive groups hold against a run of its tests too.
		release, ok := execution.LockGroups(root, groups[b.project], nil, func(g string) {
			fmt.Fprint(wordsOut, shownf("... %s: waiting for executions_exclusive.%s, which another run holds\n", b.project, g))
		})
		if !ok {
			continue
		}
		for _, n := range b.notes {
			fmt.Fprintln(wordsOut, "... "+n)
		}
		command := b.command
		var private *execution.Private
		var hold []*os.File
		if b.partial != nil {
			c, err := execution.CheckOutIn(b.data, top, command)
			if err != nil {
				release()
				return 1, err
			}
			private, command = c, c.Command(command)
			hold = append(hold, c.Lock())
		} else {
			execution.StartBuild(b.data)
			if lock := execution.BuildLock(b.data); lock != nil {
				hold = append(hold, lock)
			}
		}
		fmt.Fprint(wordsOut, shownf("==> %s: %s\n", b.project, b.command))
		watch := execution.NewWatch()
		progress := execution.NewProgress()
		stopProgress := startProgress(progress, progressWriter(&mu, b.project, progress, true))
		r := execution.RunOne(command, filepath.Join(root, b.project), execution.Run{Stdout: os.Stdout, Deadline: execution.Deadline(minutes), Signals: sigs, Capture: watch, Progress: progress, Hold: hold})
		stopProgress()
		env := progress.Environment()
		cutShort := r.StartError == "" && (r.Interrupted != nil || r.Code == nil)
		var end firstEnd
		if private != nil {
			private.Observed(progress)
			switch {
			case cutShort:
				end.kept, end.cut, end.refused = private.Cut(watch)
			default:
				code := r.Code
				if r.StartError != "" {
					code = nil
				}
				var published bool
				published, end.refused = private.Finish(code, watch)
				if !published && end.refused == "" && code != nil && (*code == 0 || *code == 1) {
					end.why = "left no record that narrows"
				}
			}
		} else {
			end = firstRunEnd(b.data, r, minutes, watch)
		}
		if end.refused == "" {
			execution.Remember(b.data, b.stamp, top, env)
		}
		release()
		if n := unreadNote(b.project, private); n != "" {
			fmt.Fprint(wordsOut, "... "+n+"\n")
		}
		switch {
		case r.Interrupted != nil:
			sig := r.Interrupted.(syscall.Signal)
			what := ""
			if end.cut {
				what = "; " + b.project + ": " + keptWhat(end.kept)
			}
			fmt.Fprintf(wordsErr, "jhon executions prime: interrupted by %s%s; %d of %d record(s) built\n", jscompat.SignalName(sig), what, built, len(builds))
			return 128 + int(sig), nil
		case r.StartError != "":
			fmt.Fprint(wordsErr, shownf("jhon executions prime: could not start sh for %s: %s\n", b.project, r.StartError))
			return 2, nil
		case r.Code == nil:
			timedOut = true
			got := ""
			if progress := watch.Progress(); progress != "" {
				got = "; " + progress
			}
			if end.cut {
				fmt.Fprint(wordsOut, shownf("<== %s: timeout after %s min; its process group was killed; %s%s\n", b.project, jscompat.NumberString(minutes), keptWhat(end.kept), got))
				break
			}
			fmt.Fprint(wordsOut, shownf("<== %s: timeout after %s min; its process group was killed and no record was kept%s\n", b.project, jscompat.NumberString(minutes), got))
		case end.refused != "" && end.refused != watch.Refusal():
			fmt.Fprint(wordsOut, shownf("<== %s: exit %d; %s\n", b.project, *r.Code, end.refused))
		case end.refused != "":
			fmt.Fprint(wordsOut, shownf("<== %s: exit %d; no record was kept: %s, which points at the test environment, not the change: are the test services (a database, a cache) up?\n", b.project, *r.Code, end.refused))
		case end.why == "" && (*r.Code == 0 || *r.Code == 1):
			built++
			fmt.Fprint(wordsOut, shownf("<== %s: exit %d; its pytest-testmon record is kept\n", b.project, *r.Code))
		default:
			fmt.Fprint(wordsOut, shownf("<== %s: exit %d; no record was kept\n", b.project, *r.Code))
		}
	}
	again := ""
	if timedOut {
		again = "; run it again with a longer `--timeout <minutes>`"
	}
	fmt.Fprintf(wordsOut, "jhon executions prime: %d of %d record(s) built%s\n", built, len(builds), again)
	if built < len(builds) {
		return 1, nil
	}
	return 0, nil
}
