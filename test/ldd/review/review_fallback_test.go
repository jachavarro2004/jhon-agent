package review

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// A Prism review over the cap goes to the facet agents, and their review can
// be recorded (T339, T340, L334): `jhon review start` over the 100000-token
// cap names the facet agents instead of refusing; `jhon review freeze` (what
// the agents run) and `record` compute one subject, the same base and the
// same paths left out; `record` takes each agent's answer as it is; and the
// change's own folder (a ticked task, the verifier's report) never stales
// the review, while a code edit still does.

// overCap is nativeRepo with a source file large enough that a facet prompt
// passes the 100000-token cap.
func overCap(t *testing.T) string {
	t.Helper()
	root := nativeRepo(t)
	support.Write(t, root, map[string]string{"src/big.py": strings.Repeat("x = 'a long enough line of code to fill the prompt'\n", 9000)})
	return root
}

// freezeOf is `jhon review freeze --json` in root with args: its subject and base.
func freezeOf(t *testing.T, root string, env []string, args ...string) (subject, base string) {
	t.Helper()
	r := reviewRun(t, root, env, "", append([]string{"freeze", "--json"}, args...)...)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	o := lddtest.Object(t, r.Stdout)
	return o["subject"].(string), o["base"].(string)
}

func TestReviewFreezesOrphanWorkingEditAgainstCommit(t *testing.T) {
	root := nativeRepo(t)
	support.Git(t, root, "switch", "--orphan", "pages")
	support.Write(t, root, map[string]string{"note.txt": "original\n"})
	support.Git(t, root, "add", "note.txt")
	support.Git(t, root, "commit", "-qm", "independent root")
	support.Write(t, root, map[string]string{"note.txt": "edited\n"})
	env := nativeEnv(t, "")
	subject, base := freezeOf(t, root, env)
	want, head := freezeOf(t, root, env, "--base", "HEAD")
	lddtest.Equal(t, base, head)
	lddtest.Equal(t, subject, want)
}

// cleanResults is a passing review of nativeRepo's two facets on subject, as record's stdin reads it.
func cleanResults(t *testing.T, subject string) string {
	return mustJSON(t, map[string]any{"facets": []any{facetJSON(subject, "safety"), facetJSON(subject, "behavior")},
		"challenger": role(subject, "challenger"), "arbiter": role(subject, "arbiter")})
}

