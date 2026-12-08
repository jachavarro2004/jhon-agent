package review

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// A change's review closes (T350, delivery 1): a full review of a committed
// tree records the commit it reviewed (`reviewed:`); a fix after it does not
// void it but needs a confirmation, one review of only the diff since that
// commit (`--base <reviewed commit>`), written into the same record. A
// confirmation with no full review never passes (G1); a fix too large for
// one native review makes a full review due (G2); after a failed full review
// the confirmation must resolve every finding of its correction set (C).

const fullCmds = "`jhon_review` in pi, `jhon review run` in Claude Code, or `jhon review start`"

func confirmCmds(s string) string {
	return "`jhon_review` with base " + s + " in pi, `jhon review run --base " + s + "` in Claude Code, or `jhon review start --base " + s + "`"
}

func fixPending(s string) string {
	return "the code changed since the full review of " + s + " in review-prism.md: confirm the fix with a review of only the diff since that commit, never a second full review: " + confirmCmds(s)
}

func fixPendingAfterFail(s string) string {
	return "the full review of " + s + " in review-prism.md has verdict fail: correct its correction set, then confirm the fix with a review of only the diff since that commit, never a second full review: " + confirmCmds(s)
}

func rebasedPending(s string) string {
	return "the reviewed commit " + s + " is no longer in this branch's history (rebased or amended): a full review is due: " + fullCmds
}

// committedRepo is nativeRepo with the change committed on its branch, and
// that commit.
func committedRepo(t *testing.T) (root string, env []string, head string) {
	t.Helper()
	root = nativeRepo(t)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "c1")
	return root, nativeEnv(t, ""), strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
}

// resultsFor is a clean answer for every facet start printed (s), with
// arbiter as the arbiter's answer (an empty one when nil).
func resultsFor(t *testing.T, s map[string]any, arbiter map[string]any) string {
	t.Helper()
	subject := s["subject"].(string)
	var facets []any
	for _, f := range s["facets"].([]any) {
		facets = append(facets, facetJSON(subject, f.(map[string]any)["facet"].(string)))
	}
	if arbiter == nil {
		arbiter = role(subject, "arbiter")
	}
	return mustJSON(t, map[string]any{"facets": facets, "challenger": role(subject, "challenger"), "arbiter": arbiter})
}

// failingResults is a full review whose safety facet's CRITICAL finding the
// arbiter confirms: the correction set is safety-1.
func failingResults(t *testing.T, subject string) string {
	finding := map[string]any{"location": "src/app.py:2", "severity": "CRITICAL", "claim": "sum of nothing", "evidence_class": "deterministic",
		"causal_disposition": "introduced", "proof_refs": []string{"src/app.py:2"}}
	return mustJSON(t, map[string]any{"facets": []any{facetJSON(subject, "safety", finding), facetJSON(subject, "behavior")},
		"challenger": role(subject, "challenger", map[string]any{"finding_id": "safety-1", "outcome": "stands", "reason": "it does"}),
		"arbiter":    role(subject, "arbiter", map[string]any{"finding_id": "safety-1", "outcome": "confirmed", "reason": "it does", "proof_refs": []string{"src/app.py:2"}})})
}

func startAt(t *testing.T, root string, env []string, base string) map[string]any {
	t.Helper()
	r := reviewRun(t, root, env, "", "start", "--json", "--base", base)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, r.Stderr, "", "a confirmation's start says nothing on stderr")
	return lddtest.Object(t, r.Stdout)
}

// prismMerge is the merge check's reasons that name the Prism review.
func prismMerge(t *testing.T, root string) []string {
	t.Helper()
	r := lddtest.JhonGit(t, root, "deliver", "check", "c1", "--json", "--action", "merge")
	reasons, _ := lddtest.Object(t, r.Stdout)["reasons"].([]any)
	var out []string
	for _, x := range reasons {
		if strings.HasPrefix(x.(string), "Prism review") {
			out = append(out, x.(string))
		}
	}
	return out
}

func mergeSays(t *testing.T, root, pending string) {
	t.Helper()
	got := prismMerge(t, root)
	if len(got) != 1 || !regexp.MustCompile(`^Prism review is due before delivery \(risk high[^)]*\([^)]*\)\): `+regexp.QuoteMeta(pending)+`\.$`).MatchString(got[0]) {
		t.Errorf("the merge check's Prism reason:\n got %q\nwant one ending %q", got, pending)
	}
}

