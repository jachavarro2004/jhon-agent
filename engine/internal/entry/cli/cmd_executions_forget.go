package cli

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

const executionsForgetUsage = "usage: jhon executions forget <project> [--root <project>]"

// runExecutionsForget drops a uv-run pytest project's pytest-testmon record
// (T255, L1725): `jhon executions forget <project> [--root <project>]`. The
// next affected run builds it again, every test once. The whole record, not
// only its failed marks: a test that failed because a service was down
// recorded only the code it ran before failing, so trusting it as passing
// would let a change it reaches select it no more, and a record must only
// ever make pytest-testmon select more, never less (L1724). Every
// worktree's own record from before the shared one goes too, or that
// worktree would adopt it again (T256). Exit 0, or 2 on a usage error or a name that is no such project.
func runExecutionsForget(argv []string) (int, error) {
	var rootArg *string
	var names []string
	for i := 0; i < len(argv); i++ {
		if argv[i] == "--root" {
			if i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "-") {
				fmt.Fprintln(wordsErr, executionsForgetUsage)
				return 2, nil
			}
			i++
			rootArg = &argv[i]
			continue
		}
		names = append(names, argv[i])
	}
	if len(names) != 1 || strings.HasPrefix(names[0], "-") {
		fmt.Fprintln(wordsErr, executionsForgetUsage)
		return 2, nil
	}
	name := strings.TrimSuffix(names[0], "/")
	root := discover.FindRoot(cwd())
	if rootArg != nil {
		root = project.Resolve(cwd(), *rootArg)
	}
	resolved, err := discover.ProjectsFor(root)
	if err != nil {
		return 1, err
	}
	top := vcs.GitTopLevel(root)
	var pytest []string
	for _, p := range resolved.Projects {
		if p.Command == nil {
			continue
		}
		if _, ok := execution.Precise(*p.Command, top, p.Path, false); ok {
			pytest = append(pytest, p.Path)
		}
	}
	if !slices.Contains(pytest, name) {
		known := "none"
		if len(pytest) > 0 {
			known = strings.Join(pytest, ", ")
		}
		fmt.Fprint(wordsErr, shownf("jhon executions forget: %s is not a uv-run pytest project here: %s\n", name, known))
		return 2, nil
	}
	data := execution.TestmonPath(top, name)
	dropped := execution.Forget(data)
	for _, legacy := range execution.LegacyTestmonRecords(top, name) {
		if execution.Forget(legacy) {
			dropped = true
		}
	}
	if !dropped {
		fmt.Fprint(wordsOut, shownf("jhon executions forget: %s has no pytest-testmon record; nothing to drop\n", name))
		return 0, nil
	}
	fmt.Fprint(wordsOut, shownf("jhon executions forget: %s's pytest-testmon record is dropped (%s); the next affected run builds it again, every test once\n", name, data))
	return 0, nil
}

// lastRuns is how long each planned project's tests took the last time an
// execution record ran them, for announcing when a long run will end; ""
// when no record has any.
func lastRuns(root string, projects []string) string {
	var parts []string
	for _, p := range projects {
		ms, ok := execution.LastTestRun(root, p)
		if !ok {
			continue
		}
		d := time.Duration(ms) * time.Millisecond
		if d >= time.Minute {
			parts = append(parts, fmt.Sprintf("%s %d min", p, int(d.Round(time.Minute).Minutes())))
		} else {
			parts = append(parts, fmt.Sprintf("%s %d s", p, int(d.Round(time.Second).Seconds())))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "the last recorded test run took: " + strings.Join(parts, ", ") + "; a run that narrows takes less"
}

// heldModules splits touch, the test modules (relative to the project at
// projectPath under root) a wide run's change touched, into those the
// project's pytest-testmon record, read from data, holds tests of, which it can narrow, and
// those it holds none of (new, or unknown to it), which run whole. A module
// of whole (a document's reader, executions_always) runs whole and is in
// neither. read is false when python3 could not read the record (no
// python3, an unreadable file): every module then runs whole.
func heldModules(top, root, projectPath, data, env string, touch, whole []string) (held, unheld []string, read bool) {
	var byTop []string
	at := map[string]string{}
	for _, m := range touch {
		if slices.Contains(whole, m) {
			continue
		}
		rel, err := filepath.Rel(top, filepath.Join(root, projectPath, m))
		if err != nil {
			unheld = append(unheld, m)
			continue
		}
		rel = filepath.ToSlash(rel)
		byTop, at[rel] = append(byTop, rel), m
	}
	in, ok := execution.TestmonHeld(data, env, byTop)
	for _, rel := range byTop {
		if ok && slices.Contains(in, rel) {
			held = append(held, at[rel])
		} else {
			unheld = append(unheld, at[rel])
		}
	}
	return held, unheld, ok
}

// listShort is names joined, the first five and how many more.
func listShort(names []string) string {
	s := strings.Join(names[:min(5, len(names))], ", ")
	if len(names) > 5 {
		s += fmt.Sprintf(", and %d more", len(names)-5)
	}
	return s
}

// runs is the verb for n modules.
func runs(n int) string {
	if n == 1 {
		return "runs"
	}
	return "run"
}