// answers writes each answer to a file of its own, as an agent's output with
// words before its JSON line; it gives their paths.
func answers(t *testing.T, texts ...string) []string {
	t.Helper()
	dir := lddtest.Temp(t)
	var out []string
	for i, s := range texts {
		p := filepath.Join(dir, "answer-"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(p, []byte("Reviewed the frozen tree.\n"+s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func TestReviewStartOverTheCapGoesToTheFacetAgents(t *testing.T) {
	t.Parallel()
	root := overCap(t)
	env := nativeEnv(t, "")
	r := reviewRun(t, root, env, "", "start", "--json")
	lddtest.Equal(t, r.Code, 0, "over the cap is the facet agents' review, not a refusal: "+r.Stderr)
	lddtest.Equal(t, r.Stderr, "jhon review start: note: the tree is not committed, so this review could not be confirmed later and every fix would need a full review: commit first, then `jhon review start`\n", "an uncommitted tree: the note (T350 E)")
	lddtest.NoMatch(t, r.Stdout+r.Stderr, `split`, "no message says split the slice")
	o := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, lddtest.Keys(t, []byte(r.Stdout)), []string{"base", "candidate", "facets_due", "fallback", "subject"}, "start's keys over the cap")
	lddtest.Match(t, o["fallback"].(string), `^the safety facet prompt is ~\d+ tokens, over the 100000-token cap: the facet agents review this$`)
	lddtest.Equal(t, o["facets_due"], []any{"safety", "behavior"}, "the route's facets")
	subject, base := freezeOf(t, root, env)
	lddtest.Equal(t, []any{subject, base}, []any{o["subject"], o["base"]}, "the agents' freeze gives start's subject and base")
}

func TestReviewRunOverTheCapNamesTheFacetAgents(t *testing.T) {
	t.Parallel()
	root := overCap(t)
	fake := fakeClaude(t)
	env := withPath(nativeEnv(t, claudeProfile), fake)
	subject, base := freezeOf(t, root, env)
	r := reviewRun(t, root, env, "", "run")
	lddtest.Equal(t, r.Code, 1, r.Stderr)
	lddtest.Equal(t, r.Stdout, "")
	lddtest.Match(t, r.Stderr, `^jhon review run: the safety facet prompt is ~\d+ tokens, over the 100000-token cap: the facet agents review this; nothing recorded\. `+
		`Fallback: launch the prism-safety and prism-behavior agents, then the prism-challenger and prism-arbiter agents, as the Prism contract's fallback says, `+
		"each with `jhon review freeze --base "+base+"` \\(subject "+subject+"\\); record their answers with "+
		"`jhon review record --subject "+subject+" --base "+base+" --facet <answer> \\.\\.\\. --challenger <answer> --arbiter <answer>`\n$")
	lddtest.Equal(t, strings.Count(r.Stderr, "\n"), 1, "one line")
	lddtest.NoMatch(t, r.Stderr, `split`)
	if lddtest.Exists(filepath.Join(fake, "order")) {
		t.Error("no claude call over the cap")
	}

	// What it names works: the agents' freeze, then the record of their answers.
	got, _ := freezeOf(t, root, env, "--base", base)
	lddtest.Equal(t, got, subject, "the freeze it names gives its subject")
	files := answers(t, mustJSON(t, facetJSON(subject, "safety")), mustJSON(t, facetJSON(subject, "behavior")))
	r = reviewRun(t, root, env, "", "record", "--subject", subject, "--base", base, "--facet", files[0], "--facet", files[1])
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["verdict"], "pass")
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "the facet agents' review is on record")
}

// A challenger's or an arbiter's prompt over the cap names its agent, as
// start names the facet agents.
func TestReviewRefuteOverTheCapNamesTheChallenger(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	env := nativeEnv(t, "")
	subject := startReview(t, root, env)["subject"].(string)
	long := map[string]any{"location": "src/app.py:2", "severity": "WARNING", "claim": strings.Repeat("a long claim ", 30000), "proof_refs": []string{"src/app.py:2"}}
	facets := []any{facetJSON(subject, "safety"), facetJSON(subject, "behavior", long)}
	r := reviewRun(t, root, env, mustJSON(t, facets), "refute", "--subject", subject)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Keys(t, []byte(r.Stdout)), []string{"base", "candidate", "fallback", "subject"})
	lddtest.Match(t, lddtest.Object(t, r.Stdout)["fallback"].(string), `^the challenger prompt is ~\d+ tokens, over the 100000-token cap: the prism-challenger agent answers instead$`)
	challenger := role(subject, "challenger", map[string]any{"finding_id": "behavior-1", "outcome": "stands", "reason": "r"})
	r = reviewRun(t, root, env, mustJSON(t, map[string]any{"facets": facets, "challenger": challenger}), "validate", "--subject", subject)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Match(t, lddtest.Object(t, r.Stdout)["fallback"].(string), `^the arbiter prompt is ~\d+ tokens, over the 100000-token cap: the prism-arbiter agent answers instead$`)
}

// The fallback as the contract tells it: each agent freezes, then record
// takes the subject they froze. Each case isolates one difference between
// freeze and record on main (T339).
func TestReviewFallbackRecordsTheFreezeSubject(t *testing.T) {
	t.Parallel()
	env := nativeEnv(t, "")
	tick := func(t *testing.T, root string) {
		support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n- [x] 1.1 a\n- [x] 1.2 b\n"})
	}
	for name, c := range map[string]struct {
		set   func(t *testing.T, root string)
		after func(t *testing.T, root string)
		start bool
	}{
		// The change committed on its branch, one edit on top: freeze's
		// default base was HEAD, record's the change's base.
		"the base": {set: func(t *testing.T, root string) {
			support.Git(t, root, "add", "-A")
			support.Git(t, root, "commit", "-q", "-m", "c1")
			support.Write(t, root, map[string]string{"src/app.py": "def total(xs):\n    return sum(xs) or 0\n"})
		}},
		// The verifier's report in the change's folder: freeze left out
		// nothing, record the change's records.
		"the paths left out": {set: func(t *testing.T, root string) {
			support.Write(t, root, map[string]string{"openspec/changes/c1/verify-report.md": "verdict: pass\n"})
		}},
		// A task ticked after the freeze: tasks.md was in the subject of both.
		"tasks.md": {start: true, after: tick},
		// All three, as the owner's session met them.
		"the contract's sequence": {set: func(t *testing.T, root string) {
			support.Git(t, root, "add", "-A")
			support.Git(t, root, "commit", "-q", "-m", "c1")
			support.Write(t, root, map[string]string{"openspec/changes/c1/verify-report.md": "verdict: pass\n", "src/app.py": "def total(xs):\n    return sum(xs) or 0\n"})
		}, after: tick},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := nativeRepo(t)
			if c.set != nil {
				c.set(t, root)
			}
			var subject string
			if c.start {
				subject = startReview(t, root, env)["subject"].(string)
			} else {
				subject, _ = freezeOf(t, root, env)
			}
			if c.after != nil {
				c.after(t, root)
			}
			r := reviewRun(t, root, env, cleanResults(t, subject), "record", "--subject", subject)
			lddtest.Equal(t, r.Code, 0, name+": "+r.Stderr)
			lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, name)
		})
	}
}