func fix(t *testing.T, root, body string) {
	support.Write(t, root, map[string]string{"src/app.py": "def total(xs):\n    return " + body + "\n"})
}

const recordRel = "openspec/changes/c1/review-prism.md"

func TestReviewFixAfterAPassedReviewIsDueThenConfirmed(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	s := head[:12]
	full := startReview(t, root, env)
	r := reviewRun(t, root, env, resultsFor(t, full, nil), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src := support.Read(t, root+"/"+recordRel)
	lddtest.Equal(t, src, "# Prism review: c1\n\nfacets: safety, behavior\nverdict: pass\nsubject: "+full["subject"].(string)+"\nbase: "+full["base"].(string)+"\nreviewed: "+head+"\n", "the full record names the commit it reviewed")
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true)

	fix(t, root, "sum(xs) or 0")
	p := reviews(t, root)["prism"]
	lddtest.Equal(t, []any{p["done"], p["pending"]}, []any{false, fixPending(s)}, "a fix is due a confirmation")
	mergeSays(t, root, fixPending(s))
	if out := lddtest.JhonGit(t, root, "status").Stdout; !strings.Contains(out, "review      Prism review due (risk high): "+fixPending(s)+"\n") {
		t.Errorf("jhon status does not name the confirmation:\n%s", out)
	}

	c := startAt(t, root, env, head)
	lddtest.Equal(t, c["base"], head, "the confirmation's base is the reviewed commit")
	r = reviewRun(t, root, env, resultsFor(t, c, nil), "record", "--subject", c["subject"].(string), "--base", head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["verdict"], "pass")
	got := support.Read(t, root+"/"+recordRel)
	if !strings.HasPrefix(got, src+"\n## Confirmation\n\nconfirmed: pass\nconfirmed-base: "+head+"\nconfirmed-subject: "+c["subject"].(string)+"\nconfirmed-candidate: "+c["candidate"].(string)+"\nconfirmed-facets: ") {
		t.Fatalf("the confirmation is added to the full record, which stays:\n%s", got)
	}
	p = reviews(t, root)["prism"]
	lddtest.Equal(t, []any{p["done"], p["record"], p["pending"]}, []any{true, "review-prism.md (facets: safety, behavior; verdict: pass; fix since " + s + " confirmed)", nil})
	lddtest.Equal(t, len(prismMerge(t, root)), 0, "the merge check holds no Prism review")

	// A further edit needs a new confirmation of the whole diff since the
	// reviewed commit, which replaces the earlier one.
	fix(t, root, "sum(xs) or -1")
	lddtest.Equal(t, reviews(t, root)["prism"]["pending"], fixPending(s))
	c = startAt(t, root, env, head)
	r = reviewRun(t, root, env, resultsFor(t, c, nil), "record", "--subject", c["subject"].(string), "--base", head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	got = support.Read(t, root+"/"+recordRel)
	lddtest.Equal(t, strings.Count(got, "## Confirmation"), 1, "one confirmation")
	lddtest.Match(t, got, `confirmed-subject: `+c["subject"].(string))
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true)
}

