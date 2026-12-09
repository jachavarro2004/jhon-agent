// T272 (odd/tasks/phase2-guards.md S5, S3): delivery discipline is a note at
// the commit and at the PR, and the merge to the default branch keeps the
// gate. A commit or a PR that runs with a step of LDD missing exits 0 with
// a note that names the step, its command, and that the merge stops
// without it; the note is said once per session, repository, change and
// rule, and every such call leaves a line in the modes' noted.jsonl, which
// `jhon audit --all` counts by rule. A sub-agent gets the same notes.

package guards

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// deliveryNotePrefix opens every delivery note.
const deliveryNotePrefix = "delivery note (not a refusal; the call ran): "

// deliveryNoteEnd closes every delivery note of a repository whose default
// branch is main.
const deliveryNoteEnd = " The merge to main stops without it."

// noted is the advice of res, a call that ran with a delivery note: exit
// 0, nothing on stderr, and every delivery note it carries opens with the
// prefix, ends with the merge clause, and holds no guard's refusal prefix.
func noted(t *testing.T, res support.Result, label string) string {
	t.Helper()
	code(t, res, 0, label)
	if res.Stderr != "" {
		t.Errorf("%s: a note writes nothing on stderr: %q", label, res.Stderr)
	}
	advice := adviceOf(t, res.Stdout)
	if !strings.Contains(advice, deliveryNotePrefix) {
		t.Errorf("%s: no delivery note: %q", label, advice)
	}
	if regexp.MustCompile(`[a-z]+-guard:`).MatchString(advice) {
		t.Errorf("%s: a note holds a guard's refusal prefix: %q", label, advice)
	}
	return advice
}

