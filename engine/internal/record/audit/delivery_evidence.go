package audit

import (
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	lddlayout "github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// executionStatuses is each execution's status: its `status`, else pass for exit code 0.
func executionStatuses(executions []any) []string {
	out := make([]string, len(executions))
	for i, e := range executions {
		st := prop(e, "status")
		if jscompat.Nullish(st) {
			if code, ok := prop(e, "exit_code").(float64); ok && code == 0 {
				st = "pass"
			} else {
				st = "fail"
			}
		}
		out[i] = jscompat.String(st)
	}
	return out
}

// Executions is what a `jhon executions run` output reports.
type Executions struct {
	Passed       bool
	Why          string
	Commit, Tree string
	Statuses     []string
}

var (
	candidateLine = lazyregexp.New(`(?m)` + jscompat.LineStart + `candidate` + space + `+(` + nonSpace + `+)` + space + `+tree` + space + `+(` + nonSpace + `+)` + space + `+clean` + space + `+(` + nonSpace + `+)` + space + `*$`)
	statusLine    = lazyregexp.New(`(?m)` + jscompat.LineStart + `(pass|fail|timeout)` + space + `{2,}` + nonSpace)
	dirtyLine     = lazyregexp.New(`(?m)` + jscompat.LineStart + `dirty` + space)
)

// ReadExecutions is what a `jhon executions run` output reports: its JSON
// summary, or the human form's `candidate <commit> tree <tree> clean
// <bool>` line, its `dirty` line, and one `<status> <project>` line per
// execution; nil when neither is there. Passing is at least one execution,
// every one `pass`, a clean start, and not dirty.
func ReadExecutions(text string) *Executions {
	if j := jsonObject(text); j != nil {
		if list, ok := prop(j, "executions").([]any); ok {
			statuses := executionStatuses(list)
			passed, why := RunVerdict(statuses, isTrue(j, "working_tree_clean"), isTrue(j, "dirty"), true)
			return &Executions{passed, why, orString(prop(j, "candidate_commit"), ""), orString(prop(j, "candidate_tree"), ""), statuses}
		}
	}
	cand := candidateLine.FindStringSubmatch(text)
	if cand == nil {
		return nil
	}
	statuses := []string{}
	for _, m := range statusLine.FindAllStringSubmatch(text, -1) {
		statuses = append(statuses, m[1])
	}
	passed, why := RunVerdict(statuses, cand[3] == "true", dirtyLine.MatchString(text), true)
	return &Executions{passed, why, cand[1], cand[2], statuses}
}

// DeliverCheck is what a ready `jhon deliver check` output reports.
type DeliverCheck struct {
	Action                   string
	Artifact                 *string
	Commit, Tree, TestedTree string
	Risked                   bool
}

var (
	readyLine  = lazyregexp.New(`(?m)` + jscompat.LineStart + `(merge|deploy|release)` + space + `+ready(?:` + space + `+artifact` + space + `+(` + nonSpace + `+))?` + space + `*$`)
	headLine   = lazyregexp.New(`(?m)` + jscompat.LineStart + `head` + space + `+(` + nonSpace + `+)` + space + `+tree` + space + `+(` + nonSpace + `+)` + space + `*$`)
	testedLine = lazyregexp.New(`(?m)` + jscompat.LineStart + `tested` + space + `+` + nonSpace + `+` + space + `+tree` + space + `+(` + nonSpace + `+)` + space + `*$`)
	riskedLine = lazyregexp.New(`(?m)` + jscompat.LineStart + `risk` + space + `+(?:passive|medium|high)\b`)
)

// ReadDeliverCheck is what a `jhon deliver check` output reports when it
// is ready: its action and artifact; nil when not ready or unreadable.
func ReadDeliverCheck(text string) *DeliverCheck {
	if j := jsonObject(text); j != nil {
		if ready, ok := prop(j, "ready").(bool); ok {
			if !ready {
				return nil
			}
			str := func(k string) string { s, _ := strProp(j, k); return s }
			_, risked := prop(prop(j, "risk"), "tier").(string)
			return &DeliverCheck{orString(prop(j, "action"), "merge"), optString(prop(j, "artifact")), str("head_commit"), str("head_tree"), str("tested_tree"), risked}
		}
	}
	m := readyLine.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	c := &DeliverCheck{Action: m[1], Risked: riskedLine.MatchString(text)}
	if m[2] != "" {
		c.Artifact = &m[2]
	}
	if h := headLine.FindStringSubmatch(text); h != nil {
		c.Commit, c.Tree = h[1], h[2]
	}
	if t := testedLine.FindStringSubmatch(text); t != nil {
		c.TestedTree = t[1]
	}
	return c
}

// exists is existsSync.
func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// changeDirs is the directories a change's records may be in under root: the active change, and each archived copy of it.
func changeDirs(root, change string) []string {
	trackChange(root, change)
	l := lddlayout.For(root)
	out := []string{lddlayout.At(root, l.ChangeDir(change))}
	archive := lddlayout.At(root, l.ArchiveDir())
	if entries, err := os.ReadDir(archive); err == nil {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		for _, d := range names {
			if d == change || strings.HasSuffix(d, "-"+change) {
				out = append(out, filepath.Join(archive, d))
			}
		}
	}
	return slices.DeleteFunc(out, func(d string) bool { return !exists(d) })
}

// readJSON is a file read as one JSON object, nil when absent or unreadable.
func readJSON(file string) *jscompat.Object {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	return jsonObject(jscompat.DecodeUTF8(b))
}

// vocab is contracts/vocabulary.yaml, read once, when a check first needs it.
var vocab = sync.OnceValue(func() string { return contract.MustContract("vocabulary.yaml") })

// diskEvidence is a change's execution record and delivery.json under each
// of roots, and the delivery.json under each one's git common dir, read
// from disk.
func diskEvidence(change string, roots []string) (runs []testRun, checks []readyCheck) {
	var commons []string
	_, m := contract.Map(vocab(), "execution_record")
	recordFile := m["file"]
	if recordFile == "" {
		recordFile = "execution-record.json"
	}
	for _, root := range roots {
		for _, dir := range changeDirs(root, change) {
			r := readJSON(filepath.Join(dir, recordFile))
			list, ok := prop(r, "executions").([]any)
			if ts, isStr := strProp(r, "timestamp"); r != nil && ok && isStr {
				statuses := executionStatuses(list)
				total := 0.0
				for _, e := range list {
					total += count(prop(e, "duration_ms"))
				}
				complete := prop(r, "complete") != any(false)
				passed, why := RunVerdict(statuses, isTrue(r, "working_tree_clean"), isTrue(r, "dirty"), complete)
				commit, tree := orString(prop(r, "candidate_commit"), ""), orString(prop(r, "candidate_tree"), "")
				run := testRun{change: change, at: ts, commit: commit, tree: tree,
					statuses: statuses, passed: &passed, why: why, durationMs: &total, source: filepath.Join(dir, recordFile)}
				// A run that failed only for starting uncommitted passes as the run of
				// the commit that then committed the tree it tested (committedAs),
				// for a delivery of that commit only (asNext).
				if onClean, _ := RunVerdict(statuses, true, isTrue(r, "dirty"), complete); !passed && onClean {
					if wt := orString(prop(r, "working_tree"), ""); wt != "" {
						if next := committedAs(dir, commit, wt); next != "" {
							run.next, run.nextTree = next, wt
						}
					}
				}
				runs = append(runs, run)
			}
			// A delivery.json an earlier jhon wrote in the change's folder.
			if c, ok := diskCheck(change, filepath.Join(dir, ldd.DeliveryFile)); ok {
				checks = append(checks, c)
			}
		}
		// The one a ready check writes under the git common dir
		// (ldd.DeliveryRecord, T225), shared by the repository's worktrees.
		if top := repoOf(filepath.Join(root, "x")); top != "" {
			if common := commonDir(top); common != "" && !slices.Contains(commons, common) {
				commons = append(commons, common)
				dir := filepath.Join(common, "jhon", "changes", change)
				readTree(dir)
				if c, ok := diskCheck(change, filepath.Join(dir, ldd.DeliveryFile)); ok {
					checks = append(checks, c)
				}
			}
		}
	}
	return runs, checks
}

// diskCheck is the ready check a delivery.json at file records; ok is false
// when it is absent or names no time and action.
func diskCheck(change, file string) (readyCheck, bool) {
	d := readJSON(file)
	ts, ok1 := strProp(d, "timestamp")
	action, ok2 := strProp(d, "action")
	if !ok1 || !ok2 {
		return readyCheck{}, false
	}
	str := func(k string) string { s, _ := strProp(d, k); return s }
	_, risked := prop(d, "risk").(string)
	return readyCheck{change: change, at: ts, action: action, artifact: optString(prop(d, "artifact")), source: file,
		commit: str("head_commit"), tree: str("tested_tree"), testedTree: str("tested_tree"), risked: risked}, true
}

// evidence is every `jhon executions run` and ready `jhon deliver check`
// result in the session, with the change it names; every direct test
// command (DirectTest), attributed to the agent's change or the change its
// transcript last named; every `jhon risk` tier; and the time of every
// successful write by a write tool, per transcript.
type evidence struct {
	runs   []testRun
	checks []readyCheck
	risks  []riskRead
	writes map[string][]string
	// ci is every all-green CI report of a PR; pushes, the time of every
	// successful git push, which may change what a PR's CI tested.
	ci     []ciGreen
	pushes []string
	// pushedTo is every successful git push of a change that shows the commit it pushed.
	pushedTo []pushOfChange
	// refs is the session's PR references (readPRRefs).
	refs prRefs
	// moves is every successful move of the default branch a change's
	// command made: a merge into it (MergesToDefault) or a push to it, `jhon
	// publish` aside (T220 S3).
	moves []moveOfChange
}

// pushOfChange is a git push of change, at at, of commit sha.
type pushOfChange struct{ change, at, sha string }

// moveOfChange is a move of the default branch by change's command, at at.
type moveOfChange struct{ change, at string }

// A finished is how a background command ended, from the runtime's task
// notification: its exit code (nil when the summary gives none), its output
// file, and the notification's time and line.
type finished struct {
	exit   *int
	output string
	at     string
	line   int
}

var (
	noteToolUse = lazyregexp.New(`<tool-use-id>([^<]+)</tool-use-id>`)
	noteOutput  = lazyregexp.New(`<output-file>([^<]+)</output-file>`)
	// "completed (exit code 0)", "failed with exit code 1".
	noteExit = lazyregexp.New(`\bexit code (-?\d+)\b`)
)

// backgroundEnds are the background commands a transcript's task
// notifications report ended, by the tool call that started them.
func backgroundEnds(t *Transcript) map[string]finished {
	out := map[string]finished{}
	for _, e := range t.Entries {
		note := e.note()
		if e.Role != "user" || !strings.Contains(note, "<task-notification>") {
			continue
		}
		id := noteToolUse.FindStringSubmatch(note)
		if id == nil {
			continue
		}
		f := finished{at: e.Timestamp, line: e.Line}
		if m := noteExit.FindStringSubmatch(note); m != nil {
			n, _ := strconv.Atoi(m[1])
			f.exit = &n
		}
		if m := noteOutput.FindStringSubmatch(note); m != nil {
			f.output = m[1]
		}
		out[id[1]] = f
	}
	return out
}

// backgroundOutput is a background command's output file: where the runtime
// wrote it, else the same name under the session's tasks/ beside its
// transcript, where an archived session or a fixture keeps it; "" when
// neither can be read.
func (s *Session) backgroundOutput(path string) string {
	if path == "" {
		return ""
	}
	for _, p := range []string{path, filepath.Join(s.Dir, s.SessionID, "tasks", filepath.Base(path))} {
		readTree(p)
		if b, err := os.ReadFile(p); err == nil && (p == path || s.Dir != "") {
			return string(b)
		}
	}
	return ""
}

func transcriptEvidence(s *Session) evidence {
	ev := evidence{writes: map[string][]string{}, refs: readPRRefs(s)}
	for i, t := range s.transcripts() {
		own := s.own(i)
		ends := backgroundEnds(t)
		type use struct {
			u      ToolUse
			e      *Entry
			change string
		}
		uses := map[string]use{}
		named := ""
		for _, e := range t.Entries {
			// A background job's notice that reports its PR's CI passing (pi).
			if e.job != nil {
				if pr := ev.refs.NoticeCIGreen(*e.job); pr != "" {
					ev.ci = append(ev.ci, ciGreen{pr, e.Timestamp})
				}
			}
			for _, u := range e.ToolUses {
				if n := u.named; n != "" {
					named = n
				}
				change := own
				if change == "" {
					change = named
				}
				uses[u.ID] = use{u, e, change}
			}
		}
		var wrote []string
		for _, e := range t.Entries {
			for _, r := range e.ToolResults {
				u, ok := uses[r.ID]
				if _, w := writeToolKey[u.u.Name]; ok && w && !r.IsError {
					wrote = append(wrote, e.Timestamp)
				}
				command, isCmd := strProp(u.u.Input, "command")
				if !ok || u.u.Name != "Bash" || !isCmd {
					continue
				}
				source := fmt.Sprintf("%s:%d", t.File, e.Line)
				background := isTrue(u.u.Input, "run_in_background")
				elapsed := dateParse(e.Timestamp) - dateParse(u.e.Timestamp)
				if elapsed < 0 { // Math.max(0, d): NaN stays NaN
					elapsed = 0
				}
				ran := jhonOperand(command, "executions", "run")
				// A background run ends in its task notification, not in this result.
				end, ended := ends[r.ID]
				failed, at, text := r.IsError, e.Timestamp, r.Text
				if background && ended {
					at, source = end.at, fmt.Sprintf("%s:%d", t.File, end.line)
					failed = end.exit == nil || *end.exit != 0
					text = s.backgroundOutput(end.output)
				}
				pr := CIGreen(command, text, !failed)
				if pr == "" && background && ended {
					// Read as pi's job notice is: the command, its exit, and its output.
					pr = ev.refs.NoticeCIGreen(jobNotice{command, text, end.exit})
				}
				if pr != "" && (!background || ended) {
					ev.ci = append(ev.ci, ciGreen{pr, at})
				}
				if !failed && slices.ContainsFunc(codeless(plain(command)), func(x Invocation) bool { return x.Program == "git" && x.Sub == "push" }) {
					ev.pushes = append(ev.pushes, at)
					if sha := pushedCommit(text); sha != "" && u.change != "" {
						ev.pushedTo = append(ev.pushedTo, pushOfChange{u.change, at, sha})
					}
				}
				if !r.IsError && u.change != "" && (MergesToDefault(command) || DeliveryCommand(command) == "push" && !Publishes(command)) {
					ev.moves = append(ev.moves, moveOfChange{u.change, e.Timestamp})
				}
				if ran == "" && u.change != "" && DirectTest(command) && (!background || ended && end.exit != nil) {
					passed := !failed
					status := "pass"
					if failed {
						status = "fail"
					}
					run := testRun{change: u.change, at: at, passed: &passed, statuses: []string{status}, source: source, direct: t.File}
					if !background {
						run.durationMs = &elapsed
					}
					ev.runs = append(ev.runs, run)
				}
				if ran != "" {
					run := testRun{change: ran, at: at, statuses: []string{}, source: source}
					if x := ReadExecutions(text); x != nil {
						run.passed, run.why, run.commit, run.tree, run.statuses = &x.Passed, x.Why, x.Commit, x.Tree, x.Statuses
					} else if background && ended && end.exit != nil {
						// No output left to read: its exit code still says whether it passed.
						passed := !failed
						run.passed = &passed
					}
					// A run started in the background returns at once: its call measures nothing.
					if !background {
						run.durationMs = &elapsed
					}
					ev.runs = append(ev.runs, run)
				}
				if checked := jhonOperand(command, "deliver", "check"); checked != "" && !r.IsError {
					if c := ReadDeliverCheck(r.Text); c != nil {
						ev.checks = append(ev.checks, readyCheck{change: checked, action: c.Action, artifact: c.Artifact, commit: c.Commit, tree: c.Tree,
							testedTree: c.TestedTree, risked: c.Risked, at: e.Timestamp, source: source})
					}
				}
				if u.change != "" && !r.IsError && jhonRisk(command) {
					if tier := riskTier(r.Text); tier != "" {
						ev.risks = append(ev.risks, riskRead{u.change, e.Timestamp, tier, source})
					}
				}
			}
		}
		ev.writes[t.File] = wrote
	}
	return ev
}

// changeRoots is the roots a change ran in: its delegations' roots, and the
// main thread's directory, each with the same directory in the other
// worktrees of its repository, where a lane may keep a change no other tree
// has.
func changeRoots(s *Session, change string) []string {
	var roots []string
	for _, a := range s.Subagents {
		if a.change == change && a.root != "" {
			addOnce(&roots, a.root)
		}
	}
	for _, e := range s.Main.Entries {
		if e.Cwd != "" {
			addOnce(&roots, normalizeRoot(e.Cwd))
		}
	}
	var out []string
	for _, r := range roots {
		for _, w := range worktreesOf(r) {
			addOnce(&out, w)
		}
	}
	return out
}

// deliveredTree is the tree a delivery delivers: the tree a run or a check
// recorded for the pushed commit sha; else the last tree a run or a check
// observed before it; ok is false when none is known.
func deliveredTree(sha string, runs []testRun, checks []readyCheck) (string, bool) {
	if sha != "" {
		for _, r := range runs {
			if r.commit != "" && r.tree != "" && strings.HasPrefix(r.commit, sha) {
				return r.tree, true
			}
		}
		for _, c := range checks {
			if c.commit != "" && strings.HasPrefix(c.commit, sha) && (c.tree != "" || c.testedTree != "") {
				return or(c.tree, c.testedTree), true
			}
		}
	}
	type seen struct {
		at   float64
		tree string
	}
	var all []seen
	for _, r := range runs {
		if r.tree != "" {
			all = append(all, seen{dateParse(r.at), r.tree})
		}
	}
	for _, c := range checks {
		if c.tree != "" || c.testedTree != "" {
			all = append(all, seen{dateParse(c.at), or(c.tree, c.testedTree)})
		}
	}
	slices.SortStableFunc(all, func(p, q seen) int { return sign(p.at - q.at) })
	if len(all) == 0 {
		return "", false
	}
	return all[len(all)-1].tree, true
}

// or is a || b for strings.
func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// sign is a comparator's result for a numeric difference; NaN compares equal, as Array.prototype.sort reads it.
func sign(d float64) int {
	switch {
	case d < 0:
		return -1
	case d > 0:
		return 1
	}
	return 0
}

var pushed = lazyregexp.New(`\b[0-9a-f]{7,40}\.\.\.?([0-9a-f]{7,40})` + space)

// pushedCommit is the commit a push result reports it updated the remote to, or "".
func pushedCommit(text string) string {
	if m := pushed.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// verifiedBefore is whether a change was independently verified by `at`: a
// jhon-checker agent of it had finished, or its passing verify report was
// written.
func verifiedBefore(s *Session, change, at string) bool {
	t := dateParse(at)
	for _, a := range s.Subagents {
		if a.AgentType != "jhon-checker" || a.change != change || len(a.Entries) == 0 {
			continue
		}
		if end := a.Entries[len(a.Entries)-1].Timestamp; end != "" && dateParse(end) <= t {
			return true
		}
	}
	for _, root := range changeRoots(s, change) {
		trackChange(root, change)
		v := ldd.IndependentVerification(root, change)
		if v == nil {
			continue
		}
		if st, err := os.Stat(v.File); err == nil && float64(st.ModTime().UnixNano())/1e6 <= t {
			return true
		}
	}
	return false
}