func TestReviewFailedReviewWhoseCorrectionIsConfirmedPasses(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	s := head[:12]
	full := startReview(t, root, env)
	r := reviewRun(t, root, env, failingResults(t, full["subject"].(string)), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src := support.Read(t, root+"/"+recordRel)
	lddtest.Match(t, src, `(?m)^verdict: fail\n(?s:.*)^reviewed: `+head+`$`, "a failed full review names its commit too")
	lddtest.Equal(t, reviews(t, root)["prism"]["pending"], fixPendingAfterFail(s))
	mergeSays(t, root, fixPendingAfterFail(s))

	// The fix: its prompts carry the correction set.
	fix(t, root, "sum(xs) or 0")
	c := startAt(t, root, env, head)
	lddtest.Equal(t, c["corrections"], []any{"safety-1"})
	carried := "\n## Correction set of the full review of " + s + "\n\nThe diff above is the fix since that review. For each finding below, judge whether the fix resolves it.\n\n- [safety-1] CRITICAL src/app.py:2: sum of nothing (proof: src/app.py:2)\n"
	for _, f := range c["facets"].([]any) {
		if p := f.(map[string]any)["prompt"].(string); !strings.Contains(p, carried) {
			t.Errorf("the facet prompt does not carry the correction set:\n%s", p)
		}
	}
	subject := c["subject"].(string)
	var facets []any
	for _, f := range c["facets"].([]any) {
		facets = append(facets, facetJSON(subject, f.(map[string]any)["facet"].(string)))
	}
	r = reviewRun(t, root, env, mustJSON(t, map[string]any{"facets": facets, "challenger": role(subject, "challenger")}), "validate", "--subject", subject, "--base", head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Match(t, lddtest.Object(t, r.Stdout)["prompt"].(string), regexp.QuoteMeta(carried+"\nBeside `results`, answer `\"resolutions\": [{\"finding_id\": \"safety-1\", \"outcome\": \"resolved\", \"reason\": \"...\"}]`"), "the arbiter judges each finding of the set")

	// An answer without the resolutions is refused, nothing written.
	r = reviewRun(t, root, env, resultsFor(t, c, nil), "record", "--subject", subject, "--base", head)
	lddtest.Equal(t, r.Code, 1)
	lddtest.Equal(t, r.Stderr, "jhon review record: the full review's correction set (safety-1) needs the arbiter's `resolutions`, one per finding, resolved or unresolved: give the arbiter the prompt `jhon review validate --subject "+subject+" --base "+s+"` prints and record its answer; nothing written\n")
	lddtest.Equal(t, r.Stdout, "")
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src, "the record is unchanged")

	// Unresolved: the confirmation fails, what it leaves disputed goes to
	// the owner (delivery 2), and the merge still waits.
	arb := func(outcome string) map[string]any {
		a := role(subject, "arbiter")
		a["resolutions"] = []any{map[string]any{"finding_id": "safety-1", "outcome": outcome, "reason": "src/app.py:2"}}
		return a
	}
	r = reviewRun(t, root, env, resultsFor(t, c, arb("unresolved")), "record", "--subject", subject, "--base", head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["verdict"], "fail")
	got := support.Read(t, root+"/"+recordRel)
	lddtest.Match(t, got, `(?m)^confirmed: fail\n(?s:.*)^unresolved: safety-1$`)
	pending, _ := reviews(t, root)["prism"]["pending"].(string)
	lddtest.Match(t, pending, `^the confirmation of the fix since `+s+` failed and leaves 1 finding\(s\) disputed`)
	mergeSays(t, root, pending)

	// The owner allows one more confirmation; resolved, the review passes.
	lddtest.Equal(t, support.Jhon(t, root, env, "accept", "round", "--reason", "retry").Code, 0)
	r = reviewRun(t, root, env, resultsFor(t, c, arb("resolved")), "record", "--subject", subject, "--base", head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	got = support.Read(t, root+"/"+recordRel)
	lddtest.Match(t, got, `(?m)^confirmed: pass\n(?s:.*)^resolved: safety-1$`)
	lddtest.Equal(t, prismOf(t, root, env)["record"], "review-prism.md (facets: safety, behavior; verdict: fail; fix since "+s+" confirmed)")
	prism, _ := mergeIn(t, root, env)
	lddtest.Equal(t, len(prism), 0)

	// A hand-edited pass with no resolution of the correction set: no pass.
	support.Write(t, root, map[string]string{recordRel: strings.Replace(got, "resolved: safety-1\n", "", 1)})
	lddtest.Equal(t, prismOf(t, root, env)["done"], false)
}

func TestReviewConfirmationWithNoFullReviewIsRefused(t *testing.T) {
	t.Parallel()
	root, env, first := committedRepo(t)
	fix(t, root, "sum(xs) or 0")
	support.Git(t, root, "commit", "-q", "-am", "fix")
	base := strings.TrimSpace(support.Git(t, root, "merge-base", "HEAD", "main"))
	refused := "jhon review record: the base " + first[:12] + " is not the change's base (" + base[:12] + "), and no full review of that commit is on record: a confirmation counts only after a full review: " + fullCmds + "; nothing written\n"
	file := root + "/" + recordRel
	s, _ := freezeOf(t, root, env, "--base", first)
	in := cleanResults(t, s)
	r := reviewRun(t, root, env, in, "record", "--subject", s, "--base", first)
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", refused}, "no record")
	if lddtest.Exists(file) {
		t.Fatal("a refused confirmation writes nothing")
	}
	// A record of the old shape is no full review of that commit either.
	support.Write(t, root, map[string]string{recordRel: "facets: safety\nverdict: pass\n"})
	r = reviewRun(t, root, env, in, "record", "--subject", s, "--base", first)
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{1, refused}, "a record of the old shape")
	lddtest.Equal(t, support.Read(t, file), "facets: safety\nverdict: pass\n")

	// A full review with an unavailable facet names no commit: nothing to confirm (A).
	root, env, head := committedRepo(t)
	full := startReview(t, root, env)
	sub := full["subject"].(string)
	gone := facetJSON(sub, "safety")
	gone["inspection"] = map[string]any{"status": "unavailable", "paths": []string{}, "reason": "timed out"}
	r = reviewRun(t, root, env, mustJSON(t, map[string]any{"facets": []any{gone, facetJSON(sub, "behavior")}, "challenger": role(sub, "challenger"), "arbiter": role(sub, "arbiter")}), "record", "--subject", sub)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src := support.Read(t, root+"/"+recordRel)
	lddtest.NoMatch(t, src, `(?m)^reviewed:`, "an unavailable facet: no full review")
	fix(t, root, "sum(xs) or 0")
	s, _ = freezeOf(t, root, env, "--base", head)
	r = reviewRun(t, root, env, cleanResults(t, s), "record", "--subject", s, "--base", head)
	base = strings.TrimSpace(support.Git(t, root, "merge-base", "HEAD", "main"))
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{1, "jhon review record: the base " + head[:12] + " is not the change's base (" + base[:12] + "), and no full review of that commit is on record: a confirmation counts only after a full review: " + fullCmds + "; nothing written\n"})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src)
}