// notedLines are the noted.jsonl lines under state, as rule/what/change.
func notedLines(t *testing.T, state string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(state, "jhon", "modes", "noted.jsonl"))
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("noted.jsonl line %q: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

func (r rgEnv) state() string { return filepath.Dir(filepath.Dir(r.grants)) }

// S5: a PR of a behaviour change with no record and no RED before GREEN
// runs, with one note per missing step, each naming its command; the audit
// line names the rule, the change, what ran and the agent.
func TestDeliveryNotesPRRecordAndRedGreen(t *testing.T) {
	t.Parallel()
	pr := cmd("gh pr create --title x --body y")
	r := newRG(t, "")
	// Untested code is risk high: its record is tasks.md and a spec delta.
	support.Write(t, r.p, map[string]string{"src/app.py": "X = 2\n"})
	advice := noted(t, r.call(t, "Bash", pr, true), "a PR with no record and no RED before GREEN")
	matches(t, advice, regexp.QuoteMeta(deliveryNotePrefix+"this change alters behaviour, and the branch carries no change with its record (LDD, contracts/ldd.md): write its tasks.md and spec delta under openspec/changes/<change>/, or state `No spec change: <why>` in tasks.md when its behaviour stays. Route: verified: "), "the record's note")
	matches(t, advice, regexp.QuoteMeta(deliveryNotePrefix+"this change alters behaviour, and its RED before GREEN is not on record (LDD, contracts/ldd.md, TDD always): run `jhon executions run <change> --affected <base>` while its new test fails (RED)"), "the RED before GREEN note")
	// T211: a note of a missing RED never reads as an order to undo code.
	matches(t, advice, regexp.QuoteMeta("Keep the work as it is: never undo, restore or stash code to redo a step; if the new test passes at once, tell the owner."), "the note keeps the work")
	matches(t, advice, regexp.QuoteMeta(deliveryNoteEnd), "the merge clause")
	var rules []string
	for _, l := range notedLines(t, r.state()) {
		if l["what"] != "pr" || l["guard"] != "route-guard" || l["root"] != r.p || l["change"] != "<change>" || l["at"] == nil || l["agent"] != "main" {
			t.Errorf("noted line %v", l)
		}
		rules = append(rules, l["rule"].(string))
	}
	equalStr(t, strings.Join(rules, ","), "record,red-green,verify,prism", "noted rules")

	// A sub-agent gets the same notes, and its line names it (D2).
	sub := noted(t, r.call(t, "Bash", pr, false), "a sub-agent's PR")
	equalStr(t, sub, advice, "a sub-agent's notes")
	if lines := notedLines(t, r.state()); len(lines) != 8 || lines[7]["agent"] != "jhon-builder" {
		t.Errorf("a sub-agent's noted lines name it: %v", lines)
	}
}

// Each note is said once per session, repository, change and rule; the
// audit line is written every time.
func TestDeliveryNotesOncePerSession(t *testing.T) {
	t.Parallel()
	r := newRG(t, "")
	support.Write(t, r.p, map[string]string{"src/app.py": "X = 2\n", "tests/test_app.py": "def test_x(): pass\n",
		"openspec/changes/c1/tasks.md": "## Intent\nDelivers: X is 2\n"})
	call := func(session string) support.Result {
		return hook(t, r.env, "route-guard", nil, map[string]any{"tool_name": "Bash", "tool_input": cmd("gh pr create --title x --body y"),
			"cwd": r.p, "permission_mode": "default", "session_id": session})
	}
	matches(t, noted(t, call("s1"), "the first PR of session s1"), `its RED before GREEN is not on record`, "the first note")
	again := call("s1")
	code(t, again, 0, "the PR again in s1")
	if again.Stdout != "" || again.Stderr != "" {
		t.Errorf("a session told a note is not told it again: %q %q", again.Stdout, again.Stderr)
	}
	matches(t, noted(t, call("s2"), "the PR in session s2"), `its RED before GREEN is not on record`, "another session is told")
	equalStr(t, strings.Repeat("red-green,", 3), func() string {
		var s string
		for _, l := range notedLines(t, r.state()) {
			s += l["rule"].(string) + ","
		}
		return s
	}(), "a line every time")
}

// docs_with_code, the verify the verified route owes, a review
// review_required names, an entry of it jhon cannot read, and slices not
// done under `delivery: change`: each a note on the PR, never a refusal.
func TestDeliveryNotesPRReviewsAndSlices(t *testing.T) {
	t.Parallel()
	pr := cmd("gh pr create --title x --body y")
	record := map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\nDelivers: CA-01\n- [x] 1.1 a\n", "openspec/changes/c1/specs/a/spec.md": "# a\n", "openspec/changes/c1/execution-record.json": redGreenRecord}
	small := map[string]string{"src/app.py": "X = 2\n", "tests/test_app.py": "def test_x(): pass\n"}

	docs := newRG(t, "docs_with_code: true\n")
	pyproject := "[project]\nname = \"x\"\n[tool.pytest.ini_options]\n"
	support.Write(t, docs.p, map[string]string{"svc/pyproject.toml": pyproject, "svc/docs/api.md": "# api\n"})
	support.Git(t, docs.p, "add", "-A")
	support.Git(t, docs.p, "commit", "-q", "-m", "projects")
	support.Write(t, docs.p, record)
	support.Write(t, docs.p, map[string]string{"svc/src/api.py": "X = 2\n"})
	matches(t, noted(t, docs.call(t, "Bash", pr, true), "docs_with_code"), regexp.QuoteMeta(deliveryNotePrefix+"docs_with_code: svc change(s) code but not its docs/: update the documentation the change makes stale, or state `No docs change: <why>` in the change's tasks.md."+deliveryNoteEnd), "the docs note")

	checker := newRG(t, "review_required:\n  - change: c1\n    review: verify\n")
	support.Write(t, checker.p, small)
	support.Write(t, checker.p, record)
	matches(t, noted(t, checker.call(t, "Bash", pr, true), "a required checker"), regexp.QuoteMeta(deliveryNotePrefix+"checker is due before delivery (review_required: change c1): launch the `jhon-checker` agent and record its verify-report.md (`verdict: pass`) under openspec/changes/c1/ (contracts/ldd.md, \"Delivery\")."+deliveryNoteEnd), "the checker note")

	bad := newRG(t, "review_required:\n  - change: c1\n    review: 5r\n")
	support.Write(t, bad.p, small)
	support.Write(t, bad.p, record)
	matches(t, noted(t, bad.call(t, "Bash", pr, true), "an unreadable review_required"), `review_required in openspec/config.yaml has an entry jhon cannot read \(line 3: review: 5r\): .+; fix it before the merge\.`+regexp.QuoteMeta(deliveryNoteEnd), "the unreadable entry's note")

	high := newRG(t, "delivery: change\n")
	support.Write(t, high.p, map[string]string{"src/app.py": "X = 2\n", "src/migrations/0001_add.sql": "alter table a drop column b;\n", "tests/test_app.py": "def test_a(): pass\n",
		"openspec/changes/c1/tasks.md": "## Slice 1: a\n- [x] 1.1 a\n- [ ] 1.2 b\n", "openspec/changes/c1/specs/a/spec.md": "# a\n", "openspec/changes/c1/execution-record.json": redGreenRecord})
	advice := noted(t, high.call(t, "Bash", pr, true), "an unchecked task and no verify on the verified route")
	matches(t, advice, regexp.QuoteMeta(deliveryNotePrefix+"c1: delivery: change in openspec/config.yaml merges the change once, after its last slice; 1 task(s) of tasks.md are unchecked (1.2 b)"), "the slices note")
	matches(t, advice, regexp.QuoteMeta(deliveryNotePrefix+"the route is verified (")+`.*`+regexp.QuoteMeta("): verify is due before delivery: launch the `jhon-checker` agent and record its verify-report.md (`verdict: pass`) under openspec/changes/c1/ (contracts/ldd.md, \"Delivery\")."+deliveryNoteEnd), "the verify note")
	matches(t, advice, regexp.QuoteMeta(deliveryNotePrefix+"Prism review is due before delivery (risk high reaches the verified tier (high))"), "the Prism note")
	// The merge method stays the merge gate's refusal.
	res := high.call(t, "Bash", cmd("gh pr merge 5 --squash"), true)
	code(t, res, 2, "a merge without rebase")
	matches(t, res.Stderr, `delivery: change merges with rebase`, "the merge method")
}

// D3: a commit that closes a slice on a tree its last run did not test runs
// with a note; a slice whose tree, but for the change's folder, is the
// default branch's at the change's base (delivered by another PR) gets none,
// nor does one that adds only documentation no test names (P24).
func TestDeliveryNotesSliceCommit(t *testing.T) {
	t.Parallel()
	commit := cmd("git commit -q -m slice")
	r := newRG(t, "delivery: change\n")
	support.Write(t, r.p, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n- [ ] 1.1 a\n"})
	support.Git(t, r.p, "checkout", "-q", "-b", "c1")
	support.Git(t, r.p, "add", "-A")
	support.Git(t, r.p, "commit", "-q", "-m", "plan")
	// The box of a slice another PR delivered: nothing of it here.
	support.Write(t, r.p, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n- [x] 1.1 a\n"})
	res := r.call(t, "Bash", commit, true)
	code(t, res, 0, "closing a slice delivered elsewhere")
	if res.Stdout != "" || res.Stderr != "" {
		t.Errorf("a slice delivered by another PR gets no note: %q %q", res.Stdout, res.Stderr)
	}
	// P24 (odd/tasks/plan-after-phase2.md L157): a slice of documentation
	// no test names owes no run, so it gets no note either.
	support.Write(t, r.p, map[string]string{"README.md": "# app\n"})
	res = r.call(t, "Bash", commit, true)
	code(t, res, 0, "closing a slice of prose no test names")
	if res.Stdout != "" || res.Stderr != "" {
		t.Errorf("a slice of prose no test names gets no note: %q %q", res.Stdout, res.Stderr)
	}
	support.Write(t, r.p, map[string]string{"docs/intro.rst": "Intro\n=====\n"})
	res = r.call(t, "Bash", commit, true)
	code(t, res, 0, "closing a slice of an unread .rst")
	if res.Stdout != "" || res.Stderr != "" {
		t.Errorf("a slice of an unread .rst gets no note: %q %q", res.Stdout, res.Stderr)
	}
	// README.md and docs/intro.rst stay: prose with code draws the note.
	support.Write(t, r.p, map[string]string{"src/app.py": "X = 2\n", "tests/test_app.py": "def test_x(): pass\n"})
	advice := noted(t, r.call(t, "Bash", commit, true), "closing a slice of prose and code on an untested tree")
	matches(t, advice, regexp.QuoteMeta(deliveryNotePrefix+"this commit closes Slice 1: a of c1, and the change has no recorded test run. Run `jhon executions run c1 --affected <base>` on the slice as it will be committed, then commit: each slice of a `delivery: change` is a tested tree, not only the last one. If it is committed as it is, the merge check names the run that clears it: the change's tests on this commit, in a worktree of its own."+deliveryNoteEnd), "the slice note")
	lines := notedLines(t, r.state())
	if len(lines) != 1 || lines[0]["rule"] != "slice-commit" || lines[0]["what"] != "commit" || lines[0]["change"] != "c1" {
		t.Errorf("noted lines %v", lines)
	}
}

// What stays a refusal: a commit or a PR in a repository with no layout.
func TestDeliveryNotesSetUpStaysARefusal(t *testing.T) {
	t.Parallel()
	r := newRG(t, "")
	if err := os.RemoveAll(filepath.Join(r.p, "openspec")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"gh pr create --title x --body y", "git commit -q -m x"} {
		res := r.call(t, "Bash", cmd(c), true)
		code(t, res, 2, c+" with no layout")
		matches(t, res.Stderr, `^route-guard: LDD is not set up in this project`, c)
	}
}

// The audit counts the delivery notes by rule (condition 3).
func TestDeliveryNotesInTheAudit(t *testing.T) {
	t.Parallel()
	r := newRG(t, "")
	support.Write(t, r.p, map[string]string{"src/app.py": "X = 2\n", "tests/test_app.py": "def test_x(): pass\n",
		"openspec/changes/c1/tasks.md": "## Intent\nDelivers: X is 2\n"})
	noted(t, r.call(t, "Bash", cmd("gh pr create --title x --body y"), true), "a PR")
	noted(t, r.call(t, "Bash", cmd("gh pr create --title x --body y"), false), "a sub-agent's PR")
	home := realTemp(t)
	env := support.Env("HOME="+home, "XDG_STATE_HOME="+r.state(), "JHON_ROOT="+support.Root())
	res := support.Jhon(t, home, env, "audit", "--all")
	code(t, res, 0, "jhon audit --all")
	matches(t, res.Stdout, `(?m)^  delivery notes \(a commit or a PR that ran with a step missing\): 2 \(red-green\)$`, "jhon audit --all")
	res = support.Jhon(t, home, env, "audit", "--all", "--json")
	matches(t, res.Stdout, `"delivery_notes": \{\s*"red-green": 2\s*\}`, "jhon audit --all --json")
}
