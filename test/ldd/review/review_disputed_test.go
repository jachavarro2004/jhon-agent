package review

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// The bound (T350 R5, G4, L448): after the full review and one failed
// confirmation, what is still disputed goes to the owner as a list, not to
// another round. With disputed findings a further confirmation and a new
// full review are refused (a full review the engine makes due aside),
// status and the merge check list them with the owner's two commands, and
// the merge waits; `jhon accept finding <name>` decides one, `jhon accept
// round` allows exactly one more confirmation.

// fullName is the name the owner types for a finding of the full review of
// r's correction set: its commit, its id and its key.
func fullName(r, id, key string) string {
	h := sha256.Sum256([]byte("full\x00" + r + "\x00" + id + "\x00" + key))
	return hex.EncodeToString(h[:])[:12]
}

// ownName is the name of a confirmation's own severe finding: its key, its
// severity and its claim.
func ownName(key, severity, claim string) string {
	h := sha256.Sum256([]byte("own\x00" + key + "\x00" + severity + "\x00" + claim))
	return hex.EncodeToString(h[:])[:12]
}

// listOf is the disputed list status prints for the fix since s, each
// line "<name> <SEVERITY> <location>: <claim>".
func listOf(s string, lines ...string) string {
	return "the confirmation of the fix since " + s + " failed and leaves " + strconv.Itoa(len(lines)) + " finding(s) disputed, which go to the owner, not to another review round:\n    - " +
		strings.Join(lines, "\n    - ") + "\nthe owner decides each with `jhon accept finding <name> --change c1 --reason \"<why>\"`, or allows one more confirmation with `jhon accept round --change c1 --reason \"<why>\"`"
}

// disputed is a failed full review (safety-1 CRITICAL on src/app.py:2), a
// fix, and a confirmation that leaves safety-1 unresolved: the name the
// owner types for the finding and the text that lists it.
func disputed(t *testing.T) (root string, env []string, head, key, list string) {
	t.Helper()
	root, env, head = committedRepo(t)
	full := startReview(t, root, env)
	r := recordOf(t, root, env, full, failingResults(t, full["subject"].(string)), "")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	fix(t, root, "sum(xs) or 0")
	confirmFailing(t, root, env, head)
	key = fullName(head, "safety-1", keyOf("src/app.py", "return sum(xs)"))
	return root, env, head, key, listOf(head[:12], key+" CRITICAL src/app.py:2: sum of nothing")
}

// confirmFailing records a confirmation whose arbiter leaves safety-1 unresolved.
func confirmFailing(t *testing.T, root string, env []string, head string) {
	t.Helper()
	c := startAt(t, root, env, head)
	r := recordOf(t, root, env, c, reviewAnswers(t, c, unresolvedAs("unresolved")), head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, lddtest.Object(t, r.Stdout)["verdict"], "fail")
}

func unresolvedAs(outcome string) []any {
	return []any{map[string]any{"finding_id": "safety-1", "outcome": outcome, "reason": "src/app.py:2"}}
}

// roundOf is the key of the record's confirmation block.
func roundOf(t *testing.T, root string) string {
	src := support.Read(t, root+"/"+recordRel)
	h := sha256.Sum256([]byte(src[strings.Index(src, "\n## Confirmation\n")+1:]))
	return hex.EncodeToString(h[:])[:12]
}

// mergeIn is the merge check's reasons naming the Prism review, and its notes, in env.
func mergeIn(t *testing.T, root string, env []string) (prism []string, notes []any) {
	t.Helper()
	o := lddtest.Object(t, support.Jhon(t, root, env, "deliver", "check", "c1", "--json", "--action", "merge").Stdout)
	reasons, _ := o["reasons"].([]any)
	for _, x := range reasons {
		if strings.HasPrefix(x.(string), "Prism review") {
			prism = append(prism, x.(string))
		}
	}
	notes, _ = o["notes"].([]any)
	return prism, notes
}