// `record` takes each agent's answer, a file or the JSON itself, and writes
// what the same answers on stdin write.
func TestReviewRecordFromTheAgentsAnswers(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	env := nativeEnv(t, "")
	file := filepath.Join(root, "openspec/changes/c1/review-prism.md")
	subject, _ := freezeOf(t, root, env)
	r := reviewRun(t, root, env, cleanResults(t, subject), "record", "--subject", subject)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	viaStdin, out := support.Read(t, file), r.Stdout
	files := answers(t, mustJSON(t, facetJSON(subject, "safety")), mustJSON(t, facetJSON(subject, "behavior")))
	r = reviewRun(t, root, env, "ignored", "record", "--subject", subject, "--facet", files[0], "--facet", files[1])
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, r.Stdout, out, "the same answer")
	lddtest.Equal(t, support.Read(t, file), viaStdin, "the same record")
	r = reviewRun(t, root, env, "", "record", "--subject", subject, "--facet", mustJSON(t, facetJSON(subject, "safety")), "--facet", files[1])
	lddtest.Equal(t, r.Code, 0, "the JSON itself: "+r.Stderr)

	// With findings, the challenger's and the arbiter's answers; without
	// them, the refusal names the flag.
	finding := map[string]any{"location": "src/app.py:2", "severity": "WARNING", "claim": "sum of nothing", "proof_refs": []string{"src/app.py:2"}}
	files = answers(t, mustJSON(t, facetJSON(subject, "safety")), mustJSON(t, facetJSON(subject, "behavior", finding)),
		mustJSON(t, map[string]any{"subject_hash": subject, "results": []any{map[string]any{"finding_id": "behavior-1", "outcome": "stands", "reason": "r"}}}),
		mustJSON(t, map[string]any{"subject_hash": subject, "results": []any{map[string]any{"finding_id": "behavior-1", "outcome": "unconfirmed", "reason": "v"}}}))
	before := support.Read(t, file)
	r = reviewRun(t, root, env, "", "record", "--subject", subject, "--facet", files[0], "--facet", files[1])
	lddtest.Equal(t, r.Code, 1)
	lddtest.Equal(t, r.Stderr, "jhon review record: the challenger gives no verdict on behavior-1 (pass the prism-challenger agent's answer with --challenger <answer>); nothing written\n")
	lddtest.Equal(t, support.Read(t, file), before, "nothing written")
	r = reviewRun(t, root, env, "", "record", "--subject", subject, "--facet", files[0], "--facet", files[1], "--challenger", files[2], "--arbiter", files[3])
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["information"], []any{"behavior-1"})
	before = support.Read(t, file)

	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"a missing file": {[]string{"--facet", filepath.Join(root, "nope.json")}, `^jhon review record: --facet .*nope\.json cannot be read: .*; nothing written\n$`},
		"no JSON line":   {[]string{"--facet", filepath.Join(root, "src/app.py")}, `^jhon review record: --facet .*app\.py holds no line of JSON: pass the agent's answer as it returned it; nothing written\n$`},
	} {
		r := reviewRun(t, root, env, "", append([]string{"record", "--subject", subject}, c.args...)...)
		lddtest.Equal(t, r.Code, 1, name)
		lddtest.Match(t, r.Stderr, c.want, name)
		lddtest.Equal(t, support.Read(t, file), before, name+": nothing written")
	}
}

