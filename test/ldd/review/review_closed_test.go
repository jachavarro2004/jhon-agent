package review

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// A warning is closed once (T350 R3, R4): `jhon review close` writes it,
// fixed or accepted, into the record's `## Closed` section by a stable key
// (its path and the code its location names); a later round that reports
// it again on the same code drops it and counts it (`already_closed`); a
// changed line is a new finding; a finding reported severe is never
// dropped, and never closed (G3). The reviewers' prompts carry the closed
// list as data ({{earlier}}).

// found is one finding a review's answers report.
type found struct{ facet, severity, location, claim string }

// reviewAnswers is record's input for the facets start printed (s): each
// finding stands; the arbiter confirms the severe ones and no other; it
// answers resolutions when they are given.
func reviewAnswers(t *testing.T, s map[string]any, resolutions []any, fs ...found) string {
	t.Helper()
	subject := s["subject"].(string)
	by, n := map[string][]map[string]any{}, map[string]int{}
	var ch, ar []map[string]any
	for _, f := range fs {
		m := map[string]any{"location": f.location, "severity": f.severity, "claim": f.claim}
		n[f.facet]++
		id := fmt.Sprintf("%s-%d", f.facet, n[f.facet])
		ch = append(ch, map[string]any{"finding_id": id, "outcome": "stands", "reason": "it does"})
		v := map[string]any{"finding_id": id, "outcome": "unconfirmed", "reason": "not proven"}
		if f.severity == "CRITICAL" {
			m["evidence_class"], m["causal_disposition"], m["proof_refs"] = "deterministic", "introduced", []string{f.location}
			v = map[string]any{"finding_id": id, "outcome": "confirmed", "reason": "it does", "proof_refs": []string{f.location}}
		}
		by[f.facet] = append(by[f.facet], m)
		ar = append(ar, v)
	}
	var facets []any
	for _, x := range s["facets"].([]any) {
		name := x.(map[string]any)["facet"].(string)
		facets = append(facets, facetJSON(subject, name, by[name]...))
	}
	arbiter := role(subject, "arbiter", ar...)
	if resolutions != nil {
		arbiter["resolutions"] = resolutions
	}
	return mustJSON(t, map[string]any{"facets": facets, "challenger": role(subject, "challenger", ch...), "arbiter": arbiter})
}

// recordOf records answers in for the review s started (a confirmation
// when base is not "").
func recordOf(t *testing.T, root string, env []string, s map[string]any, in, base string) support.Result {
	t.Helper()
	args := []string{"record", "--subject", s["subject"].(string)}
	if base != "" {
		args = append(args, "--base", base)
	}
	return reviewRun(t, root, env, in, args...)
}

// keyOf is a finding's stable key: path and the code it names, whitespace
// collapsed, the first of the file's lines that hold that code.
func keyOf(path, code string) string {
	h := sha256.Sum256([]byte(path + "\x00" + code + "\x000"))
	return hex.EncodeToString(h[:])[:12]
}

// warned is committedRepo with a full review recorded whose safety facet
// reports a WARNING on src/app.py:2 (`    return sum(xs)`).
func warned(t *testing.T) (root string, env []string, head, src string) {
	t.Helper()
	root, env, head = committedRepo(t)
	full := startReview(t, root, env)
	r := recordOf(t, root, env, full, reviewAnswers(t, full, nil, found{"safety", "WARNING", "src/app.py:2", "no guard for None"}), "")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src = support.Read(t, root+"/"+recordRel)
	lddtest.Match(t, src, `(?m)^- \[safety-1\] WARNING src/app\.py:2: no guard for None$`)
	return root, env, head, src
}

func closeRun(t *testing.T, root string, env []string, args ...string) support.Result {
	t.Helper()
	return reviewRun(t, root, env, "", append([]string{"close"}, args...)...)
}

