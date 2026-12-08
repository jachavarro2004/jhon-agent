package ldd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/contract"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
)

// A change's review closes (T350, delivery 1). A full review of a committed
// tree records the commit it reviewed (`reviewed:`); after it, a fix does
// not void the review but needs a confirmation: one review of only the diff
// since that commit (`--base <reviewed commit>`), written into the same
// review-prism.md as its `## Confirmation` block, which a later confirmation
// replaces. The pass holds on a full review with verdict pass whose subject
// holds (as before), or on a full review whose commit is an ancestor of HEAD
// and a passing confirmation of the present diff since that commit that
// resolves every finding of the full review's correction set. A
// confirmation alone never passes (G1); a fix over the native prompt cap
// makes a full review due (G2). A record with no `reviewed:` line reads as
// before.

const confirmHead = "\n## Confirmation\n"

// FullCmds are the commands of a full review.
const FullCmds = "`jhon_review` in pi, `jhon review run` in Claude Code, or `jhon review start`"

// ConfirmCmds are the commands of a confirmation of the fix since s.
func ConfirmCmds(s string) string {
	return "`jhon_review` with base " + s + " in pi, `jhon review run --base " + s + "` in Claude Code, or `jhon review start --base " + s + "`"
}

// Rebased is why a full review is due when its commit s left the branch.
func Rebased(s string) string {
	return "the reviewed commit " + s + " is no longer in this branch's history (rebased or amended): a full review is due: " + FullCmds
}

// TooLarge is why a fix since s, of about n tokens, is no confirmation.
func TooLarge(s string, n int) string {
	return fmt.Sprintf("the fix since the full review of %s is ~%d tokens, over the %d-token cap of one native review: a full review is due: %s", s, n, PromptTokenCap, FullCmds)
}

// recordParts are a record's full review (up to its first section) and its
// confirmation block ("" when none).
func recordParts(src string) (head, conf string) {
	if i := strings.Index(src, confirmHead); i >= 0 {
		src, conf = src[:i+1], src[i+1:]
	}
	if i := strings.Index(src, "\n## "); i >= 0 {
		return src[:i+1], conf
	}
	return src, conf
}

