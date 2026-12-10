package cli

import (
	"cmp"
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/suitepriority"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/record/telemetry"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// The python3 that reads the pytest-testmon records outside the sandbox is
// the first on PATH outside every folder a sandboxed command may write
// (sandbox.TrustedProgram, as bubblewrap is found): the sandbox of the
// folder Jhon started in and of each project whose records it reads (tops,
// L364), found once a process for each set of them; none such reads every
// record as one python3 cannot read (T324).
func init() {
	execution.PythonFor = func(tops []string) string {
		var also []sandbox.Input
		for _, top := range tops {
			if filepath.IsAbs(top) {
				also = append(also, sandboxInputAt(top, top))
			}
		}
		file, _ := sandbox.TrustedProgram(sandbox.ThisHost(), sandboxInput(""), "python3", also...)
		return file
	}
}

// `jhon executions run [<change>] [--affected [<base>]] [--timeout <minutes>]
// [--dry-run] [--json] [--root <project>]`: with no change named, the one
// `jhon status` selects (its first line says which); run every
// selected project in R (the resolved projects whose testability is
// `testable`) through `sh -c` in its directory, projects in parallel up to
// --jobs, and record each exit code (internal/testrun/execution).
//
// The commands' output streams to the terminal (to stderr with --json, so
// stdout stays one JSON document) and is not captured. Scope is every
// project in R (`full`), or with --affected the projects changed since the
// base, the projects whose test modules name a changed file's path (not its
// bare name) or a changed document, plus their dependents; with no base, a
// unit's run, since the change's last passing run (execution.LastPassOf),
// else the commit its slice in progress started from (ldd.SliceBase).
// stdin is closed,
// so a command that waits for input fails instead of hanging. --dry-run shows what would run and runs and
// writes nothing. Exit 0 when every execution passed, 1 otherwise, 2 on a
// usage error or a run that could not start, 128 + the signal when interrupted.
//
// A completed run's last line (on stdout; on stderr with --json) is its status:
// `jhon executions: <pass|fail>, exit <code> (<n> of <m> passed; record <path>)`,
// so a pipe through tail, whose exit is tail's, still shows the result. When
// JHON_EXECUTIONS_REPORT names a file, the absolute path of every record the
// run writes is appended to it, for a job runner to read the result from the
// record (the shell's background jobs, lib/agents/background-tasks.ts); a member's
// run (--repo) appends the path, a tab and `repos.<name>`, the entry it
// wrote, and a run that writes no record (a dry run, a unit's run of
// nothing) appends nothing (T278).
//
// Configuration in openspec/config.yaml: executions_jobs, executions_exclusive,
// executions_inert, executions_always (below), and executions_data_access with
// executions_database_tests (ldd.DataReachNote; a slice commit's check,
// ldd.SliceCommitRefusal): a run whose change's slice touches a data-access
// path, and whose tests have no pytest-testmon record to show what reached it,
// says so in a note.
func init() { register("executions", runExecutions) }

const executionsUsage = "usage: jhon executions run [<change>] [--affected [<base-ref>]] [--red-case <node-id>] [--timeout <minutes>] [--jobs <n>] [--force] [--dry-run] [--json] [--root <project>] [--repo <name>]"

func runExecutions(argv []string) (int, error) {
	if err := execution.Vocabulary(); err != nil {
		return 1, err
	}
	// The run's watchdog, of this binary's, ends every running command's
	// group if this process dies (L144); started now, it is up before the
	// first command.
	if exe, err := os.Executable(); err == nil && (len(argv) == 0 || argv[0] != "verify" && argv[0] != "forget") {
		execution.StartWatchdog(exe, "executions", "watch")
	}
	if len(argv) > 0 && argv[0] == "verify" {
		return runExecutionsVerify(argv[1:])
	}
	if len(argv) > 0 && argv[0] == "prime" {
		return runExecutionsPrime(argv[1:])
	}
	if len(argv) > 0 && argv[0] == "forget" {
		return runExecutionsForget(argv[1:])
	}
	// unit is `--affected` with no base: the last argument, or before an option.
	json, dry, force, unit := false, false, false, false
	var rootArg, base, timeoutArg, jobsArg, repoArg *string
	var redCases []string
	var rest []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch a {
		case "--json":
			json = true
		case "--dry-run":
			dry = true
		case "--force":
			force = true
		case "--root", "--affected", "--timeout", "--jobs", "--repo", "--red-case":
			if a == "--affected" && (i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "-")) {
				unit = true
				continue
			}
			i++
			if i >= len(argv) || strings.HasPrefix(argv[i], "-") && a != "--timeout" {
				fmt.Fprintln(wordsErr, executionsUsage)
				return 2, nil
			}
			v := argv[i]
			switch a {
			case "--root":
				rootArg = &v
			case "--affected":
				base = &v
			case "--jobs":
				jobsArg = &v
			case "--repo":
				repoArg = &v
			case "--red-case":
				redCases = append(redCases, v)
			default:
				timeoutArg = &v
			}
		default:
			rest = append(rest, a)
		}
	}
	// With no change named, the run takes the change `jhon status` selects
	// on the branch (T146, L1211), a folderless one included.
	named := len(rest) == 2
	if len(rest) < 1 || len(rest) > 2 || rest[0] != "run" || named && strings.HasPrefix(rest[1], "-") {
		fmt.Fprintln(wordsErr, executionsUsage)
		return 2, nil
	}
	if len(redCases) > 0 && (base == nil || repoArg != nil) {
		fmt.Fprintln(wordsErr, "jhon executions: --red-case needs --affected <slice-base> and does not take --repo")
		return 2, nil
	}
	// A named base wins over a bare `--affected` beside it.
	unit = unit && base == nil
	minutes, ok := timeoutMinutes(timeoutArg, executionsUsage)
	if !ok {
		return 2, nil
	}
	root := discover.FindRoot(cwd())
	if rootArg != nil {
		root = project.Resolve(cwd(), *rootArg)
	}
	// A workspace member's run, recorded in the primary's record (T57 slice 6).
	if repoArg != nil {
		switch {
		case !named:
			fmt.Fprintln(wordsErr, "jhon executions: --repo needs the change named: jhon executions run <change> --repo <name>")
			return 2, nil
		case base != nil || unit || dry || jobsArg != nil:
			fmt.Fprintln(wordsErr, "jhon executions: --repo runs the member's whole test command: --affected, --dry-run and --jobs are not taken with it")
			return 2, nil
		}
		return runRepoExecutions(root, rest[1], *repoArg, minutes, json)
	}
	// How many projects run at once: --jobs, else the project's
	// executions_jobs (projects that share state, a test database, set 1),
	// else the CPUs, at most 4.
	jobs := min(runtime.NumCPU(), 4)
	configSrc := ""
	if b, err := project.ReadLddConfig(root); err == nil {
		configSrc = b
	}
	if v := contract.Scalar(configSrc, "executions_jobs"); jobsArg == nil && v != "" {
		jobsArg = &v
	}
	if jobsArg != nil {
		n, err := strconv.Atoi(*jobsArg)
		if err != nil || n < 1 {
			fmt.Fprintf(wordsErr, "jhon executions: --jobs (or executions_jobs) takes a positive whole number, not '%s'\n%s\n", *jobsArg, executionsUsage)
			return 2, nil
		}
		jobs = n
	}
	var change string
	if named {
		change = rest[1]
	} else {
		selected, line, ok := branchsChange(root)
		if !ok {
			fmt.Fprintln(wordsErr, line)
			return 2, nil
		}
		// The first line says which change runs; with --json, stdout stays
		// one JSON document and the line goes to stderr.
		if json {
			fmt.Fprintln(wordsErr, line)
		} else {
			fmt.Fprintln(wordsOut, line)
		}
		change = selected
	}
	// In a workspace member, the primary's change is recorded from the
	// primary (T328): the member's own run is named, unless the member
	// has that change itself (L289).
	if named {
		if primary, member, ok := primarysChange(root, change); ok {
			fmt.Fprint(wordsErr, shownf("jhon executions: %s is a change of the workspace's primary %s, and this is its member %s: %s, from %s; nothing was run or recorded\n", change, primary, member, ldd.MemberRunHint(change, member), primary))
			return 2, nil
		}
	}
	// A folderless change is named by its branch (ldd.FolderlessChange), so
	// that branch's name, slash and all, is taken as the change's name; a
	// name the branch's change ends with is refused with the name to use.
	folderless, branch := "", ""
	if !activeChange(root, change) {
		folderless, branch = ldd.FolderlessBranch(root)
	}
	if folderless != "" && change == branch {
		change = folderless
	} else if !activeChange(root, change) {
		fmt.Fprint(wordsErr, shownf("jhon executions: %s/ does not exist or is not an active change under %s\n", filepath.Join(execution.ChangesOf(root), change), root))
		if folderless != "" && strings.HasSuffix(folderless, "-"+change) {
			fmt.Fprint(wordsErr, shownf("jhon executions: branch %s names change %s: run %s\n", branch, folderless, typed.Code("jhon executions run "+typed.Change(folderless), folderless)))
		}
		// The branch would name a change that has no file of its own yet
		// (T84, L606): say so, and that its failing test starts it.
		if pending, pb := ldd.FolderlessPending(root); pending != "" && (change == pending || change == pb || strings.HasSuffix(pending, "-"+change)) {
			fmt.Fprintln(wordsErr, "jhon executions: "+ldd.FolderlessPendingNote(root))
		}
		return 2, nil
	}

	resolved, err := discover.ProjectsFor(root)
	if err != nil {
		return 1, err
	}
	// A project runs its test command when it is testable, then its code
	// checks (contracts/ldd.md, "Code checks"); one with neither is
	// not a candidate.
	// build is the pytest-testmon record a first run's command builds, or
	// "", and data the record a pytest-testmon command narrows with, which
	// it runs on a private copy of (execution.CheckOut). long is a run that
	// has to end once for the record to narrow (a first run, or one that
	// runs again the tests the record marks failed): with no --timeout, its
	// deadline is execution.FirstRunMinutes. notes are said before it starts.
	// stamp is what the checkout's environment is made of
	// (execution.EnvStamp), which remembers the environment its run used,
	// newEnv a run in an environment new to the record, said before it, and
	// siblings the environments of its stamp its run may narrow from
	// (execution.Env.From).
	type step struct {
		kind, command, build, data string
		long                       bool
		notes                      []string
		stamp                      string
		newEnv                     bool
		siblings                   []string
	}
	var testable, all []string
	steps := map[string][]step{}
	for _, p := range resolved.Projects {
		all = append(all, p.Path)
		if p.Testability == discover.Testable() && p.Command != nil {
			steps[p.Path] = append(steps[p.Path], step{kind: "", command: *p.Command})
		}
		for _, c := range p.Checks {
			steps[p.Path] = append(steps[p.Path], step{kind: c.Kind, command: c.Command})
		}
		if len(steps[p.Path]) > 0 {
			testable = append(testable, p.Path)
		}
	}
	label := func(p string, s step) string {
		if s.kind == "" {
			return p
		}
		return p + " (" + s.kind + ")"
	}
	scope, scopeReasons := execution.Full, []string{}
	selection := []execution.Selected{}
	for _, p := range testable {
		selection = append(selection, execution.Selected{Project: p, Reason: "full run"})
	}
	// executions_inert: changed files that are no test input.
	inert := contract.InlineList(contract.Scalar(configSrc, "executions_inert"))
	// executions_always: test modules a narrowed run still runs, such as a
	// test that lists every route of a service, which no change touches.
	always := contract.InlineList(contract.Scalar(configSrc, "executions_always"))
	top := vcs.GitTopLevel(root)
	exempt := execution.ChangeRecordPaths(root, change)
	workingTree := vcs.WorkingTree(root, exempt)
	// What an affected run measures from: the base it names, or for a unit's
	// run the change's last passing run, else the change's base. sinceShown
	// names it in a message, and nxBase is the commit `nx affected` takes.
	affected := base != nil || unit
	var changed []string
	since, sinceShown, nxBase := "", "", ""
	// affectedFrom is the commit a run with a base measured from, on record
	// so that a run that selects nothing is judged by where it measured
	// from (T278).
	affectedFrom := ""
	if affected {
		var outside []string
		msg := ""
		if unit {
			m, why := unitSince(root, top, change, workingTree)
			changed, outside, msg, since, sinceShown, nxBase = m.files, m.outside, m.errMsg, m.since, m.shown, m.commit
			scopeReasons = append(scopeReasons, why)
		} else {
			// A default ref's label (origin/main, main, …) is read by its full
			// name, as the change's base is (ldd.BaseRef, T318 A1): the run a
			// message names measures from the base Jhon read.
			ref := ldd.BaseRef(top, *base)
			changed, outside, msg = execution.ChangedSince(root, ref)
			// The full name only resolves: a message keeps the label typed (T318 B4).
			msg = strings.ReplaceAll(msg, "'"+ref+"'", "'"+*base+"'")
			sinceShown, nxBase = *base, ref
			if msg == "" {
				affectedFrom, _ = execution.MeasuredFrom(root, ref)
			}
		}
		if msg != "" {
			fmt.Fprintf(wordsErr, "jhon executions: %s; nothing was run or written\n", msg)
			return 2, nil
		}
		s, err := execution.SelectChanged(root, sinceShown, changed, outside, all, testable, inert)
		if err != nil {
			return 1, err
		}
		scope, selection, scopeReasons = s.Scope, s.Selected, append(scopeReasons, s.Reasons...)
		// A changed shared project that fills the selection with its
		// dependents is said, with the slice's base when the run measured
		// from further back (T253, L1721): never a base the given one
		// descends from, which would select more (L1728).
		for _, span := range dependentSpans(s.Selected) {
			n := fmt.Sprintf("%s, which changed since %s, brings %d projects into the selection only as its dependents (%s)", span.project, sinceShown, len(span.dependents), listShort(span.dependents))
			if base != nil {
				if start, ok := ldd.SliceBase(root, change); ok && !isAncestor(top, start, revParse(top, ldd.BaseRef(top, *base))) {
					n += "; a slice's run measures from the commit the slice started from: `--affected " + start[:min(12, len(start))] + "`"
				}
			}
			scopeReasons = append(scopeReasons, n)
		}
	}
	if len(redCases) > 0 {
		return runFocusedRed(root, change, affectedFrom, workingTree, configSrc, resolved, selection, all, changed, redCases, minutes, dry, json)
	}
	var plan, precise []string
	// testmon tracks Python files only; any other changed file (data, a
	// lockfile, configuration) would keep every selected project's tests whole.
	// Documentation is not one: the tests that name a changed document run
	// beside testmon's selection (execution.ProseReaders).
	var untracked string
	var vitest []string
	var changedPy, docs []string
	if affected {
		for _, f := range changed {
			if !layout.For(root).Ignored(f) && execution.Prose(f) && !execution.Inert(f, inert) {
				docs = append(docs, f)
			}
		}
		if i := slices.IndexFunc(changed, func(f string) bool {
			return !layout.For(root).Ignored(f) && !strings.HasSuffix(f, ".py") && !execution.Prose(f) && !execution.Inert(f, inert)
		}); i >= 0 {
			untracked = changed[i]
		}
		for _, f := range changed {
			if rel, err := filepath.Rel(top, filepath.Join(root, f)); err == nil && strings.HasSuffix(f, ".py") {
				changedPy = append(changedPy, rel)
			}
		}
	}
	// A wide run is one testmon would not narrow, or would narrow to at least
	// execution.WideShare of the project's test time, or past
	// execution.WideSeconds: about what the PR's CI runs whole anyway. It
	// runs here only the test modules the change touched, and leaves the rest
	// to the CI, whose green checks test the delivery. A narrowed run's
	// estimate is a note, for announcing when it should end.
	estimates := map[string]execution.Reach{}
	// judged is the files of each project's record that pytest-testmon will
	// judge for this tree (execution.TestmonJudged): what its estimate counts
	// (P40b E1).
	judged := map[string][]string{}
	// How each project's tests are narrowed, and an own run's module count.
	narrowed, modules := map[string]string{}, map[string]int{}
	// Each pytest project's record state, read once, and what a usable one
	// says the change reaches (execution.TestmonReach).
	states := map[string]string{}
	reaches := map[string]execution.Reach{}
	// partial is a project whose usable record holds no test of collected
	// test modules with at least half its test functions
	// (execution.Unheld.Wide), which pytest-testmon runs whole
	// whatever changed, and the run names no deadline: it runs as a wide one,
	// never its whole suite under a deadline that cuts it (T291, L70).
	partial := map[string]execution.Unheld{}
	// unheld is what a project's usable record holds no test of, when worth
	// saying (execution.Unheld.Named): a run of pytest-testmon over the whole
	// project runs those modules whole (unheldSaid).
	unheld := map[string]execution.Unheld{}
	// cutRec is a project whose usable record a cut run kept (T299,
	// execution.Counts.Partial): its run is never a wide one, under the run's
	// deadline: pytest-testmon runs every test the record holds as not run
	// yet, the ones it marks failed and those the change reaches, said before
	// it starts. Running more is the safe side (T291, L131 B1); a cut of this
	// run keeps what it ran too.
	cutRec := map[string]execution.Counts{}
	// firstRuns are the first runs' notes and their test counts.
	firstRuns := map[string]firstRunJSON{}
	firstNotes := map[string]string{}
	// explicit is a run that names its deadline: it binds every command.
	explicit := timeoutArg != nil
	// reads is the file each pytest project's record is read from: the
	// record a run uses (execution.TestmonData, which adopts a worktree's own
	// record from before), or in a dry run, which writes nothing, the one it
	// would read (execution.TestmonReadable) (T256).
	reads := map[string]string{}
	// envs is the pytest-testmon environment whose tests each project's
	// record is read for (execution.CurrentEnv): "" reads every test (T336).
	envs := map[string]string{}
	// estimateOf is what pytest-testmon would run of p's tests: the tests
	// whose fingerprints reference a file its record's versions differ from
	// the tree for, in the environment the run uses or the one its new
	// environment copies from, and the ones the record marks failed or holds
	// as not run yet (execution.TestmonJudged, TestmonReach). A change no
	// `git diff` names (a shared module another checkout recorded) selects
	// them all, and the change's own files are only the fallback for a record
	// python3 cannot read, said.
	estimateOf := func(p string, r execution.Reach) execution.Reach {
		files, ok := execution.TestmonJudged(top, reads[p], envs[p])
		if !ok {
			n := fmt.Sprintf("%s: pytest-testmon's record could not be read, so the estimate counts the changed Python files the change names, not the ones its record judges", p)
			scopeReasons = append(scopeReasons, n)
			return r
		}
		judged[p] = files
		if est, ok := execution.TestmonReach(reads[p], envs[p], files); ok {
			return est
		}
		return r
	}
	// wide is why the run of p is wide, "" when it is not; byReach is whether
	// its usable record says so, and so can still narrow the touched modules.
	wide := func(p string) (why string, byReach bool) {
		data := execution.TestmonPath(top, p)
		// No record, and the first run that builds one was cut: it is not run
		// again here, where it would be cut again.
		if why, cut := execution.FirstRunCut(data); cut && needsFirstRun(states[p]) {
			return "pytest-testmon has no record, since the first run that builds it " + why + " (`jhon executions prime --timeout <minutes>` builds it with a longer deadline)", false
		}
		if untracked != "" {
			return untracked + " changed, and pytest-testmon tracks Python files only", false
		}
		if _, ok := cutRec[p]; ok {
			if r, ok := reaches[p]; ok && r.Total > 0 {
				estimates[p] = estimateOf(p, r)
			}
			return "", false
		}
		if u, ok := partial[p]; ok {
			return unheldWhy(p, u), true
		}
		if r, ok := reaches[p]; ok && r.Total > 0 {
			if r.Wide() {
				return "the change reaches " + r.String(), true
			}
			estimates[p] = estimateOf(p, r)
		}
		return "", false
	}
	// failedOnly makes step i of p, a pytest-testmon run of the record at
	// data, one that runs again the tests the record marks failed when they
	// are all or most of what it selects: it gets the first-run deadline,
	// since pytest-testmon writes its record only at a run's end (T255, L1725).
	failedOnly := func(p string, i int) {
		r := reaches[p]
		if explicit || !r.OnlyFailed() && !r.MostlyFailed() {
			return
		}
		which := "every test pytest-testmon selects is one"
		if !r.OnlyFailed() {
			which = "most tests pytest-testmon selects are ones"
		}
		n := fmt.Sprintf("%s: %s its record marks failed (%d), so it runs under the first-run deadline of %d min: once it ends, the record narrows again", p, which, r.Failed, execution.FirstRunMinutes)
		steps[p][i].long = true
		steps[p][i].notes = append(steps[p][i].notes, n)
		scopeReasons = append(scopeReasons, n)
	}
	// unheldSaid says, before step i of p runs pytest-testmon over the whole
	// project, the test modules its record holds no test of, which it runs
	// whole (T291).
	unheldSaid := func(p string, i int) {
		if u, ok := unheld[p]; ok {
			n := unheldNote(p, u)
			steps[p][i].notes = append(steps[p][i].notes, n)
			scopeReasons = append(scopeReasons, n)
		}
		// A cut run's record: the tests it never ran run too (T299).
		if c, ok := cutRec[p]; ok {
			n := partialNote(p, c)
			steps[p][i].notes = append(steps[p][i].notes, n)
			scopeReasons = append(scopeReasons, n)
		}
	}
	for _, p := range testable {
		if !slices.ContainsFunc(selection, func(s execution.Selected) bool { return s.Project == p }) {
			continue
		}
		plan = append(plan, p)
		// An affected run narrows a project's tests to those its change reaches.
		for i, s := range steps[p] {
			if !affected || s.kind != "" {
				continue
			}
			// Nx narrows to the projects its own graph reaches from the change,
			// and Vitest, inside each, to the tests whose imports reach it.
			if c, ok := execution.NxAffected(s.command, nxBase); ok {
				if files, ok := execution.RelatedFiles(root, changed); ok && execution.VitestOnly(filepath.Join(root, p)) {
					c = execution.VitestRelated(c, files)
					vitest = append(vitest, p)
				}
				steps[p][i].command = c
				narrowed[p] = "related"
				continue
			}
			cov := execution.PytestCov(filepath.Join(root, p))
			c, ok := execution.Precise(s.command, top, p, cov)
			if !ok {
				continue
			}
			data, read := execution.TestmonPath(top, p), execution.TestmonReadable(top, p)
			c, versionNote, versionErr := execution.MatchTestmon(c, read)
			if versionErr != nil {
				return 1, versionErr
			}
			if !dry {
				data = execution.TestmonData(top, p)
				read = data
				// What a killed run left beside the record is kept when it is
				// worth more, and said (T299).
				if c, ok := execution.Adopt(data); ok {
					n := adoptedNote(p, c)
					steps[p][i].notes = append(steps[p][i].notes, n)
					scopeReasons = append(scopeReasons, n)
				}
				if names := execution.Planted(data); len(names) > 0 {
					scopeReasons = append(scopeReasons, plantedNote(p, names))
				}
			}
			if versionNote != "" {
				n := p + ": " + versionNote
				scopeReasons = append(scopeReasons, n)
				steps[p][i].notes = append(steps[p][i].notes, n)
			}
			reads[p] = read
			states[p] = execution.TestmonRecord(read)
			steps[p][i].data = data
			steps[p][i].stamp = execution.EnvStamp(root, top, p, s.command)
			if states[p] == execution.RecordUsable {
				env := execution.CurrentEnv(execution.TestmonPath(top, p), steps[p][i].stamp, top)
				// A checkout whose environment the record holds no test of
				// runs every test once, recorded beside the other
				// environments' (T336): as a first run, never a wide one.
				if _, cut := execution.FirstRunCut(data); env.New && !cut {
					steps[p][i].command, steps[p][i].newEnv, steps[p][i].long = c, true, !explicit
					states[p] = newEnvironment
					firstRuns[p], firstNotes[p] = newEnvironmentOf(root, p, env, !explicit)
					steps[p][i].notes = append(steps[p][i].notes, firstNotes[p])
					narrowed[p] = "testmon"
					precise = append(precise, p)
					continue
				}
				envs[p] = env.Name
				steps[p][i].siblings = env.From
				if env.Sibling {
					n := siblingNote(p, env.Name)
					steps[p][i].notes = append(steps[p][i].notes, n)
					scopeReasons = append(scopeReasons, n)
				}
				if c, ok := execution.TestmonCountsIn(read, env.Name); ok && c.Partial() {
					cutRec[p] = c
				}
				if r, ok := execution.TestmonReach(read, env.Name, changedPy); ok {
					reaches[p] = r
					// A record that marks most tests failed runs them all,
					// whatever changed (T255, L1725): said, with its cause and
					// the command that drops it.
					if r.MostlyFailed() {
						n := mostlyFailedNote(p, r)
						steps[p][i].notes = append(steps[p][i].notes, n)
						scopeReasons = append(scopeReasons, n)
					}
				}
				// Test modules the record holds no test of run whole, whatever
				// changed: said before the run, and most of the tests make it
				// a wide one unless the run names its deadline (T291).
				// A cut run's record holds every test it collected, run or
				// not: what it never ran is said by its counts (cutRec), not by
				// its modules.
				if _, isCut := cutRec[p]; !isCut {
					if u, ok := execution.TestmonUnheld(top, root, p, read, env.Name, testable, execution.OwnTests(root, p, changed)); ok && u.Named() {
						unheld[p] = u
						if u.Wide() && !explicit {
							partial[p] = u
						}
					}
				}
			}
			// Narrowing starts with a record: with none, or one that holds no
			// fingerprints, the whole command runs once, collecting it.
			if _, cut := execution.FirstRunCut(data); needsFirstRun(states[p]) && !cut {
				collect, _ := execution.Collect(s.command, top, p, cov)
				steps[p][i].command, _, versionErr = execution.MatchTestmon(collect, read)
				if versionErr != nil {
					return 1, versionErr
				}
				steps[p][i].build, steps[p][i].data = data, ""
				steps[p][i].long = !explicit
				firstRuns[p], firstNotes[p] = firstRunOf(root, p, states[p], !explicit)
				steps[p][i].notes = append(steps[p][i].notes, firstNotes[p])
				precise = append(precise, p)
				continue
			}
			readers := execution.ProseReaders(root, p, docs, all, testable)
			if why, byReach := wide(p); why != "" {
				touch := execution.OwnTests(root, p, changed)
				own := slices.Clone(touch)
				for _, r := range readers {
					if !slices.Contains(own, r) {
						own = append(own, r)
					}
				}
				kept := execution.AlwaysTests(root, p, always, own)
				ran := "only the " + strconv.Itoa(len(own)) + " test module(s) the change touched run here"
				if len(kept) > 0 {
					ran = "only the " + strconv.Itoa(len(own)) + " test module(s) the change touched and the " + strconv.Itoa(len(kept)) + " executions_always declares run here"
				}
				// With a usable record whose reach made the run wide, the
				// touched modules it holds tests of run under pytest-testmon,
				// which keeps only their tests it marks affected (T145, L1174
				// E1); a document's readers and executions_always, touched or
				// not (T145c H2), run whole.
				var held []string
				if byReach {
					var unheld []string
					var read bool
					held, unheld, read = heldModules(top, root, p, reads[p], envs[p], touch, slices.Concat(readers, execution.AlwaysTests(root, p, always, nil)))
					if len(held) > 0 {
						ran += "; pytest-testmon narrows " + strconv.Itoa(len(held)) + " of them to the tests its record marks affected: " + listShort(held)
					}
					switch {
					case len(unheld) > 0 && !read:
						ran += "; the testmon record could not be read, so " + strconv.Itoa(len(unheld)) + " of them " + runs(len(unheld)) + " whole: " + listShort(unheld)
					case len(unheld) > 0:
						ran += "; " + strconv.Itoa(len(unheld)) + " its record holds no test of (new, or unknown to it) " + runs(len(unheld)) + " whole: " + listShort(unheld)
					}
				}
				own = append(own, kept...)
				whole := slices.DeleteFunc(slices.Clone(own), func(m string) bool { return slices.Contains(held, m) })
				steps[p][i].command = execution.OwnTestsCommand(s.command, whole, cov)
				// A cut run's record (a file pytest-testmon does not track
				// changed): the touched modules run whole, and pytest-testmon
				// runs every test the record holds as not run yet besides.
				if _, isCut := cutRec[p]; isCut {
					steps[p][i].command = c
					if len(own) > 0 {
						steps[p][i].command = execution.BothCommand(execution.OwnTestsCommand(s.command, own, cov), c)
					}
					narrowed[p], modules[p] = "testmon", len(own)
					precise = append(precise, p)
					failedOnly(p, i)
					unheldSaid(p, i)
					scopeReasons = append(scopeReasons, fmt.Sprintf("%s: %s; the %d test module(s) the change touched run whole, and pytest-testmon runs the rest of what the record calls for", p, why, len(own)))
					continue
				}
				// Both parts run, the narrowed one even when the whole one
				// fails, so the failures of both are reported in one pass
				// (T145c H1).
				if len(held) > 0 {
					narrow := execution.TestmonModulesCommand(c, held)
					if len(whole) > 0 {
						narrow = execution.BothCommand(steps[p][i].command, narrow)
					}
					steps[p][i].command = narrow
				}
				narrowed[p], modules[p] = "own", len(own)
				if len(own) == 0 {
					steps[p][i].command = ""
					ran = "no test module of it changed, so none runs here"
					// A slice's close trusts pytest-testmon (L1011): a wide run
					// with a usable record and no module to run runs what the
					// record holds stale, which may be nothing, and is then an
					// execution on record. A unit's run never runs half the suite.
					// With a record that holds most of its tests none, that run
					// is about the whole suite (partial): a run from a base runs
					// it under the first-run deadline, so it ends once and
					// completes the record, never an empty run that passes (T336
					// E5); a unit's run runs none of it, and its note says why
					// and what to run.
					_, half := partial[p]
					if !unit && states[p] == execution.RecordUsable {
						steps[p][i].command = c
						ran = "no test module of it changed, so pytest-testmon runs what its record holds stale"
						if half {
							steps[p][i].long = true
							ran = fmt.Sprintf("no test module of it changed, so pytest-testmon runs what its record holds stale and every test of the modules it holds none of, under the first-run deadline of %d min, once, to complete the record", execution.FirstRunMinutes)
						}
						narrowed[p], modules[p] = "testmon", 0
						precise = append(precise, p)
						failedOnly(p, i)
						if !half {
							unheldSaid(p, i)
						}
					}
				}
				scopeReasons = append(scopeReasons, fmt.Sprintf("%s: %s; %s, and the rest is left to the PR's CI, whose green checks test the delivery", p, why, ran))
				continue
			}
			// The readers run first: testmon's run may select no test at all.
			if len(readers) > 0 {
				c = execution.OwnTestsCommand(s.command, readers, cov) + " && " + c
				scopeReasons = append(scopeReasons, fmt.Sprintf("%s: %d test module(s) name a changed document, and run beside testmon's selection", p, len(readers)))
			}
			steps[p][i].command = c
			narrowed[p] = "testmon"
			precise = append(precise, p)
			// A run estimated past ten minutes says so before it starts, with
			// the files that select its tests and never blocking it (P40b E2).
			if r, ok := estimates[p]; ok && r.Long() {
				reachers, _ := execution.TestmonReachers(reads[p], envs[p], judged[p])
				n := p + ": " + r.LongRun(reachers)
				steps[p][i].notes = append(steps[p][i].notes, n)
				scopeReasons = append(scopeReasons, n)
			}
			failedOnly(p, i)
			unheldSaid(p, i)
		}
		steps[p] = slices.DeleteFunc(steps[p], func(s step) bool { return s.command == "" })
		if len(steps[p]) == 0 {
			plan = plan[:len(plan)-1]
		}
	}
	recordPath := execution.RecordShown(root, change)
	// A command that passed in the last run on these same bytes is reused:
	// running it again could only repeat the pass. --force runs it anyway. A
	// first run is never reused: it is run for the record it builds.
	passes := map[string]execution.Execution{}
	if !force {
		passes = execution.PassesOn(root, change, workingTree)
	}
	pending := execution.PendingFocusedRed(root, change, affectedFrom)
	for _, red := range pending {
		for _, test := range red.Tests {
			for _, s := range steps[test.Project] {
				if s.kind == "" {
					delete(passes, execution.Key(test.Project, s.kind, s.command))
				}
			}
		}
	}
	reusable := func(p string, s step) bool {
		_, ok := passes[execution.Key(p, s.kind, s.command)]
		return ok && s.build == ""
	}
	// Progress and notes go where they cannot corrupt a JSON document.
	// Each is one line: a value in it shows escaped (typed.Shown, T317).
	say := func(line string) {
		if json {
			fmt.Fprintln(wordsErr, typed.Shown(line))
		} else {
			fmt.Fprintln(wordsOut, typed.Shown(line))
		}
	}
	notes := append(append([]string{}, resolved.Notes...), scopeReasons...)
	if n := len(passes); n > 0 {
		notes = append(notes, fmt.Sprintf("commands that passed on this same working tree in the last run are reused, not run again (up to %d); --force runs them", n))
	}
	groups, groupNotes := exclusiveGroups(configSrc, all)
	notes = append(notes, groupNotes...)
	if len(vitest) > 0 {
		notes = append(notes, "tests narrowed by vitest --related, inside each project nx affected selects, to those whose imports reach a changed file or its component: "+strings.Join(vitest, ", "))
	}
	if len(precise) > 0 {
		notes = append(notes, testmonNotes(states, precise, firstNotes)...)
	}
	for _, p := range precise {
		if r, ok := estimates[p]; ok {
			notes = append(notes, fmt.Sprintf("%s: pytest-testmon would run %s", p, r.Selection()))
		}
	}
	if n := lastRuns(root, plan); n != "" {
		notes = append(notes, n)
	}
	var unknown []string
	for _, p := range resolved.Projects {
		if p.Testability == discover.Unknown() {
			unknown = append(unknown, p.Path)
		}
	}
	if len(unknown) > 0 {
		notes = append(notes, fmt.Sprintf("not run, %s: %s", discover.Unknown(), strings.Join(unknown, ", ")))
	}
	// A unit's run with nothing to run leaves the record of the last run as it
	// is: on the tree a wide run passed on, it would otherwise replace the
	// record a slice's close and a delivery read with an empty one.
	keep := unit && len(plan) == 0 && project.Exists(execution.RecordFile(root, change))
	if keep {
		notes = append(notes, "no project selected; the record is left as the last run wrote it")
	} else if len(plan) == 0 {
		notes = append(notes, "no project selected; the record holds no execution")
	}
	affectedSince := ""
	if affected {
		affectedSince = " (affected since " + sinceShown + ")"
	}
	// deadlineOf is a command's deadline: the first-run deadline for one that
	// has to end once (step.long), unless the run names its own.
	deadlineOf := func(long bool) float64 {
		if long && !explicit {
			return execution.FirstRunMinutes
		}
		return minutes
	}

	if dry {
		if json {
			out := dryRun{true, recordPath, scope, base, selection, minutes, []planned{}, []projectPlan{}, notes, unit, since}
			for _, p := range plan {
				pp := projectPlan{Project: p, Checks: []string{}, Reused: true}
				for _, s := range steps[p] {
					step := planned{p, s.kind, s.command, p, reusable(p, s), 0}
					if m := deadlineOf(s.long); m != minutes {
						step.TimeoutMinutes = m
					}
					out.Plan = append(out.Plan, step)
					pp.Reused = pp.Reused && reusable(p, s)
					if s.kind != "" {
						pp.Checks = append(pp.Checks, s.kind)
						continue
					}
					pp.Tests = cmp.Or(narrowed[p], "whole")
					pp.Modules = modules[p]
					if r, ok := estimates[p]; ok {
						pp.Estimate = &reachJSON{r.Selects, r.Total, r.SelectSeconds, r.AllTime}
					}
					if ms, ok := execution.LastTestRun(root, p); ok {
						pp.LastSeconds = float64(ms) / 1000
					}
					if f, ok := firstRuns[p]; ok {
						pp.FirstRun = &f
					}
					if r, ok := reaches[p]; ok && r.Failed > 0 {
						pp.FailedMarks = &failedMarksJSON{r.Failed, r.Total}
					}
				}
				if pp.Tests == "" && narrowed[p] == "own" {
					pp.Tests = "none" // no test module of it changed: the PR's CI runs them
				}
				out.Projects = append(out.Projects, pp)
			}
			// A selected project left with nothing to run here is listed too:
			// its tests are the PR's CI's.
			for _, s := range selection {
				if !slices.Contains(plan, s.Project) && narrowed[s.Project] == "own" {
					out.Projects = append(out.Projects, projectPlan{Project: s.Project, Tests: "none", Checks: []string{}})
				}
			}
			return 0, printJSON(out)
		}
		lines := []string{fmt.Sprintf("scope  %s%s, deadline %s min per command, %d project(s) at a time", scope, affectedSince, jscompat.NumberString(minutes), jobs)}
		for _, p := range plan {
			reason := "undefined"
			if i := slices.IndexFunc(selection, func(s execution.Selected) bool { return s.Project == p }); i >= 0 {
				reason = selection[i].Reason
			}
			for _, s := range steps[p] {
				verb := "would run"
				if reusable(p, s) {
					verb = "would reuse"
				}
				deadline := ""
				if m := deadlineOf(s.long); m != minutes {
					deadline = "; deadline " + jscompat.NumberString(m) + " min"
				}
				lines = append(lines, fmt.Sprintf("%s  %s: %s  (cwd %s; %s%s)", verb, label(p, s), dryRunLine(s.command), filepath.Join(root, p), reason, deadline))
			}
		}
		lines = append(lines, "would write  "+recordPath)
		for _, n := range notes {
			lines = append(lines, "note  "+n)
		}
		lines = append(lines, "dry run: nothing was run and nothing was written")
		fmt.Fprintln(wordsOut, shownLines(lines))
		return 0, nil
	}

	// Outside a git repository the candidate is unknown; that never refuses a
	// run, it only leaves delivery without an identity to match.
	record := &execution.Record{
		Schema: execution.Schema(), Timestamp: now(), Scope: scope, Base: base, ScopeReasons: scopeReasons,
		Selection: selection, TimeoutMinutes: minutes, CandidateFields: execution.Fields(vcs.CandidateOf(root, exempt)), WorkingTree: workingTree,
		Executions: []execution.Execution{}, History: execution.HistoryOf(root, change),
		LightVerify: execution.LightVerifyOf(root, change),
		Unit:        unit, Since: since, AffectedFrom: affectedFrom, LastPass: execution.LastPassOf(root, change),
		TurnedGreen: execution.TurnedGreenOf(root, change),
	}
	// A full run with no project to run says why in its record (T316): the
	// unknown projects that left it nothing, or that discovery found no
	// project with tests here, with the change's base read the same way;
	// delivery takes the latter as the tested tree when the base had none
	// either (ldd.NoTestableProject).
	if !affected && len(testable) == 0 {
		if len(unknown) > 0 {
			record.UnknownProjects = unknown
		} else if len(discover.Runnable(resolved)) == 0 {
			if hidden := ldd.SparseHides(root); hidden != "" {
				notes = append(notes, hidden)
			} else {
				record.NoTestableProject = ldd.NoTestableAt(root, discover.Exempts(resolved))
				notes = append(notes, ldd.NoTestableSaid(root, record.NoTestableProject))
			}
		}
	}
	abs := execution.RecordFile(root, change)
	// A folderless change's record directory is made with its first run.
	if err := os.MkdirAll(filepath.Dir(abs), 0o777); err != nil {
		return 1, err
	}
	// A signal from here on is the run's to handle: it stops the running
	// project, writes the partial record, and exits. One that arrives between
	// projects is handled while the next one runs, as node handles it at its
	// next wait; one after the last project is ignored.
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	// The first signal stops every running project and starts no other; each
	// running project's group has its grace to end (pytest under Jhon's
	// plugin ends its session, up to 30 s). A second one ends them at once.
	stop, again := make(chan struct{}), make(chan struct{})
	var stopSig os.Signal
	go func() {
		stopSig = <-sigs
		close(stop)
		<-sigs
		close(again)
	}()
	stopped := func() bool {
		select {
		case <-stop:
			return true
		default:
			return false
		}
	}

	priority := new(suitepriority.Policy)
	stdout := os.Stdout
	if json {
		stdout = os.Stderr
	}
	// One project's commands run in order; projects run in parallel, up to
	// jobs at a time. In parallel a project's output is held in a file and
	// printed whole when it finishes, so outputs never interleave. The file
	// is unlinked as soon as it is made and read through its descriptor, so
	// a run killed mid-way leaves nothing in TMPDIR (T267). With one project
	// planned nothing runs beside it: its output streams as it comes, never
	// held for an hour (T299, L116). Progress lines are never held.
	var mu sync.Mutex
	done := make([][]execution.Execution, len(plan))
	var startErr string
	write := func() error {
		record.Executions = slices.Concat(done...)
		record.Timestamp = now()
		record.Repos = execution.ReposOf(root, change)
		if keep {
			return nil
		}
		return execution.WriteRecord(abs, record)
	}
	var writeErr error
	// runNotes are what the run learned while it ran: a record it did not
	// keep, a run its deadline cut.
	var runNotes []string
	runProject := func(i int, p string) {
		out, held := stdout, (*os.File)(nil)
		if jobs > 1 && len(plan) > 1 {
			if f, err := os.CreateTemp("", "jhon-executions-"); err == nil {
				os.Remove(f.Name())
				out, held = f, f
				defer f.Close()
			}
		}
		// lines are what a held project printed: Jhon's lines (said in its
		// words), and the commands' own output between them, printed as the
		// commands wrote it, as a streamed project's is (T317).
		var lines []heldLine
		show := func(line string) {
			if held == nil {
				say(line)
				return
			}
			held.Seek(0, 0)
			if b, err := io.ReadAll(held); err == nil && len(b) > 0 {
				lines = append(lines, heldLine{strings.TrimSuffix(string(b), "\n"), true})
				held.Truncate(0)
				held.Seek(0, 0)
			}
			lines = append(lines, heldLine{line, false})
		}
		var errOut *os.File
		if held != nil {
			errOut = held
		}
		defer func() {
			if held != nil {
				mu.Lock()
				for _, l := range lines {
					if l.theirs {
						fmt.Fprintln(stdout, l.text)
					} else {
						say(l.text)
					}
				}
				if len(lines) == 0 {
					say("")
				}
				mu.Unlock()
			}
		}()
		// The project's exclusive groups hold across runs too.
		release, ok := execution.LockGroups(root, groups[p], stop, func(g string) {
			mu.Lock()
			say(fmt.Sprintf("... %s: waiting for executions_exclusive.%s, which another run holds", p, g))
			mu.Unlock()
		})
		if !ok {
			return
		}
		defer release()
		for _, s := range steps[p] {
			if stopped() {
				return
			}
			if prev, ok := passes[execution.Key(p, s.kind, s.command)]; ok && s.build == "" {
				show(fmt.Sprintf("==> %s: %s  (reused: it passed on this same working tree in the last run)", label(p, s), s.command))
				mu.Lock()
				done[i] = append(done[i], execution.Execution{Project: p, Kind: s.kind, Command: s.command, Cwd: p,
					ExitCode: prev.ExitCode, Status: execution.Pass, Reused: true})
				if err := write(); err != nil && writeErr == nil {
					writeErr = err
				}
				mu.Unlock()
				continue
			}
			for _, n := range s.notes {
				show("... " + n)
			}
			show(fmt.Sprintf("==> %s: %s", label(p, s), s.command))
			started := time.Now()
			stepMinutes := deadlineOf(s.long)
			sig := make(chan os.Signal, 2)
			finished := make(chan struct{})
			go func() {
				select {
				case <-stop:
					sig <- stopSig
				case <-finished:
					return
				}
				select {
				case <-again:
					sig <- stopSig
				case <-finished:
				}
			}()
			tail := &execution.Tail{}
			watch := execution.NewWatch()
			var hold []*os.File
			if s.build != "" {
				execution.StartBuild(s.build)
				if lock := execution.BuildLock(s.build); lock != nil {
					hold = append(hold, lock)
				}
			}
			// A pytest-testmon run writes a private copy of the shared record,
			// which replaces it only when pytest ran to its end (T255), or,
			// going on from a cut run's record, when it was cut too (T299).
			command := s.command
			var private *execution.Private
			if s.data != "" && strings.Contains(command, "TESTMON_DATAFILE=") {
				c, err := execution.CheckOutIn(s.data, top, command)
				if err != nil {
					close(finished)
					mu.Lock()
					startErr = fmt.Sprintf("%s: could not create private pytest-testmon copy: %v", p, err)
					mu.Unlock()
					return
				}
				private, command = c, c.Command(command)
				hold = append(hold, c.Lock())
			}
			progress := execution.NewProgress()
			stopProgress := startProgress(progress, progressWriter(&mu, label(p, s), progress, held == nil))
			r := execution.RunOne(command, filepath.Join(root, p), execution.Run{Priority: priority, Stdout: out, Stderr: errOut, Deadline: execution.Deadline(stepMinutes), Signals: sig, Capture: io.MultiWriter(tail, watch), Progress: progress, Hold: hold, Siblings: s.siblings})
			stopProgress()
			close(finished)
			// The environment the run used, as Jhon's plugin said it: what is
			// kept of the run is that environment's, and the next run of a
			// checkout like this one reads its tests (T336).
			env := progress.Environment()
			if private != nil {
				private.Observed(progress)
			}
			// A run that narrowed from another environment's tests is not new.
			narrowedFrom := progress.NarrowedFrom()
			newEnv := private != nil && private.NewEnvironment() && narrowedFrom.From == ""
			// A run its deadline or a signal cut keeps what pytest-testmon
			// recorded of it when that is worth keeping (T299).
			cutShort := r.StartError == "" && (r.Interrupted != nil || r.Code == nil)
			how := "cut at its " + jscompat.NumberString(stepMinutes) + " min deadline"
			if r.Interrupted != nil {
				how = "interrupted by " + jscompat.SignalName(r.Interrupted.(syscall.Signal))
			}
			keptNote := ""
			refused := ""
			// A cut run of an environment new to the record that kept none of
			// what its pytest-xdist workers finished ran no test it records.
			lost := false
			if private != nil {
				if cutShort {
					if c, ok, why := private.Cut(watch); ok {
						keptNote = cutKept(p, how, c)
					} else if n := workersKeptNone(watch); why == "" && newEnv && n != "" {
						keptNote, lost = p+": "+how+"; "+n, true
					} else {
						refused = why
					}
				} else {
					code := r.Code
					if r.StartError != "" {
						code = nil
					}
					_, refused = private.Finish(code, watch)
				}
			}
			// A first run's file is the record when pytest ran to its end, or
			// what it holds of a run that was cut (T299).
			if s.build != "" {
				end := firstRunEnd(s.build, r, stepMinutes, watch)
				refused = end.refused
				if end.why != "" {
					show(fmt.Sprintf("... %s: the first run under pytest-testmon %s, so no record was kept and later runs run only the test modules the change touched; `jhon executions prime --timeout <minutes>` builds it with a longer deadline", p, end.why))
				}
				if cutShort && r.Interrupted == nil {
					how = "the first run under pytest-testmon hit its " + jscompat.NumberString(stepMinutes) + " min deadline"
				}
				if end.cut {
					keptNote = cutKept(p, how, end.kept)
				} else if n := workersKeptNone(watch); cutShort && end.refused == "" && n != "" {
					keptNote = p + ": " + how + "; " + n
				}
			}
			// Remembered once what the run kept is: its pruning judged this
			// checkout's last use by the memory before it.
			if s.stamp != "" && refused == "" {
				execution.Remember(cmp.Or(s.data, s.build), s.stamp, top, env)
			}
			if newEnv && !s.newEnv && !lost {
				keptNote = strings.TrimPrefix(keptNote+"; ", "; ") + newEnvironmentRan(p)
			}
			if narrowedFrom.From != "" {
				keptNote = strings.TrimPrefix(keptNote+"; ", "; ") + narrowedNote(p, narrowedFrom)
			}
			if private != nil && private.Adopted() {
				keptNote = strings.TrimPrefix(keptNote+"; ", "; ") + adoptedDefault(p)
			}
			if n := unreadNote(p, private); n != "" {
				keptNote = strings.TrimPrefix(keptNote+"; ", "; ") + n
			}
			if keptNote != "" {
				show("... " + keptNote)
				mu.Lock()
				runNotes = append(runNotes, keptNote)
				mu.Unlock()
			}
			if refused != "" {
				n := p + ": " + refused
				if refused == watch.Refusal() {
					n = refusedNote(p, refused)
				}
				show("... " + n)
				mu.Lock()
				runNotes = append(runNotes, n)
				mu.Unlock()
			}
			if r.Interrupted != nil {
				return
			}
			if r.StartError != "" {
				mu.Lock()
				startErr = fmt.Sprintf("could not start sh for %s: %s", label(p, s), r.StartError)
				mu.Unlock()
				return
			}
			status := execution.Timeout
			switch {
			case r.Code == nil:
				got := ""
				if progress := watch.Progress(); progress != "" {
					got = "; " + progress
				}
				show(fmt.Sprintf("<== %s: timeout after %s min; its process group was killed%s", label(p, s), jscompat.NumberString(stepMinutes), got))
				// pytest-testmon writes its record at a run's end: a run cut
				// every time never narrows the next one (T255, L1725); one that
				// went on from a cut run's record kept what it ran (keptNote).
				if private != nil && keptNote == "" {
					after := ""
					if progress := watch.Progress(); progress != "" {
						after = " after " + progress
					}
					mu.Lock()
					runNotes = append(runNotes, fmt.Sprintf("%s: cut at its %s min deadline%s: pytest-testmon writes its record only at a run's end, so the next run selects the same tests again; give it a longer --timeout <minutes>", p, jscompat.NumberString(stepMinutes), after))
					mu.Unlock()
				}
			case *r.Code == 0:
				status = execution.Pass
			default:
				status = execution.Fail
			}
			if r.Code != nil {
				show(fmt.Sprintf("<== %s: exit %d", label(p, s), *r.Code))
			}
			mu.Lock()
			e := execution.Execution{Project: p, Kind: s.kind, Command: s.command, Cwd: p,
				ExitCode: r.Code, Status: status, DurationMs: time.Since(started).Milliseconds(), TestmonEnvironment: env}
			if status != execution.Pass {
				e.OutputTail = tail.String()
				e.FailedTests = execution.FailedTests(e.OutputTail)
			}
			done[i] = append(done[i], e)
			if err := write(); err != nil && writeErr == nil {
				writeErr = err
			}
			failedStart := startErr != ""
			mu.Unlock()
			if failedStart {
				return
			}
		}
	}
	// The next project to start is the first in plan order with a free slot
	// and none of its exclusive groups running; otherwise wait for one to end.
	var wg sync.WaitGroup
	busy := map[string]bool{}
	started := make([]bool, len(plan))
	ended := make(chan int, len(plan))
	running := 0
	for left := len(plan); left > 0; {
		mu.Lock()
		halt := startErr != ""
		mu.Unlock()
		if halt || stopped() {
			break
		}
		next := -1
		for i, p := range plan {
			if running < jobs && !started[i] && !slices.ContainsFunc(groups[p], func(g string) bool { return busy[g] }) {
				next = i
				break
			}
		}
		if next < 0 {
			for _, g := range groups[plan[<-ended]] {
				busy[g] = false
			}
			running--
			continue
		}
		started[next], running, left = true, running+1, left-1
		for _, g := range groups[plan[next]] {
			busy[g] = true
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { ended <- next }()
			runProject(next, plan[next])
		}()
	}
	wg.Wait()
	notes = append(notes, runNotes...)
	if writeErr != nil {
		return 1, writeErr
	}
	if stopped() {
		if err := write(); err != nil {
			return 1, err
		}
		reportRecord(abs)
		sig := stopSig.(syscall.Signal)
		fmt.Fprint(wordsErr, shownf("jhon executions: interrupted by %s; the partial record %s holds %d execution(s)\n", jscompat.SignalName(sig), recordPath, len(record.Executions)))
		return 128 + int(sig), nil
	}
	if startErr != "" {
		fmt.Fprintf(wordsErr, "jhon executions: %s; the record holds the executions before it\n", startErr)
		if err := write(); err != nil {
			return 1, err
		}
		reportRecord(abs)
		return 2, nil
	}

	after := execution.Fields(vcs.CandidateOf(root, exempt))
	record.After = &after
	// The working tree is read again, as at the start: a run that started on
	// uncommitted work and saw a file change, appear or go while it ran did
	// not test one tree, however clean or dirty both ends are (T146d).
	record.AfterWorkingTree = vcs.WorkingTree(root, exempt)
	record.Dirty = after.CandidateCommit != record.CandidateCommit || after.CandidateTree != record.CandidateTree ||
		after.WorkingTreeClean != record.WorkingTreeClean || record.AfterWorkingTree != record.WorkingTree
	record.Complete = true
	record.Timestamp = now()
	execution.IncludeFocusedRed(record, pending)
	// A test turned green by editing only its test is marked, never refused
	// (T137): verify and the Prism facets are launched with it to judge.
	for _, m := range execution.MarkTurnedGreen(root, record, all, inert) {
		notes = append(notes, fmt.Sprintf("%s: %s turned green by editing only its test (%s): failed in run %s, passed in run %s; verify and the Prism facets judge whether it was weakened", m.Project, m.Test, m.File, m.RedRun, m.GreenRun))
	}
	record.Repos = execution.ReposOf(root, change)
	if !keep {
		if err := execution.WriteRecord(abs, record); err != nil {
			return 1, err
		}
	}
	// The run's real-database reach goes into its record (T272), where the
	// merge check reads a slice's after later runs rewrote pytest-testmon's.
	if !keep {
		if reach := ldd.DataReachOf(top, change); reach != nil {
			record.DataReach = reach
			if err := execution.WriteRecord(abs, record); err != nil {
				return 1, err
			}
		}
	}
	// A unit's run of nothing wrote no record: it names none (T278).
	if !keep {
		reportRecord(abs)
	}
	// A slice's data-access files whose real-database reach no testmon record
	// can show (ldd.DataReachNote): said, never refused.
	if n := ldd.DataReachNote(top, change); n != "" {
		notes = append(notes, n)
	}
	passed := 0
	for _, e := range record.Executions {
		if e.Status == execution.Pass {
			passed++
		}
	}
	telemetry.Note("jhon.change", change)
	telemetry.Note("jhon.tests.scope", scope)
	telemetry.Note("jhon.tests.executions", len(record.Executions))
	telemetry.Note("jhon.tests.passed", passed)
	telemetry.Note("jhon.tests.dirty", record.Dirty)

	if json {
		if err := printJSON(runSummary{recordPath, scope, base, record.Executions, record.CandidateCommit, record.CandidateTree,
			record.WorkingTreeClean, record.Dirty, notes, execution.RedBeforeGreen(root, change), unit, since}); err != nil {
			return 1, err
		}
	} else {
		lines := []string{"", "record     " + recordPath, "scope      " + scope + affectedSince,
			fmt.Sprintf("candidate  %s  tree %s  clean %v", record.CandidateCommit, record.CandidateTree, record.WorkingTreeClean)}
		if record.Dirty {
			lines = append(lines, fmt.Sprintf("dirty      the candidate changed during the run (after: %s tree %s clean %v working tree %s)",
				after.CandidateCommit, after.CandidateTree, after.WorkingTreeClean, record.AfterWorkingTree))
		}
		for _, e := range record.Executions {
			lines = append(lines, jscompat.PadEnd(e.Status, 8)+"   "+label(e.Project, step{kind: e.Kind, command: e.Command}))
		}
		for _, n := range notes {
			lines = append(lines, "note       "+n)
		}
		fmt.Fprintln(wordsOut, shownLines(lines))
	}
	result, code := "pass", 0
	if passed < len(record.Executions) {
		result, code = "fail", 1
	}
	say(fmt.Sprintf("jhon executions: %s, exit %d (%d of %d passed; record %s)", result, code, passed, len(record.Executions), recordPath))
	return code, nil
}