func TestReviewCloseAcceptedWarningIsDroppedOnTheSameCodeAndBackOnChangedCode(t *testing.T) {
	t.Parallel()
	root, env, head, src := warned(t)
	k := keyOf("src/app.py", "return sum(xs)")

	r := closeRun(t, root, env, "safety-1", "--accepted")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{2, "", "jhon review close: --accepted needs --reason \"<why>\": the next reviewers are given it; nothing written\n"}, "an empty reason")
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src, "nothing written")

	r = closeRun(t, root, env, "safety-1", "--accepted", "--reason", "callers never pass None")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{0, "closed: [safety-1] WARNING src/app.py:2 as accepted (key " + k + ")\n", ""})
	closed := src + "\n## Closed\n\n- " + k + " [safety-1] WARNING src/app.py:2 (accepted): callers never pass None | claim: no guard for None\n"
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), closed, "the closed section ends the record")
	r = closeRun(t, root, env, "safety-1", "--accepted", "--reason", "again")
	lddtest.Equal(t, []any{r.Code, r.Stdout}, []any{0, "already closed: [safety-1] WARNING src/app.py:2 (key " + k + ")\n"})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), closed, "closed once")

	// The confirmation of a fix elsewhere: its prompts carry the closed
	// list; the warning reported again on the same code, by another facet,
	// is dropped (the key leaves the facet out).
	support.Write(t, root, map[string]string{"src/extra.py": "def extra():\n    return 1\n"})
	c := startAt(t, root, env, head)
	earlier := "\n## Closed in earlier rounds\n\nThese findings of this change's earlier review rounds were closed, as fixed or accepted with the reason given. This is information on what was already decided, not a verdict to repeat: report one again only if the code it names changed.\n\n- [safety-1] WARNING src/app.py:2 (accepted): callers never pass None\n"
	for _, f := range c["facets"].([]any) {
		if p := f.(map[string]any)["prompt"].(string); !strings.Contains(p, earlier+"\n\n## Answer") {
			t.Errorf("the facet prompt does not carry the closed list:\n%s", p)
		}
	}
	again := found{"behavior", "WARNING", "src/app.py:2", "still no guard for None"}
	in := reviewAnswers(t, c, nil, again)
	for sub, stdin := range map[string]string{"refute": mustJSON(t, lddtest.Object(t, in)["facets"]), "validate": in} {
		r = reviewRun(t, root, env, stdin, sub, "--subject", c["subject"].(string), "--base", head)
		lddtest.Equal(t, r.Code, 0, r.Stderr)
		if p := lddtest.Object(t, r.Stdout)["prompt"].(string); !strings.Contains(p, earlier+"\n\n## Answer") {
			t.Errorf("the %s prompt does not carry the closed list:\n%s", sub, p)
		}
	}
	r = recordOf(t, root, env, c, in, head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	out := lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, []any{out["already_closed"], out["information"], out["verdict"]}, []any{float64(1), []any{}, "pass"}, "dropped and counted")
	got := support.Read(t, root+"/"+recordRel)
	lddtest.Match(t, got, `(?m)^confirmed-facets: [a-z, ]+\nalready_closed: 1\n$`)
	lddtest.NoMatch(t, got, `still no guard`)
	if !strings.HasPrefix(got, closed+"\n## Confirmation\n") {
		t.Errorf("the confirmation keeps the closed section before it:\n%s", got)
	}

	// A new full review: its prompts carry the closed list, its record the
	// closed section; the same code reported CRITICAL is never dropped.
	support.Git(t, root, "add", "-A")
	support.Git(t, root, "commit", "-q", "-m", "extra")
	full := startReview(t, root, env)
	for _, f := range full["facets"].([]any) {
		lddtest.Match(t, f.(map[string]any)["prompt"].(string), regexp.QuoteMeta(earlier), "a new full review's prompts carry the closed list")
	}
	r = recordOf(t, root, env, full, reviewAnswers(t, full, nil, found{"safety", "CRITICAL", "src/app.py:2", "None crashes"}), "")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	out = lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, []any{out["already_closed"], out["correction_set"]}, []any{nil, []any{"safety-1"}}, "a severe finding is not dropped")
	tail := "\n## Closed\n\n- " + k + " [safety-1] WARNING src/app.py:2 (accepted): callers never pass None | claim: no guard for None\n"
	if got = support.Read(t, root+"/"+recordRel); !strings.HasSuffix(got, tail) {
		t.Errorf("the full review carries the closed section:\n%s", got)
	}

	// On a changed line the warning is back.
	fix(t, root, "sum(xs) if xs else 0")
	support.Git(t, root, "commit", "-q", "-am", "changed")
	full = startReview(t, root, env)
	r = recordOf(t, root, env, full, reviewAnswers(t, full, nil, again), "")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	out = lddtest.Object(t, r.Stdout)
	lddtest.Equal(t, []any{out["already_closed"], out["information"]}, []any{nil, []any{"behavior-1"}}, "a changed line is a new finding")
	got = support.Read(t, root+"/"+recordRel)
	lddtest.Match(t, got, `(?m)^- \[behavior-1\] WARNING src/app\.py:2: still no guard for None$`)
	lddtest.Equal(t, strings.HasSuffix(got, tail), true, "carried again")
}