// recordKey is the value of the first `key:` line of text, "" when none.
func recordKey(text, key string) string {
	for _, l := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimRight(l, "\r"), key+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// reviewedOf is the commit a full review names (`reviewed:`), "" when it
// names none or a facet of it was unavailable (no full review, T350 A).
func reviewedOf(src string) string {
	head, _ := recordParts(src)
	if before, _, _ := strings.Cut(src, confirmHead); strings.Contains(before, "\n## Unavailable facets\n") {
		return ""
	}
	return recordKey(head, "reviewed")
}

// Correction is a finding of a full review's correction set: its id and
// its line in the record.
type Correction struct{ ID, Line string }

// Corrections are the correction set of the full review src records.
func Corrections(src string) []Correction {
	before, _, _ := strings.Cut(src, confirmHead)
	_, body, ok := strings.Cut(before, "\n## Correction set\n")
	if !ok {
		return nil
	}
	body, _, _ = strings.Cut(body, "\n## ")
	var out []Correction
	for _, l := range strings.Split(body, "\n") {
		if line, ok := strings.CutPrefix(l, "- ["); ok {
			if id, _, ok := strings.Cut(line, "]"); ok {
				out = append(out, Correction{id, l})
			}
		}
	}
	return out
}

// CorrectionsBlock is what a confirmation's prompts carry of the full
// review of s (T350 C): its correction set, and for the arbiter how to
// answer each; "" when the set is empty.
func CorrectionsBlock(s string, set []Correction, arbiter bool) string {
	if len(set) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Correction set of the full review of %s\n\nThe diff above is the fix since that review. For each finding below, judge whether the fix resolves it.\n\n", s)
	for _, c := range set {
		b.WriteString(c.Line + "\n")
	}
	if arbiter {
		fmt.Fprintf(&b, "\nBeside `results`, answer `\"resolutions\": [{\"finding_id\": \"%s\", \"outcome\": \"resolved\", \"reason\": \"...\"}]`, one per finding of this set: `resolved` only when the content above proves the fix resolves it, else `unresolved`.\n", set[0].ID)
	}
	return b.String()
}

// Resolve reads the arbiter's resolution of each finding of set: the ones
// resolved and the ones not; the error names what is missing.
func Resolve(arbiter *RoleResult, set []Correction) (resolved, unresolved []string, err error) {
	if len(set) == 0 {
		return nil, nil, nil
	}
	ids := []string{}
	for _, c := range set {
		ids = append(ids, c.ID)
	}
	if arbiter == nil || arbiter.Resolutions == nil {
		return nil, nil, errors.New("the full review's correction set (" + strings.Join(ids, ", ") + ") needs the arbiter's `resolutions`, one per finding, resolved or unresolved")
	}
	seen := map[string]bool{}
	for _, v := range arbiter.Resolutions {
		switch {
		case !slices.Contains(ids, v.FindingID) || seen[v.FindingID]:
			return nil, nil, fmt.Errorf("the arbiter's resolutions name %q, not once a finding of the correction set (%s)", v.FindingID, strings.Join(ids, ", "))
		case v.Outcome != "resolved" && v.Outcome != "unresolved" || strings.TrimSpace(v.Reason) == "":
			return nil, nil, fmt.Errorf("the arbiter's resolution of %s is not resolved or unresolved with a reason", v.FindingID)
		case v.Outcome == "resolved":
			resolved = append(resolved, v.FindingID)
		default:
			unresolved = append(unresolved, v.FindingID)
		}
		seen[v.FindingID] = true
	}
	for _, id := range ids {
		if !seen[id] {
			return nil, nil, errors.New("the arbiter's resolutions give none for " + id)
		}
	}
	return resolved, unresolved, nil
}

// ConfirmBase is the commit change's full review names when base resolves
// to it: the base of a confirmation; "" for any other base.
func ConfirmBase(top, change, base string) string {
	src := readRecord(top, change)
	r := reviewedOf(src)
	if r == "" || base == "" {
		return ""
	}
	if c, ok := gitReads(nil).git(top, "rev-parse", "--verify", "--quiet", base+"^{commit}"); !ok || strings.TrimSpace(c) != r {
		return ""
	}
	return r
}

// ConfirmExempt is what a confirmation's freeze against r leaves out: what
// a review's does (ReviewExempt), and the files a merge of the default
// branch brought since r that the change itself does not change (notMerged,
// T346, T350 D) and had not changed as of r either: a file the reviewed
// commit changed is always confirmed (T350 B1).
func ConfirmExempt(top, r string) map[string]bool {
	out := ReviewExempt(top)
	g := gitReads(nil)
	names, ok := g.git(top, "diff", "--name-only", "--no-renames", r, "--")
	if !ok {
		return out
	}
	reviewed := map[string]bool{}
	if base, _, ok := g.baseOf(top, nil); ok {
		atR, _ := g.git(top, "diff", "--name-only", "--no-renames", g.asOf(top, base, r), r, "--")
		for _, f := range nonEmpty(atR) {
			reviewed[f] = true
		}
	}
	files := nonEmpty(names)
	kept := g.notMerged(top, r, "", files)
	for _, f := range files {
		if !slices.Contains(kept, f) && !reviewed[f] {
			if out == nil {
				out = map[string]bool{}
			}
			out[f] = true
		}
	}
	return out
}

// ConfirmRisk is risk as a confirmation's prompts give it: the reasons of
// the paths its freeze leaves out (exempt) dropped; its facets kept.
func ConfirmRisk(risk Risk, exempt map[string]bool) Risk {
	risk.Reasons = slices.DeleteFunc(slices.Clone(risk.Reasons), func(r Reason) bool { return r.File != "" && exempt[r.File] })
	return risk
}

// ConfirmTokens is a confirmation's size, the one measure status, `jhon
// review start` and `record` hold against the cap (T350 S1): its largest
// facet prompt as start builds it for change (the facet template, the risk
// reasons, the diff, every changed file, the correction set and the tests
// to judge), all but the facet's scope, which agents.yaml holds.
func ConfirmTokens(top, change string, f vcs.Frozen, risk Risk, corrections, earlier string) int {
	t := "{{diff}}{{files}}{{corrections}}{{earlier}}"
	if root, err := contract.Root(); err == nil {
		if b, err := os.ReadFile(filepath.Join(root, "prose", "review", "facet.md")); err == nil {
			t = string(b)
		}
	}
	files, judge, n := FilesBlock(top, f), TestsToJudgeBlock(execution.TurnedGreenOf(top, change)), 0
	for _, facet := range risk.Facets {
		p := Fill(t, map[string]string{"facet": facet, "scope": "", "reasons": ReasonsBlock(risk.Reasons), "subject": f.Subject, "diff": f.Diff, "files": files, "corrections": corrections, "earlier": earlier})
		if judge != "" {
			p += "\n\n" + judge
		}
		n = max(n, EstTokens(len(p)))
	}
	return n
}

// ReviewedCommit is HEAD when the working tree is HEAD's, every active
// change's folder left out: the commit a full review of it names; "" when
// the tree holds uncommitted bytes.
func ReviewedCommit(top string) string {
	var empty *vcs.EmptyError
	if _, err := vcs.FreezeExempt(top, "HEAD", ReviewExempt(top)); !errors.As(err, &empty) {
		return ""
	}
	head, _ := gitReads(nil).git(top, "rev-parse", "HEAD")
	return strings.TrimSpace(head)
}

// ConfirmationText is the `## Confirmation` block of a confirmation of the
// fix since r, frozen as f, reduced as red, with the correction set's
// resolutions: `confirmed: pass` only with no finding to correct, no facet
// unavailable, and every finding of the set resolved; extra are lines its
// header ends with.
func ConfirmationText(r string, f vcs.Frozen, red Reduction, resolved, unresolved []string, extra string) (string, string) {
	verdict := "pass"
	if red.Verdict != "pass" || len(unresolved) > 0 {
		verdict = "fail"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%sconfirmed: %s\nconfirmed-base: %s\nconfirmed-subject: %s\nconfirmed-candidate: %s\nconfirmed-facets: %s\n", confirmHead[1:]+"\n", verdict, r, f.Subject, f.Candidate, strings.Join(red.Facets, ", "))
	if len(resolved) > 0 {
		fmt.Fprintf(&b, "resolved: %s\n", strings.Join(resolved, ", "))
	}
	if len(unresolved) > 0 {
		fmt.Fprintf(&b, "unresolved: %s\n", strings.Join(unresolved, ", "))
	}
	b.WriteString(extra)
	findingSections(&b, "###", red)
	return verdict, b.String()
}

// WithConfirmation is the record src with conf as its confirmation, in
// place of an earlier one.
func WithConfirmation(src, conf string) string {
	before, _, _ := strings.Cut(src, confirmHead)
	return strings.TrimSuffix(before, "\n") + "\n\n" + conf
}

// confirmedState is the change's review as its confirmation holds it, past
// a full review of r with verdict and facets in file (src): the record
// that holds, or why it is due.
func confirmedState(root, change, file, src, facets, verdict, r string) (record, pending string) {
	s := short(r)
	if _, ok := gitReads(nil).git(root, "merge-base", "--is-ancestor", r, "HEAD"); !ok {
		return "", Rebased(s)
	}
	if text, allowed := held(root, change, src, r); text != "" && !allowed {
		return "", text
	}
	fix := "the code changed since the full review of " + s + " in " + file + ": confirm the fix"
	if verdict != "pass" {
		fix = "the full review of " + s + " in " + file + " has verdict " + verdict + ": correct its correction set, then confirm the fix"
	}
	fix += " with a review of only the diff since that commit, never a second full review: " + ConfirmCmds(s)
	exempt := ConfirmExempt(root, r)
	f, err := vcs.FreezeExempt(root, r, exempt)
	var empty *vcs.EmptyError
	switch {
	case errors.As(err, &empty) && verdict == "pass":
		// No edit of the change's own since the review: it holds.
		return file + " (facets: " + facets + "; verdict: pass)", ""
	case err != nil:
		return "", fix
	}
	_, conf := recordParts(src)
	if conf != "" && recordKey(conf, "confirmed-base") == r && recordKey(conf, "confirmed-subject") == f.Subject {
		for _, l := range allowedLines(conf) {
			if kind, subject, _ := strings.Cut(l, " "); !slices.ContainsFunc(grant.AcceptedOf(root, change), func(a grant.Acceptance) bool { return a.Kind == kind && a.Subject == subject }) {
				return "", "the confirmation of the fix since " + s + " in " + file + " ran on the owner's `jhon accept " + l + "`, which is not on record: a full review is due: " + FullCmds
			}
		}
		resolved := strings.Split(recordKey(conf, "resolved"), ", ")
		if recordKey(conf, "confirmed") == "pass" && !slices.ContainsFunc(Corrections(src), func(c Correction) bool { return !slices.Contains(resolved, c.ID) }) {
			return file + " (facets: " + facets + "; verdict: " + verdict + "; fix since " + s + " confirmed)", ""
		}
		if d, ok := disputeOf(root, change, src); ok && len(d.open) == 0 && !strings.Contains(conf, "\n### Unavailable facets\n") {
			return file + " (facets: " + facets + "; verdict: " + verdict + "; fix since " + s + " confirmed but for " + strconv.Itoa(len(d.applied)) + " finding(s) the owner accepted)", ""
		}
		return "", "the confirmation of the fix since " + s + " in " + file + " has verdict fail: correct what it lists, then confirm again: " + ConfirmCmds(s)
	}
	risk, _ := RiskOf(root, &r)
	if n := ConfirmTokens(root, change, f, ConfirmRisk(risk, exempt), CorrectionsBlock(s, Corrections(src), false), EarlierBlock(src)); n > PromptTokenCap {
		return "", TooLarge(s, n)
	}
	return "", fix
}
