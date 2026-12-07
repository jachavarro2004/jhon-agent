package cli

import (
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

var changeSep = lazyregexp.New(`[\\/]`)

// activeChange is whether change names an active change directory under
// root, or the change the branch names with no folder (ldd.FolderlessChange).
func activeChange(root, change string) bool {
	if change == "" || change == "archive" || strings.HasPrefix(change, ".") || changeSep.MatchString(change) {
		return false
	}
	st, err := os.Stat(filepath.Join(root, execution.ChangesOf(root), change))
	return err == nil && st.IsDir() || ldd.FolderlessChange(root) == change
}

// primarysChange is, for root a joined workspace member whose own run
// would not take change (activeChange: a folder of its own, or its
// folderless change; or the branch that names its folderless change, as
// runExecutions reads it), the primary whose active change folder change
// names, and the member's name; ok is false otherwise (T328).
func primarysChange(root, change string) (primary, member string, ok bool) {
	if change == "" || change == "archive" || strings.HasPrefix(change, ".") || changeSep.MatchString(change) {
		return "", "", false
	}
	ws := workspace.Of(root)
	if ws.Role != workspace.Member || ws.Name == "" || ws.Primary == "" {
		return "", "", false
	}
	if activeChange(root, change) {
		return "", "", false
	}
	if folderless, branch := ldd.FolderlessBranch(root); folderless != "" && change == branch {
		return "", "", false
	}
	if st, err := os.Stat(filepath.Join(ws.Primary, execution.ChangesOf(ws.Primary), change)); err != nil || !st.IsDir() {
		return "", "", false
	}
	return ws.Primary, ws.Name, true
}

// branchsChange is the change `jhon status` selects in root with none
// named, and the line that says which (ok), or the refusal that says none
// is selected and how to name one.
func branchsChange(root string) (change, line string, ok bool) {
	branch := ""
	if out, err := project.ReadGitCmd(root, "branch", "--show-current").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	}
	s, err := ldd.StatusOf(root, nil)
	if err == nil && s.Change != nil {
		where := ""
		if branch != "" {
			where = " (branch " + branch + ")"
		}
		return *s.Change, "jhon executions: change " + *s.Change + where, true
	}
	// On the default branch, the commands a small change starts with
	// (T146g G1), not a name that branch cannot give.
	if err == nil && s.Command != "" && len(s.Notes) > 0 {
		return "", "jhon executions: no change named, and jhon status selects none on this branch: " + layout.Words(root, s.Notes[0]), false
	}
	why := ""
	if err != nil {
		why = err.Error()
	} else if len(s.Notes) > 0 {
		why = layout.Words(root, s.Notes[0])
	}
	if why != "" {
		why = " (" + why + ")"
	}
	return "", "jhon executions: no change named, and jhon status selects none on this branch" + why + ": name it: jhon executions run <change>", false
}

type planned struct {
	Project string `json:"project"`
	Kind    string `json:"kind,omitempty"`
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
	// Reused is a command the run would not run: it passed on this working tree.
	Reused bool `json:"reused,omitempty"`
	// TimeoutMinutes is the command's own deadline, when it is not the
	// run's: the first-run deadline (execution.FirstRunMinutes).
	TimeoutMinutes float64 `json:"timeout_minutes,omitempty"`
}

type dryRun struct {
	DryRun         bool                 `json:"dry_run"`
	Record         string               `json:"record"`
	Scope          string               `json:"scope"`
	Base           *string              `json:"base"`
	Selection      []execution.Selected `json:"selection"`
	TimeoutMinutes float64              `json:"timeout_minutes"`
	Plan           []planned            `json:"plan"`
	// Projects is each planned project's tests as data, for the shell's
	// change detail (alt+j): how they are narrowed, and how long they should take.
	Projects []projectPlan `json:"projects"`
	Notes    []string      `json:"notes"`
	// Unit and Since are a unit's run (execution.Record.Unit).
	Unit  bool   `json:"unit,omitempty"`
	Since string `json:"since,omitempty"`
}