func TestReviewHandWrittenConfirmationOfAnotherCommitOrTreeDoesNotPass(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	full := startReview(t, root, env)
	r := reviewRun(t, root, env, resultsFor(t, full, nil), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src := support.Read(t, root+"/"+recordRel)
	fix(t, root, "sum(xs) or 0")
	s, _ := freezeOf(t, root, env, "--base", head)
	block := func(base, subject string) string {
		return "\n## Confirmation\n\nconfirmed: pass\nconfirmed-base: " + base + "\nconfirmed-subject: " + subject + "\nconfirmed-candidate: x\nconfirmed-facets: behavior\n"
	}
	// The block as record writes it passes: the cases below differ by one thing.
	support.Write(t, root, map[string]string{recordRel: src + block(head, s)})
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "the well-formed block")

	other := strings.TrimSpace(support.Git(t, root, "commit-tree", head+"^{tree}", "-m", "elsewhere"))
	for name, text := range map[string]string{
		"a commit that is not an ancestor": strings.Replace(src, "reviewed: "+head, "reviewed: "+other, 1) + block(other, s),
		"a block naming another base":      src + block(other, s),
		"another tree":                     src + block(head, strings.Repeat("1", 64)),
		"a record of the old shape":        strings.Replace(src, "reviewed: "+head+"\n", "", 1) + block(head, s),
	} {
		support.Write(t, root, map[string]string{recordRel: text})
		p := reviews(t, root)["prism"]
		lddtest.Equal(t, p["done"], false, name)
		if name == "a record of the old shape" {
			lddtest.Equal(t, p["pending"], nil, name+": read as today")
		}
	}
}