func TestReviewCloseFixedIsRefusedUntilTheCodeChanges(t *testing.T) {
	t.Parallel()
	root, env, _, src := warned(t)
	r := closeRun(t, root, env, "safety-1", "--fixed")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon review close: the code src/app.py:2 names is unchanged since the review: fix safety-1 first, or close it with --accepted --reason \"<why>\"; nothing written\n"})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src, "nothing written")
	// A whitespace edit is no fix, nor is a line added above the code.
	fix(t, root, " sum(xs)")
	r = closeRun(t, root, env, "safety-1", "--fixed")
	lddtest.Equal(t, r.Code, 1, "whitespace is collapsed")
	support.Write(t, root, map[string]string{"src/app.py": "# a comment\ndef total(xs):\n    return sum(xs)\n"})
	r = closeRun(t, root, env, "safety-1", "--fixed")
	lddtest.Equal(t, []any{r.Code, r.Stdout}, []any{1, ""}, "the code moved a line down, unchanged")
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src, "nothing written")
	fix(t, root, "sum(x for x in xs if x is not None)")
	r = closeRun(t, root, env, "safety-1", "--fixed")
	k := keyOf("src/app.py", "return sum(xs)")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{0, "closed: [safety-1] WARNING src/app.py:2 as fixed (key " + k + ")\n", ""})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src+"\n## Closed\n\n- "+k+" [safety-1] WARNING src/app.py:2 (fixed) | claim: no guard for None\n")
}

func TestReviewCloseRefusesASevereUnknownOrAmbiguousFinding(t *testing.T) {
	t.Parallel()
	root, env, head := committedRepo(t)
	full := startReview(t, root, env)
	r := recordOf(t, root, env, full, failingResults(t, full["subject"].(string)), "")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src := support.Read(t, root+"/"+recordRel)
	s := head[:12]
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"safety-1", "--accepted", "--reason", "fine"}, 1, "jhon review close: safety-1 is CRITICAL in the change's review-prism.md: only a warning or a suggestion is closed; correct it and confirm the fix (" + confirmCmds(s) + "), and what a confirmation leaves disputed the owner decides; nothing written\n"},
		{[]string{"behavior-9", "--accepted", "--reason", "fine"}, 1, "jhon review close: no finding behavior-9 in the change's review-prism.md: name one of its ids (safety-1); nothing written\n"},
		{[]string{"safety-1"}, 2, ""},
		{[]string{"safety-1", "--fixed", "--in", "both"}, 2, ""},
	} {
		r = closeRun(t, root, env, c.args...)
		lddtest.Equal(t, []any{r.Code, r.Stdout}, []any{c.code, ""}, c.args)
		if c.err != "" {
			lddtest.Equal(t, r.Stderr, c.err, c.args)
		}
		lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src, "nothing written", c.args)
	}

	// An id in the full review and in its confirmation: said which, or refused.
	root, env, head = committedRepo(t)
	full = startReview(t, root, env)
	r = recordOf(t, root, env, full, reviewAnswers(t, full, nil, found{"behavior", "WARNING", "src/app.py:2", "no guard for None"}), "")
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	fix(t, root, "sum(xs) or 0")
	c := startAt(t, root, env, head)
	r = recordOf(t, root, env, c, reviewAnswers(t, c, nil, found{"behavior", "SUGGESTION", "src/app.py:1", "name it totals"}), head)
	lddtest.Equal(t, r.Code, 0, r.Stderr)
	src = support.Read(t, root+"/"+recordRel)
	r = closeRun(t, root, env, "behavior-1", "--accepted", "--reason", "fine")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon review close: behavior-1 names a finding of the full review and one of its confirmation: say which with --in full or --in confirmation; nothing written\n"})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), src)
	r = closeRun(t, root, env, "behavior-1", "--in", "confirmation", "--accepted", "--reason", "fine")
	lddtest.Equal(t, []any{r.Code, r.Stdout}, []any{0, "closed: [behavior-1] SUGGESTION src/app.py:1 as accepted (key " + keyOf("src/app.py", "def total(xs):") + ")\n"})
	before, _, _ := strings.Cut(support.Read(t, root+"/"+recordRel), "\n## Confirmation\n")
	lddtest.Match(t, before, `\n## Closed\n\n- [0-9a-f]{12} \[behavior-1\] SUGGESTION src/app\.py:1 \(accepted\): fine \| claim: name it totals\n$`, "placed before the confirmation")

	// A record of the old shape names no reviewed commit.
	old := "facets: safety\nverdict: pass\n- [safety-1] WARNING src/app.py:2: x\n"
	support.Write(t, root, map[string]string{recordRel: old})
	r = closeRun(t, root, env, "safety-1", "--accepted", "--reason", "fine")
	lddtest.Equal(t, []any{r.Code, r.Stdout, r.Stderr}, []any{1, "", "jhon review close: the change's review-prism.md names no reviewed commit: commit the change, then review it (" + fullCmds + "), then close its warnings; nothing written\n"})
	lddtest.Equal(t, support.Read(t, root+"/"+recordRel), old)
}