func TestReviewDisputedFindingsGoToTheOwnerAndHoldEveryFurtherReview(t *testing.T) {
	t.Parallel()
	root, env, head, key, list := disputed(t)
	src := support.Read(t, root+"/"+recordRel)
	p := prismOf(t, root, env)
	lddtest.Equal(t, []any{p["done"], p["pending"]}, []any{false, list}, "status lists the disputed findings")
	if out := support.Jhon(t, root, env, "status").Stdout; !strings.Contains(out, "review      Prism review due (risk high): "+list+"\n") {
		t.Errorf("jhon status does not list them:\n%s", out)
	}
	prism, _ := mergeIn(t, root, env)
	if len(prism) != 1 || !strings.HasSuffix(prism[0], "): "+list+".") {
		t.Errorf("the merge check: %q", prism)
	}

	// A further confirmation, and a new full review, are refused; nothing written.
	r := reviewRun(t, root, env, "", "start", "--json", "--base", head)
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon review start: " + list + "\n"}, "a second confirmation")
	sub, _ := freezeOf(t, root, env, "--base", head)
	r = reviewRun(t, root, env, cleanResults(t, sub), "record", "--subject", sub, "--base", head)
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon review record: " + list + "; nothing written\n"})
	r = reviewRun(t, root, env, "", "start", "--json")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon review start: " + list + "\n"}, "a new full review")
	sub, _ = freezeOf(t, root, env)
	r = reviewRun(t, root, env, cleanResults(t, sub), "record", "--subject", sub)
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon review record: " + list + "; nothing written\n"})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src, "nothing written")
	// Closing it names what works while it is held: the owner's command.
	r = closeRun(t, root, env, "safety-1", "--accepted", "--reason", "fine")
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{1, "jhon review close: safety-1 is CRITICAL in the change's review-prism.md: only a warning or a suggestion is closed; a failed confirmation left it disputed: the owner decides it with `jhon accept finding " + key + " --change c1 --reason \"<why>\"`; nothing written\n"})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src, "nothing written")

	// The owner's acceptance takes only a disputed finding.
	r = support.Jhon(t, root, env, "accept", "finding", "0123456789ab", "--reason", "fine")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon accept: finding 0123456789ab takes only what a failed confirmation of c1 leaves disputed (it would take: " + key + "); nothing written\n"})
	r = support.Jhon(t, root, env, "accept", "finding", key, "--reason", "an empty list sums to 0 by contract")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{0, "accepted: the disputed finding " + key + " of c1 (CRITICAL src/app.py:2) is decided by the owner: an empty list sums to 0 by contract\n", ""})
	day := time.Now().UTC().Format("2006-01-02")
	p = prismOf(t, root, env)
	lddtest.Equal(t, []any{p["done"], p["record"]}, []any{true, "review-prism.md (facets: safety, behavior; verdict: fail; fix since " + head[:12] + " confirmed but for 1 finding(s) the owner accepted)"})
	note := "finding of c1 at " + key + ": accepted with `jhon accept` on " + day + ": an empty list sums to 0 by contract"
	prism, notes := mergeIn(t, root, env)
	lddtest.Equal(t, len(prism), 0, "the merge check holds no Prism review")
	if !lddtest.AnyMatch(notes, "^"+regexp.QuoteMeta(note)+"$") {
		t.Errorf("the merge check does not note the acceptance: %v", notes)
	}
	if st := lddtest.Object(t, support.Jhon(t, root, env, "status", "c1", "--json").Stdout); !lddtest.AnyMatch(st["notes"], "^"+regexp.QuoteMeta(note)+"$") {
		t.Errorf("status does not note the acceptance: %v", st["notes"])
	}
	r = support.Jhon(t, root, env, "accept", "round", "--reason", "x")
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{1, "jhon accept: round takes only what a failed confirmation of c1 leaves disputed (it would take: none: no failed confirmation of c1 leaves a finding disputed); nothing written\n"})
}

func TestReviewAcceptRoundAllowsExactlyOneMoreConfirmation(t *testing.T) {
	t.Parallel()
	root, env, head, _, list := disputed(t)
	round := roundOf(t, root)
	r := support.Jhon(t, root, env, "accept", "round", "--reason", "one more try")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{0, "accepted: one more confirmation of c1 after its failed one (round " + round + "): one more try\n", ""})

	// One more confirmation runs; failing again, the bound holds again.
	fix(t, root, "sum(xs) or -1")
	confirmFailing(t, root, env, head)
	src := support.Read(t, root+"/"+recordRel)
	lddtest.Match(t, src, `(?m)^unresolved: safety-1\nallowed-by: round `+round+`$`, "the block names the allowance it ran on")
	r = reviewRun(t, root, env, "", "start", "--json", "--base", head)
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{1, "jhon review start: " + list + "\n"}, "the allowance is used up")

	// Allowed again, the confirmation resolves it: done, the allowance noted.
	second := roundOf(t, root)
	lddtest.Equal(t, support.Jhon(t, root, env, "accept", "round", "--reason", "last try").Code, 0)
	c := startAt(t, root, env, head)
	r = recordOf(t, root, env, c, reviewAnswers(t, c, unresolvedAs("resolved")), head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.Equal(t, prismOf(t, root, env)["done"], true)
	lddtest.Match(t, support.Read(t, root+"/"+recordRel), `(?m)^allowed-by: round `+round+`\nallowed-by: round `+second+`$`, "every allowance stays in the record")
	_, notes := mergeIn(t, root, env)
	for _, k := range []string{round, second} {
		if !lddtest.AnyMatch(notes, "^round of c1 at "+k+": accepted with `jhon accept` on .*$") {
			t.Errorf("the merge check does not note the round %s it relied on: %v", k, notes)
		}
	}
}