func TestReviewFixOverTheCapMakesAFullReviewDue(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	s := head[:12]
	full := startReview(t, root, env)
	r := reviewRun(t, root, env, resultsFor(t, full, nil), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src := support.Read(t, root+"/"+recordRel)
	support.Write(t, root, map[string]string{"src/big.py": strings.Repeat("x = 'a long enough line of code to fill the prompt'\n", 9000)})
	large := `the fix since the full review of ` + s + ` is ~\d+ tokens, over the 100000-token cap of one native review: a full review is due: ` + regexp.QuoteMeta(fullCmds)
	p := reviews(t, root)["prism"]
	lddtest.Equal(t, p["done"], false)
	pending, _ := p["pending"].(string)
	lddtest.Match(t, pending, `^`+large+`$`)
	got := prismMerge(t, root)
	if len(got) != 1 {
		t.Fatalf("the merge check: %q", got)
	}
	lddtest.Match(t, got[0], large+`\.$`)

	r = reviewRun(t, root, env, "", "start", "--json", "--base", head)
	lddtest.Equal(t, []any{r.Code, r.Stdout}, []any{1, ""}, "start refuses the confirmation")
	lddtest.Match(t, r.Stderr, `^jhon review start: `+large+`\n$`)
	sub, _ := freezeOf(t, root, env, "--base", head)
	r = reviewRun(t, root, env, cleanResults(t, sub), "record", "--subject", sub, "--base", head)
	lddtest.Equal(t, r.Code, 1)
	lddtest.Match(t, r.Stderr, `^jhon review record: `+large+`; nothing written\n$`)
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src, "nothing written")
}

func TestReviewRebaseAfterTheReviewMakesAFullReviewDue(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	full := startReview(t, root, env)
	r := reviewRun(t, root, env, resultsFor(t, full, nil), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src := support.Read(t, root+"/"+recordRel)
	support.Git(t, root, "commit", "-q", "--amend", "-m", "amended")
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "the same bytes stay reviewed")
	fix(t, root, "sum(xs) or 0")
	p := reviews(t, root)["prism"]
	lddtest.Equal(t, []any{p["done"], p["pending"]}, []any{false, rebasedPending(head[:12])})
	mergeSays(t, root, rebasedPending(head[:12]))
	s, _ := freezeOf(t, root, env, "--base", head)
	r = reviewRun(t, root, env, cleanResults(t, s), "record", "--subject", s, "--base", head)
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon review record: " + rebasedPending(head[:12]) + "; nothing written\n"})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src)
}

func TestReviewRecordOfTheOldShapeReadsAsBefore(t *testing.T) {
	t.Parallel()
	root := nativeRepo(t)
	env := nativeEnv(t, "")
	note := "jhon review start: note: the tree is not committed, so this review could not be confirmed later and every fix would need a full review: commit first, then `jhon review start`\n"
	r := reviewRun(t, root, env, "", "start", "--json")
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{0, note}, "an uncommitted tree is said before the review is spent (E)")
	full := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, lddtest.Keys(t, []byte(r.Stdout)), []string{"base", "candidate", "facets", "subject"})
	r = reviewRun(t, root, env, resultsFor(t, full, nil), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.NoMatch(t, support.Read(t, root+"/"+recordRel), `(?m)^reviewed:`, "an uncommitted tree: the old shape")
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "c1")
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true)
	fix(t, root, "0")
	p := reviews(t, root)["prism"]
	lddtest.Equal(t, []any{p["done"], p["pending"]}, []any{false, nil}, "a code edit stales it, as before")
	got := prismMerge(t, root)
	if len(got) != 1 || !strings.Contains(got[0], "run the pertinent facets") {
		t.Errorf("the merge check's words of today: %q", got)
	}
	// A committed tree: start as on main.
	support.Git(t, root, "commit", "-q", "-am", "edit")
	r = reviewRun(t, root, env, "", "start", "--json")
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{0, ""})
}

func TestReviewConfirmationLeavesOutWhatAMergedDefaultBranchBrought(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	full := startReview(t, root, env)
	r := reviewRun(t, root, env, resultsFor(t, full, nil), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	support.Git(t, root, "checkout", "-q", "main")
	support.Write(t, root, map[string]string{"src/base.py": "X = 2\n"})
	support.Git(t, root, "commit", "-q", "-am", "main moves")
	support.Git(t, root, "checkout", "-q", "feat")
	support.Git(t, root, "merge", "-q", "--no-edit", "main")
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "a merge that brings only files the change never touched needs no confirmation")
	fix(t, root, "sum(xs) or 0")
	c := startAt(t, root, env, head)
	for _, f := range c["facets"].([]any) {
		p := f.(map[string]any)["prompt"].(string)
		lddtest.NoMatch(t, p, `src/base\.py`, "what the default branch brought")
		lddtest.Match(t, p, `(?m)^\+    return sum\(xs\) or 0$`, "the fix")
	}
	// A file both changed (the default branch, then the change) stays in.
	support.Write(t, root, map[string]string{"src/base.py": "X = 3\n"})
	for _, f := range startAt(t, root, env, head)["facets"].([]any) {
		lddtest.Match(t, f.(map[string]any)["prompt"].(string), `(?m)^----- FILE src/base\.py -----$`, "a file both changed")
	}
	support.Write(t, root, map[string]string{"src/base.py": "X = 2\n"})
	r = reviewRun(t, root, env, resultsFor(t, c, nil), "record", "--subject", c["subject"].(string), "--base", head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true)
}