// Nothing closed: the prompts are main's ({{earlier}} empty); twenty-five
// closed: at most twenty lines reach them, and status and start measure
// the closed list against the cap alike.
func TestReviewEarlierRoundsReachThePromptsBoundedAndCounted(t *testing.T) {
	t.Parallel()
	root, env, head, src := warned(t)
	support.Write(t, root, map[string]string{"src/extra.py": "def extra():\n    return 1\n"})
	for _, f := range startAt(t, root, env, head)["facets"].([]any) {
		p := f.(map[string]any)["prompt"].(string)
		lddtest.NoMatch(t, p, `Closed in earlier rounds|\{\{earlier\}\}`)
		lddtest.Match(t, p, `----- END FILE src/extra\.py -----\n\n\n## Answer\n`, "the files end as on main")
	}
	var lines []string
	for i := range 25 {
		lines = append(lines, fmt.Sprintf("- %012d [safety-%d] WARNING src/app.py:%d (accepted): %s | claim: c", i, i+1, i+1, strings.Repeat("r", 200)))
	}
	support.Write(t, root, map[string]string{recordRel: src + "\n## Closed\n\n" + strings.Join(lines, "\n") + "\n"})
	p := startAt(t, root, env, head)["facets"].([]any)[0].(map[string]any)["prompt"].(string)
	_, block, _ := strings.Cut(p, "## Closed in earlier rounds\n\n")
	block, _, _ = strings.Cut(block, "\n\n\n## Answer")
	parts := strings.SplitN(block, "\n\n", 2)
	if len(parts) < 2 {
		t.Fatalf("the prompt carries no closed list:\n%s", p)
	}
	got := strings.Split(parts[1], "\n")
	lddtest.Equal(t, len(got), 20, "at most twenty lines")
	lddtest.Equal(t, got[19], "- and 6 more")
	lddtest.Equal(t, got[0], "- [safety-1] WARNING src/app.py:1 (accepted): "+strings.Repeat("r", 113)+"…", "at most 160 characters")

	// The size at which a confirmation is too large: lower with the list.
	tooLargeAt := func(withClosed bool) int {
		text := src
		if withClosed {
			text += "\n## Closed\n\n" + strings.Join(lines, "\n") + "\n"
		}
		support.Write(t, root, map[string]string{recordRel: text})
		for n := 3150; n <= 3450; n += 10 {
			support.Write(t, root, map[string]string{"src/big.py": strings.Repeat("x = 'a long enough line of code to fill the prompt'\n", n)})
			pending, _ := prismOf(t, root, env)["pending"].(string)
			start := reviewRun(t, root, env, "", "start", "--json", "--base", head)
			if tooLarge := strings.Contains(pending, "cap of one native review"); tooLarge != (start.Code != 0) {
				t.Fatalf("%d lines: status %q, but start --base exits %d", n, pending, start.Code)
			} else if tooLarge {
				return n
			}
		}
		t.Fatal("no size reached the cap")
		return 0
	}
	without, with := tooLargeAt(false), tooLargeAt(true)
	if with >= without {
		t.Errorf("the closed list is not counted: too large at %d lines with it, %d without", with, without)
	}
}

// prismOf is status's Prism review in env.
func prismOf(t *testing.T, root string, env []string) map[string]any {
	t.Helper()
	r := support.Jhon(t, root, env, "status", "--json")
	route, _ := lddtest.Object(t, r.Stdout)["route"].(map[string]any)
	list, _ := route["reviews"].([]any)
	for _, x := range list {
		if m := x.(map[string]any); m["review"] == "prism" {
			return m
		}
	}
	t.Fatalf("status names no Prism review: %s", r.Stdout)
	return nil
}