// An acceptance decides the finding the owner saw, nothing else on that
// code: a later confirmation's other CRITICAL on the same unchanged line
// is a new dispute.
func TestReviewAcceptedFindingDoesNotDecideAnotherFindingOnTheSameCode(t *testing.T) {
	t.Parallel()
	root, env, head, name, _ := disputed(t)
	lddtest.Equal(t, support.Jhon(t, root, env, "accept", "finding", name, "--reason", "fine by contract").Code, 0)
	fix(t, root, "sum(xs) or 1")
	c := startAt(t, root, env, head)
	r := recordOf(t, root, env, c, reviewAnswers(t, c, unresolvedAs("unresolved"), found{"behavior", "CRITICAL", "src/app.py:2", "an injection"}), head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src := support.Read(t, root+"/"+recordRel)
	lddtest.Match(t, src, `(?m)^allowed-by: finding `+name+`$`, "the acceptance that lifted the hold is named")
	other := ownName(keyOf("src/app.py", "return sum(xs) or 1"), "CRITICAL", "an injection")
	p := prismOf(t, root, env)
	lddtest.Equal(t, []any{p["done"], p["pending"]}, []any{false, listOf(head[:12], other+" CRITICAL src/app.py:2: an injection")}, "the accepted one stays decided, the other is listed")
	prism, _ := mergeIn(t, root, env)
	lddtest.Equal(t, len(prism), 1, "the merge waits")
}

// An accepted finding of the correction set stays decided through a later
// confirmation that leaves it unresolved again; after a new full review an
// old acceptance decides nothing.
func TestReviewAcceptedFindingStaysDecidedUntilANewFullReview(t *testing.T) {
	t.Parallel()
	root, env, head, name, _ := disputed(t)
	lddtest.Equal(t, support.Jhon(t, root, env, "accept", "finding", name, "--reason", "fine").Code, 0)
	fix(t, root, "sum(xs) or 3")
	confirmFailing(t, root, env, head)
	lddtest.Equal(t, prismOf(t, root, env)["done"], true, "still decided")

	// A rewritten history: the full review of the new commit, the same
	// finding on the same code, a confirmation that leaves it unresolved.
	fix(t, root, "sum(xs)")
	support.Git(t, root, "commit", "-q", "--amend", "-m", "amended")
	full := startReview(t, root, env)
	lddtest.Equal(t, recordOf(t, root, env, full, failingResults(t, full["subject"].(string)), "").Code, 0)
	amended := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	fix(t, root, "sum(xs) or 4")
	confirmFailing(t, root, env, amended)
	again := fullName(amended, "safety-1", keyOf("src/app.py", "return sum(xs)"))
	lddtest.Equal(t, prismOf(t, root, env)["pending"], listOf(amended[:12], again+" CRITICAL src/app.py:2: sum of nothing"), "the old acceptance decides nothing")
}

// Two criticals on one line are two names: one acceptance decides one.
func TestReviewTwoCriticalsOnOneLineAreTwoNames(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	full := startReview(t, root, env)
	lddtest.Equal(t, recordOf(t, root, env, full, reviewAnswers(t, full, nil, found{"safety", "CRITICAL", "src/app.py:2", "sum of nothing"}, found{"safety", "CRITICAL", "src/app.py:2", "no type check"}), "").Code, 0)
	fix(t, root, "sum(xs) or 0")
	c := startAt(t, root, env, head)
	both := []any{map[string]any{"finding_id": "safety-1", "outcome": "unresolved", "reason": "r"}, map[string]any{"finding_id": "safety-2", "outcome": "unresolved", "reason": "r"}}
	lddtest.Equal(t, recordOf(t, root, env, c, reviewAnswers(t, c, both), head).Code, 0)
	k := keyOf("src/app.py", "return sum(xs)")
	one, two := fullName(head, "safety-1", k), fullName(head, "safety-2", k)
	lddtest.Equal(t, prismOf(t, root, env)["pending"], listOf(head[:12], one+" CRITICAL src/app.py:2: sum of nothing", two+" CRITICAL src/app.py:2: no type check"))
	lddtest.Equal(t, support.Jhon(t, root, env, "accept", "finding", one, "--reason", "fine").Code, 0)
	lddtest.Equal(t, prismOf(t, root, env)["pending"], listOf(head[:12], two+" CRITICAL src/app.py:2: no type check"), "one acceptance decides one")
}

// The engine itself makes a full review due: a rewritten history.
func TestReviewDisputedThenRebasedAllowsAFullReview(t *testing.T) {
	t.Parallel()
	root, env, head, _, _ := disputed(t)
	support.Git(t, root, "commit", "-q", "--amend", "-m", "amended")
	lddtest.Equal(t, prismOf(t, root, env)["pending"], rebasedPending(head[:12]))
	r := reviewRun(t, root, env, "", "start", "--json")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	sub := lddtest.Object(t, r.Stdout)["subject"].(string)
	r = reviewRun(t, root, env, cleanResults(t, sub), "record", "--subject", sub)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	lddtest.NoMatch(t, support.Read(t, root+"/"+recordRel), `## Confirmation`, "the full review replaces the record")
}

// A confirmation that fails only for an unavailable facet disputes nothing:
// it stays confirmable, as on main.
func TestReviewConfirmationFailingOnAnUnavailableFacetStaysConfirmable(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	full := startReview(t, root, env)
	lddtest.Equal(t, recordOf(t, root, env, full, resultsFor(t, full, nil), "").Code, 0)
	fix(t, root, "sum(xs) or 0")
	c := startAt(t, root, env, head)
	sub := c["subject"].(string)
	gone := facetJSON(sub, "safety")
	gone["inspection"] = map[string]any{"status": "unavailable", "paths": []string{}, "reason": "timed out"}
	in := mustJSON(t, map[string]any{"facets": []any{gone, facetJSON(sub, "behavior")}, "challenger": role(sub, "challenger"), "arbiter": role(sub, "arbiter")})
	r := recordOf(t, root, env, c, in, head)
	lddtest.Equal(t, []any{r.Code, lddtest.Object(t, r.Stdout)["verdict"]}, []any{0, "fail"}, r.Stderr)
	lddtest.Equal(t, prismOf(t, root, env)["pending"], "the confirmation of the fix since "+head[:12]+" in review-prism.md has verdict fail: correct what it lists, then confirm again: "+confirmCmds(head[:12]))
	lddtest.Equal(t, reviewRun(t, root, env, "", "start", "--json", "--base", head).Code, 0, "confirmable")
}

// The engine itself makes a full review due: a fix over the cap. That full
// review is allowed and replaces the record.
func TestReviewDisputedThenAFixOverTheCapAllowsAFullReview(t *testing.T) {
	t.Parallel()
	root, env, head, _, _ := disputed(t)
	support.Write(t, root, map[string]string{"src/big.py": strings.Repeat("x = 'a long enough line of code to fill the prompt'\n", 9000)})
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "a large fix")
	pending, _ := prismOf(t, root, env)["pending"].(string)
	lddtest.Match(t, pending, `^the fix since the full review of `+head[:12]+` is ~\d+ tokens, over the 100000-token cap of one native review: a full review is due: `+regexp.QuoteMeta(fullCmds)+`$`)
	r := reviewRun(t, root, env, "", "start", "--json")
	lddtest.Equal(t, []any{r.Code, r.Stderr}, []any{0, ""}, "the full review starts")
	sub, _ := freezeOf(t, root, env)
	r = reviewRun(t, root, env, cleanResults(t, sub), "record", "--subject", sub)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	got := support.Read(t, root+"/"+recordRel)
	lddtest.NoMatch(t, got, `## Confirmation|CRITICAL`, "the full review replaces the record")
	lddtest.Match(t, got, `(?m)^verdict: pass\n(?s:.*)^reviewed: [0-9a-f]{40}$`)
	lddtest.Equal(t, prismOf(t, root, env)["done"], true)
}

// An agent that deletes the failed confirmation's block by hand does not
// reset the bound into a pass: the fix is pending a confirmation again,
// nothing reads as done, and the merge still waits.
func TestReviewHandDeletedConfirmationLeavesTheFixPending(t *testing.T) {
	t.Parallel()
	root, env, head, _, _ := disputed(t)
	src := support.Read(t, root+"/"+recordRel)
	support.Write(t, root, map[string]string{recordRel: src[:strings.Index(src, "\n## Confirmation\n")+1]})
	p := prismOf(t, root, env)
	lddtest.Equal(t, []any{p["done"], p["pending"]}, []any{false, fixPendingAfterFail(head[:12])})
	prism, _ := mergeIn(t, root, env)
	if len(prism) != 1 || !strings.HasSuffix(prism[0], "): "+fixPendingAfterFail(head[:12])+".") {
		t.Errorf("the merge check: %q", prism)
	}
}