// reviewedThenMainChangesTheFile is a full pass review at the change's
// commit, recorded and committed, then the default branch changing
// src/app.py, a file the change had changed at that commit.
func reviewedThenMainChangesTheFile(t *testing.T) (root string, env []string, head string) {
	t.Helper()
	root, env, head = committedRepo(t)
	full := startReview(t, root, env)
	r := reviewRun(t, root, env, resultsFor(t, full, nil), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "record")
	support.Git(t, root, "checkout", "-q", "main")
	support.Write(t, root, map[string]string{"src/app.py": "def total(xs):\n    return sum(xs or [])\n"})
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "main changes the change's file")
	support.Git(t, root, "checkout", "-q", "feat")
	return root, env, head
}

// dueThenConfirmed is the review due until a confirmation whose diff holds
// src/app.py, then done.
func dueThenConfirmed(t *testing.T, root string, env []string, head string) {
	t.Helper()
	p := reviews(t, root)["prism"]
	lddtest.Equal(t, []any{p["done"], p["pending"]}, []any{false, fixPending(head[:12])}, "the reviewed file the change had changed is the change's own")
	c := startAt(t, root, env, head)
	for _, f := range c["facets"].([]any) {
		lddtest.Match(t, f.(map[string]any)["prompt"].(string), `(?m)^----- FILE src/app\.py -----$`, "the confirmation's diff holds the file")
	}
	r := reviewRun(t, root, env, resultsFor(t, c, nil), "record", "--subject", c["subject"].(string), "--base", head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true)
}

func TestReviewMergeTakingTheDefaultBranchsVersionOfAReviewedFileIsConfirmed(t *testing.T) {
	t.Parallel()
	root, env, head := reviewedThenMainChangesTheFile(t)
	support.Git(t, root, "merge", "-q", "--no-edit", "-X", "theirs", "main")
	dueThenConfirmed(t, root, env, head)
}

func TestReviewSettingAReviewedFileBackToTheDefaultBranchsIsConfirmed(t *testing.T) {
	t.Parallel()
	root, env, head := reviewedThenMainChangesTheFile(t)
	support.Git(t, root, "merge", "-q", "--no-edit", "-X", "ours", "main")
	lddtest.Equal(t, reviews(t, root)["prism"]["done"], true, "the merge kept the reviewed file")
	support.Write(t, root, map[string]string{"src/app.py": "def total(xs):\n    return sum(xs or [])\n"})
	support.Git(t, root, "commit", "-q", "-am", "back to main's")
	dueThenConfirmed(t, root, env, head)
}

// status and `start --base` measure a confirmation by one function: while
// status names a confirmation, start starts one; once start refuses it as
// too large, status says a full review is due.
func TestReviewStatusAndStartAgreeAtTheCap(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	full := startReview(t, root, env)
	r := reviewRun(t, root, env, resultsFor(t, full, nil), "record", "--subject", full["subject"].(string))
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	seen := map[bool]bool{}
	for n := 3270; n <= 3360; n += 5 {
		support.Write(t, root, map[string]string{"src/big.py": strings.Repeat("x = 'a long enough line of code to fill the prompt'\n", n)})
		pending, _ := reviews(t, root)["prism"]["pending"].(string)
		start := reviewRun(t, root, env, "", "start", "--json", "--base", head)
		tooLarge := strings.Contains(pending, "cap of one native review")
		seen[tooLarge] = true
		if tooLarge != (start.Code != 0) {
			t.Errorf("%d lines: status %q, but start --base exits %d: %s", n, pending, start.Code, start.Stderr)
		}
	}
	lddtest.Equal(t, seen, map[bool]bool{false: true, true: true}, "the sizes straddle the cap")
}