// The change's own folder never stales its review (C4): a ticked task, the
// verifier's report, the commit of both; a code edit still does.
func TestReviewHoldsThroughTheChangesOwnFiles(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	env := nativeEnv(t, "")
	prismDue := regexp.MustCompile(`Prism`)
	merge := func() []any {
		r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--json", "--action", "merge")
		reasons, _ := lddtest.Object(t, r.Stdout)["reasons"].([]any)
		var out []any
		for _, x := range reasons {
			if prismDue.MatchString(x.(string)) {
				out = append(out, x)
			}
		}
		return out
	}
	subject := startReview(t, root, env)["subject"].(string)
	r := reviewRun(t, root, env, cleanResults(t, subject), "record", "--subject", subject)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true)
	support.Write(t, root, map[string]string{"openspec/changes/c1/tasks.md": "## Slice 1: a\n- [x] 1.1 a\n- [x] 1.2 b\n"})
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "a ticked task")
	support.Write(t, root, map[string]string{"openspec/changes/c1/verify-report.md": "verdict: pass\n", "openspec/changes/c1/design.md": "# Design\n"})
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "the verifier's report and the change's design")
	lddtest.Equal(t, len(merge()), 0, "deliver check names no Prism review")
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "c1")
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "committed")
	support.Write(t, root, map[string]string{"src/app.py": "def total(xs):\n    return 0\n"})
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], false, "a code edit after the review stales it")
	if len(merge()) == 0 {
		t.Error("deliver check names the stale Prism review")
	}
}

