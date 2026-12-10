package cli

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/suitepriority"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

type focusedProject struct {
	path, runner string
	nodes        []string
}

func focusedTargets(root string, resolved discover.ResolvedProjects, selected []execution.Selected, all, changed, ids []string) ([]focusedProject, error) {
	var plan []focusedProject
	for _, id := range ids {
		path := execution.FocusedOwner(id, all)
		i := slices.IndexFunc(resolved.Projects, func(p discover.ResolvedProject) bool { return p.Path == path })
		if i < 0 || !slices.ContainsFunc(selected, func(s execution.Selected) bool { return s.Project == path }) {
			return nil, fmt.Errorf("%q is not in a selected project", id)
		}
		p := resolved.Projects[i]
		if p.Testability != discover.Testable() || p.Command == nil || !execution.FocusedRunner(*p.Command) {
			return nil, fmt.Errorf("the runner of %q cannot identify individual cases", path)
		}
		node, ok := execution.FocusedCase(root, path, id, changed)
		if !ok {
			return nil, fmt.Errorf("%q must name an exact case in a test module changed since the slice base", id)
		}
		i = slices.IndexFunc(plan, func(p focusedProject) bool { return p.path == path })
		if i < 0 {
			i = len(plan)
			plan = append(plan, focusedProject{path: path, runner: *p.Command})
		}
		if slices.Contains(plan[i].nodes, node) {
			return nil, fmt.Errorf("duplicate case %q", id)
		}
		plan[i].nodes = append(plan[i].nodes, node)
	}
	return plan, nil
}

func runFocusedRed(root, change, base, tree, config string, resolved discover.ResolvedProjects, selected []execution.Selected, all, changed, ids []string, minutes float64, dry, json bool) (int, error) {
	plan, err := focusedTargets(root, resolved, selected, all, changed, ids)
	if err != nil {
		fmt.Fprintf(wordsErr, "jhon executions: no focused target: %s; no tests were run\n", err)
		return 2, nil
	}
	if tree == "" || base == "" {
		fmt.Fprintln(wordsErr, "jhon executions: the slice's tree or base is unknown; no tests were run")
		return 2, nil
	}
	if dry {
		if json {
			return 0, printJSON(map[string]any{"dry_run": true, "scope": "focused-red", "cases": ids})
		}
		fmt.Fprintf(wordsOut, "focused RED: would validate and run %q; no closing record\n", ids)
		return 0, nil
	}
	groups, _ := exclusiveGroups(config, all)
	priority := new(suitepriority.Policy)
	out := os.Stdout
	if json {
		out = os.Stderr
	}
	run := func(p focusedProject, options string, capture io.Writer) (int, error) {
		cmd := execution.OwnTestsCommand(p.runner+" -p no:testmon --color=no --rootdir=. "+options+" --", p.nodes, false)
		fmt.Fprint(out, shownf("==> %s (focused): %s\n", p.path, cmd))
		release, _ := execution.LockGroups(root, groups[p.path], nil, func(g string) {
			fmt.Fprint(out, shownf("... %s: waiting for executions_exclusive.%s\n", p.path, g))
		})
		defer release()
		sigs := make(chan os.Signal, 2)
		signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
		defer signal.Stop(sigs)
		r := execution.RunOne(cmd, filepath.Join(root, p.path), execution.Run{Priority: priority, Stdout: out, Deadline: execution.Deadline(minutes), Signals: sigs, Capture: capture})
		switch {
		case r.StartError != "":
			return 2, fmt.Errorf("could not start focused run: %s", r.StartError)
		case r.Interrupted != nil:
			return 128 + int(r.Interrupted.(syscall.Signal)), nil
		case r.Code == nil:
			return 1, fmt.Errorf("focused run reached its deadline; no RED evidence")
		default:
			return *r.Code, nil
		}
	}
	// Resolve every case, across all projects, before executing the first.
	for _, p := range plan {
		tail := new(execution.Tail)
		code, err := run(p, "--collect-only -q", tail)
		if err != nil || code >= 128 {
			return code, err
		}
		if code != 0 || !execution.FocusedCollected(tail.String(), p.nodes) {
			fmt.Fprint(wordsErr, shownf("jhon executions: no focused target: %s did not collect exactly the named cases; no tests were run\n", p.path))
			return 2, nil
		}
	}
	var tests []execution.TestRun
	code := 0
	for _, p := range plan {
		tail, watch := new(execution.Tail), execution.NewWatch()
		result, err := run(p, "-vv -rf --tb=short", io.MultiWriter(tail, watch))
		if err != nil || result >= 128 {
			return result, err
		}
		if result == 0 {
			continue
		}
		code = 1
		failed := execution.FocusedFailures(tail.String(), watch, p.nodes)
		if result != 1 || len(failed) == 0 {
			tests = nil
			break
		}
		tests = append(tests, execution.TestRun{Project: p.path, Failed: failed})
	}
	red := len(tests) > 0 && vcs.WorkingTree(root, execution.ChangeRecordPaths(root, change)) == tree
	message := "no RED evidence: no confirmed target failure on one tree"
	if red {
		if err := execution.SaveFocusedRed(root, change, base, execution.PastRun{Timestamp: now(), WorkingTree: tree, Tests: tests}); err != nil {
			return 1, err
		}
		message = "focused RED recorded"
	}
	message += "; not a closing run"
	if json {
		return code, printJSON(map[string]any{"scope": "focused-red", "red": red, "cases": ids, "note": message})
	}
	fmt.Fprintln(wordsOut, "jhon executions: "+message)
	return code, nil
}