// projectPlan is one planned project's tests in a dry run. Tests is how they
// are narrowed: testmon (to those whose executed code changed), own (only
// the test modules the change touched, the rest left to the PR's CI),
// related (vitest --related under nx affected), whole, or none (no test
// module of it changed: the PR's CI runs them; a wide run of a project with
// a usable record is testmon then); "" when it has no tests.
type projectPlan struct {
	Project string `json:"project"`
	Tests   string `json:"tests"`
	// Modules is how many test modules an own run names.
	Modules int `json:"modules,omitempty"`
	// Estimate is testmon's reach: tests of total, seconds of all_seconds.
	Estimate *reachJSON `json:"estimate,omitempty"`
	// LastSeconds is how long its tests took in the last recorded run.
	LastSeconds float64  `json:"last_seconds,omitempty"`
	Checks      []string `json:"checks"`
	Reused      bool     `json:"reused,omitempty"`
	// FirstRun is a project with no usable pytest-testmon record, whose
	// tests all run once to build it (T255).
	FirstRun *firstRunJSON `json:"first_run,omitempty"`
	// FailedMarks is how many of its record's tests pytest-testmon marks
	// failed, which it runs again whatever changed.
	FailedMarks *failedMarksJSON `json:"failed_marks,omitempty"`
}

type firstRunJSON struct {
	// Record is the record's state: none or unusable.
	Record string `json:"record"`
	// Tests and Modules are the test functions its test modules define.
	Tests   int `json:"tests"`
	Modules int `json:"modules"`
	// DeadlineMinutes is the first run's deadline, absent when the run names
	// its own (--timeout, timeout_minutes) (T256).
	DeadlineMinutes float64 `json:"deadline_minutes,omitempty"`
}

type failedMarksJSON struct {
	Failed int `json:"failed"`
	Total  int `json:"total"`
}

type reachJSON struct {
	Tests      int     `json:"tests"`
	Total      int     `json:"total"`
	Seconds    float64 `json:"seconds"`
	AllSeconds float64 `json:"all_seconds"`
}

type runSummary struct {
	Record           string                `json:"record"`
	Scope            string                `json:"scope"`
	Base             *string               `json:"base"`
	Executions       []execution.Execution `json:"executions"`
	CandidateCommit  string                `json:"candidate_commit"`
	CandidateTree    string                `json:"candidate_tree"`
	WorkingTreeClean any                   `json:"working_tree_clean"`
	Dirty            bool                  `json:"dirty"`
	Notes            []string              `json:"notes"`
	// RedBeforeGreen is this run's pass after an earlier failing run.
	RedBeforeGreen bool `json:"red_before_green"`
	// Unit and Since are a unit's run (execution.Record.Unit).
	Unit  bool   `json:"unit,omitempty"`
	Since string `json:"since,omitempty"`
}

// dryRunLine is how the dry run shows that a command runs: what Jhon runs
// (execution.RunOne), `sh -c <command>`, as a line typed in its cwd in
// fish, bash, zsh or sh runs it (T317, L219): the command one word
// (typed.Quote, so a quote or a backslash in it is the command's own);
// for a command holding a character that cannot be typed safely, no line
// but words (typed.Untypable).
func dryRunLine(command string) string {
	return typed.Line("sh -c "+typed.Quote(command), command)
}

// heldLine is a line a held project printed: the commands' own output
// when theirs, else Jhon's.
type heldLine struct {
	text   string
	theirs bool
}

func printJSON(v any) error {
	s, err := jscompat.Stringify(v)
	if err == nil {
		fmt.Println(s)
	}
	return err
}

// reportRecord appends abs to the file JHON_EXECUTIONS_REPORT names, if any.
func reportRecord(abs string) {
	p := os.Getenv("JHON_EXECUTIONS_REPORT")
	if p == "" {
		return
	}
	if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, abs)
		f.Close()
	}
}

func now() string { return isodate.Format(time.Now()) }