// The subject is the same for the same candidate whatever is said about the
// change (T340, L341): on a branch with two active changes, start, freeze
// and record --change leave out the folders of both, so the subject start
// printed is the one record checks, and the fallback line's commands work.
func TestReviewRecordNamedChangeOnABranchWithTwo(t *testing.T) {
	t.Parallel()
	env := nativeEnv(t, "")
	root := nativeRepo(t)
	support.Write(t, root, map[string]string{"openspec/changes/c2/tasks.md": "## Slice 1: b\n- [ ] 1.1 b\n"})
	subject := startReview(t, root, env)["subject"].(string)
	got, _ := freezeOf(t, root, env)
	lddtest.Equal(t, got, subject, "freeze gives start's subject")
	got, _ = freezeOf(t, root, env, "--change", "c1")
	lddtest.Equal(t, got, subject, "freeze --change c1 gives start's subject")
	r := reviewRun(t, root, env, cleanResults(t, subject), "record", "--subject", subject)
	lddtest.Equal(t, r.Code, 2)
	lddtest.Match(t, r.Stderr, `name it with --change <name>`)
	r = reviewRun(t, root, env, cleanResults(t, subject), "record", "--subject", subject, "--change", "c1")
	lddtest.Equal(t, r.Code, 0, "record --change c1 takes start's subject: "+r.Stderr)
	prism := func() any {
		route, _ := lddtest.StatusJSON(t, root, "c1")["route"].(map[string]any)
		for _, x := range route["reviews"].([]any) {
			if m := x.(map[string]any); m["review"] == "prism" {
				return m["done"]
			}
		}
		return nil
	}
	lddtest.Equal(t, prism(), true, "c1's review holds")
	support.Write(t, root, map[string]string{"openspec/changes/c2/tasks.md": "## Slice 1: b\n- [x] 1.1 b\n"})
	lddtest.Equal(t, prism(), true, "the other change's ticked task keeps the review")

	// Over the cap: the fallback line's freeze and record work there too.
	big := overCap(t)
	support.Write(t, big, map[string]string{"openspec/changes/c2/tasks.md": "## Slice 1: b\n- [ ] 1.1 b\n"})
	fake := fakeClaude(t)
	cenv := withPath(nativeEnv(t, claudeProfile), fake)
	r = reviewRun(t, big, cenv, "", "run")
	lddtest.Equal(t, r.Code, 1, r.Stderr)
	m := regexp.MustCompile("`jhon review freeze --base ([0-9a-f]{40})` \\(subject ([0-9a-f]{64})\\)").FindStringSubmatch(r.Stderr)
	if m == nil {
		t.Fatalf("the fallback line names no freeze: %q", r.Stderr)
	}
	got, _ = freezeOf(t, big, cenv, "--base", m[1])
	lddtest.Equal(t, got, m[2], "the freeze it names gives its subject")
	files := answers(t, mustJSON(t, facetJSON(m[2], "safety")), mustJSON(t, facetJSON(m[2], "behavior")))
	r = reviewRun(t, big, cenv, "", "record", "--subject", m[2], "--base", m[1], "--change", "c1", "--facet", files[0], "--facet", files[1])
	lddtest.Equal(t, r.Code, 0, r.Stderr)
}

// One active change, the common case: the subject is the SHA-256 of the
// binary diff from the base to the working tree, the change's folder left
// out (T340 C4), as the last pass gave it.
func TestReviewSubjectOfOneChange(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	env := nativeEnv(t, "")
	s := startReview(t, root, env)
	support.Git(t, root, "add", "-A")
	// Tree against tree, as the freeze reads it: a diff against the index
	// takes other prefixes under the owner's diff.mnemonicPrefix.
	tree := strings.TrimSpace(support.Git(t, root, "write-tree"))
	diff := support.Git(t, root, "diff", "--binary", s["base"].(string), tree, "--", ".", ":(exclude,literal)openspec/changes/c1")
	lddtest.Equal(t, s["subject"], fmt.Sprintf("%x", sha256.Sum256([]byte(diff))), "the subject")
}

// An answer that is one JSON object over several lines, alone or among
// words, is read as a file and inline (L341).
func TestReviewRecordTakesAPrettyPrintedAnswer(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	env := nativeEnv(t, "")
	subject, _ := freezeOf(t, root, env)
	pretty := func(v any) string {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	safety, behavior := pretty(facetJSON(subject, "safety")), pretty(facetJSON(subject, "behavior"))
	dir := lddtest.Temp(t)
	support.Write(t, dir, map[string]string{"alone.json": safety + "\n", "fenced.txt": "Reviewed the tree.\n```json\n" + behavior + "\n```\nDone.\n"})
	r := reviewRun(t, root, env, "", "record", "--subject", subject, "--facet", filepath.Join(dir, "alone.json"), "--facet", filepath.Join(dir, "fenced.txt"))
	lddtest.Equal(t, r.Code, 0, "files: "+r.Stderr)
	r = reviewRun(t, root, env, "", "record", "--subject", subject, "--facet", safety, "--facet", behavior)
	lddtest.Equal(t, r.Code, 0, "inline: "+r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["verdict"], "pass")
}
