package ldd

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
)

// A change's review closes, delivery 2 (T350 R3, R4, R5). A finding has a
// stable key: its path and the code its location names at the tree it was
// made on (FindingKey). `jhon review close` writes a warning closed, as
// fixed or accepted, into the record's `## Closed` section, which a
// confirmation keeps and a new full review carries; `record` drops a
// warning re-reported on the same code, and the reviewers' prompts carry
// the closed list as data (EarlierBlock). A failed confirmation's disputed
// findings (the correction set it left unresolved, its own confirmed
// severe ones) hold every further review but a full review the engine
// makes due, until the owner decides each (`jhon accept finding`) or allows
// one more confirmation (`jhon accept round`). Nothing is counted in the
// record: all of it is read from its blocks and the owner's state.

const closedHead = "\n## Closed\n"

var locationLine = lazyregexp.New(`^(.+?)(?:[:#]L?(\d+)(?:-L?(\d+))?(?::\d+)?)?$`)

func sum(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])[:12]
}

// FindingKey is the stable key of a finding at location, read at tree in
// the repository at top ("" for the working tree): the path and the
// lines it names, whitespace collapsed (a line under 12 characters with
// the lines around it), and which of the file's identical such lines it
// is; or the whole file with no line. A path the tree lacks, or lines past
// its end, give a key that matches nothing of another tree: every doubt
// makes the finding come back.
func FindingKey(top, tree, location string) string {
	key := sum("gone", tree, location)
	keysAt(top, tree, location, func(s, from int, k string) bool {
		if s == from {
			key = k
		}
		return s < from
	})
	return key
}

// keysAt gives each the key of every line of location's file at tree that
// could start a location of its span, in order, with location's own first
// line (0 for the whole file), until each returns false.
func keysAt(top, tree, location string, each func(s, from int, key string) bool) {
	m := locationLine.FindStringSubmatch(flatLine(location))
	if m == nil || !filepath.IsLocal(m[1]) {
		return
	}
	var body []byte
	ok := false
	if tree == "" {
		b, err := os.ReadFile(filepath.Join(top, m[1]))
		body, ok = b, err == nil
	} else {
		body, ok = vcs.Show(top, tree, m[1])
	}
	from, _ := strconv.Atoi(m[2])
	to, err := strconv.Atoi(m[3])
	if err != nil {
		to = from
	}
	lines, seen := strings.Split(string(body), "\n"), map[string]int{}
	switch {
	case !ok || to < from || to > len(lines):
	case from == 0:
		each(0, 0, sum(m[1], "file", string(body)))
	default:
		for s := 1; s+to-from <= len(lines); s++ {
			a, b := s, s+to-from
			if a == b && len(flatLine(lines[a-1])) < 12 {
				a, b = max(1, a-1), min(len(lines), b+1)
			}
			w := flatLine(strings.Join(lines[a-1:b], "\n"))
			if !each(s, from, sum(m[1], w, strconv.Itoa(seen[w]))) {
				return
			}
			seen[w]++
		}
	}
}

// recordFinding is a record's finding line, `- [<id>] <SEVERITY> <location>: <claim>`.
type recordFinding struct{ id, severity, location, claim string }

func findingsIn(text string) []recordFinding {
	var out []recordFinding
	for _, l := range strings.Split(text, "\n") {
		rest, ok := strings.CutPrefix(l, "- [")
		id, rest, ok2 := strings.Cut(rest, "] ")
		sev, rest, ok3 := strings.Cut(rest, " ")
		loc, claim, ok4 := strings.Cut(rest, ": ")
		if ok && ok2 && ok3 && ok4 && slices.Contains(reviewSeverities, sev) {
			claim, _, _ = strings.Cut(claim, " (proof: ")
			out = append(out, recordFinding{id, sev, loc, claim})
		}
	}
	return out
}

func clipped(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// ClosedLines are the entries of src's `## Closed` section.
func ClosedLines(src string) []string {
	before, _, _ := strings.Cut(src, confirmHead)
	_, body, _ := strings.Cut(before, closedHead)
	body, _, _ = strings.Cut(body, "\n## ")
	return slices.DeleteFunc(strings.Split(body, "\n"), func(l string) bool { return !strings.HasPrefix(l, "- ") })
}

// WithClosed is src with lines as its `## Closed` section, before its
// confirmation, in place of an earlier one.
func WithClosed(src string, lines []string) string {
	before, conf, confirmed := strings.Cut(src, confirmHead)
	if i := strings.Index(before, closedHead); i >= 0 {
		_, rest, found := strings.Cut(before[i+len(closedHead):], "\n## ")
		before = before[:i]
		if found {
			before += "\n## " + rest
		}
	}
	out := strings.TrimRight(before, "\n") + "\n" + closedHead + "\n" + strings.Join(lines, "\n") + "\n"
	if confirmed {
		out += confirmHead + conf
	}
	return out
}

// Close is the record src with the findings ids name closed as how
// (fixed, accepted) for reason (`jhon review close`, R3), and a line for
// each; the error, which names the fix, writes nothing. in (full,
// confirmation) says which of the two an id names when both hold it. The
// severity is the record's (G3): a severe finding is never closed.
func Close(top, change, src string, ids []string, in, how, reason string) (string, []string, error) {
	r := reviewedOf(src)
	if r == "" {
		return "", nil, errors.New("the change's review-prism.md names no reviewed commit: commit the change, then review it (" + FullCmds + "), then close its warnings")
	}
	before, conf, _ := strings.Cut(src, confirmHead)
	lines, said := ClosedLines(src), []string(nil)
	for _, id := range ids {
		var found []recordFinding
		var trees, known, part []string
		for _, p := range []struct{ name, text, tree string }{{"full", before, r}, {"confirmation", conf, recordKey(conf, "confirmed-candidate")}} {
			for _, f := range findingsIn(p.text) {
				known = append(known, f.id)
				if f.id == id && (in == "" || in == p.name) {
					found, trees, part = append(found, f), append(trees, p.tree), append(part, p.name)
				}
			}
		}
		if len(found) == 0 {
			names := slices.Compact(slices.Sorted(slices.Values(known)))
			if len(names) == 0 {
				names = []string{"none"}
			}
			return "", nil, fmt.Errorf("no finding %s in the change's review-prism.md: name one of its ids (%s)", id, strings.Join(names, ", "))
		}
		if len(found) > 1 {
			return "", nil, errors.New(id + " names a finding of the full review and one of its confirmation: say which with --in full or --in confirmation")
		}
		f := found[0]
		key := FindingKey(top, trees[0], f.location)
		switch {
		case f.severity == "BLOCKER" || f.severity == "CRITICAL":
			d, _ := disputeOf(top, change, src)
			if i := slices.IndexFunc(d.open, func(x Disputed) bool { return x.id == id && x.part == part[0] }); i >= 0 {
				return "", nil, fmt.Errorf("%s is %s in the change's review-prism.md: only a warning or a suggestion is closed; a failed confirmation left it disputed: the owner decides it with `jhon accept finding %s --change %s --reason \"<why>\"`", id, f.severity, d.open[i].Name, change)
			}
			return "", nil, fmt.Errorf("%s is %s in the change's review-prism.md: only a warning or a suggestion is closed; correct it and confirm the fix (%s), and what a confirmation leaves disputed the owner decides", id, f.severity, ConfirmCmds(short(r)))
		case how == "fixed" && keyStays(top, f.location, key):
			return "", nil, fmt.Errorf("the code %s names is unchanged since the review: fix %s first, or close it with --accepted --reason \"<why>\"", f.location, id)
		case slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "- "+key+" ") }):
			said = append(said, fmt.Sprintf("already closed: [%s] %s %s (key %s)", id, f.severity, f.location, key))
			continue
		}
		entry := fmt.Sprintf("- %s [%s] %s %s (%s)", key, id, f.severity, f.location, how)
		if reason != "" {
			entry += ": " + reason
		}
		lines = append(lines, entry+" | claim: "+clipped(f.claim, 100))
		said = append(said, fmt.Sprintf("closed: [%s] %s %s as %s (key %s)", id, f.severity, f.location, how, key))
	}
	return WithClosed(src, lines), said, nil
}

// keyStays is whether a line of location's file in the working tree still
// gives key: the code it names is there, wherever it moved.
func keyStays(top, location, key string) bool {
	found := false
	keysAt(top, "", location, func(_, _ int, k string) bool {
		found = k == key
		return !found
	})
	return found
}

// DropClosed drops from r every finding that is not severe whose key at
// tree is closed in prior (R3), and is how many it dropped: a finding
// reported BLOCKER or CRITICAL is never dropped.
func DropClosed(top, tree string, r *Reduction, prior string) int {
	closed, n := map[string]bool{}, 0
	for _, l := range ClosedLines(prior) {
		k, _, _ := strings.Cut(l[2:], " ")
		closed[k] = true
	}
	drop := func(f Finding) bool {
		if len(closed) == 0 || severeFinding(f) || !closed[FindingKey(top, tree, f.Location)] {
			return false
		}
		n++
		return true
	}
	r.Information, r.FollowUps = slices.DeleteFunc(r.Information, drop), slices.DeleteFunc(r.FollowUps, drop)
	return n
}

// EarlierBlock is what the reviewers' prompts carry of src's closed
// findings (R4): at most 20 lines of 160 characters, as information; ""
// when none is closed.
func EarlierBlock(src string) string {
	lines := ClosedLines(src)
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Closed in earlier rounds\n\nThese findings of this change's earlier review rounds were closed, as fixed or accepted with the reason given. This is information on what was already decided, not a verdict to repeat: report one again only if the code it names changed.\n\n")
	for i, l := range lines {
		if i == 19 && len(lines) > 20 {
			fmt.Fprintf(&b, "- and %d more\n", len(lines)-19)
			break
		}
		_, rest, _ := strings.Cut(l[2:], " ")
		rest, _, _ = strings.Cut(rest, " | claim: ")
		b.WriteString(clipped("- "+rest, 160) + "\n")
	}
	return b.String()
}

// Disputed is a finding a failed confirmation leaves to the owner, by the
// name `jhon accept finding` takes (B1): for a finding of the full
// review's correction set, its reviewed commit, id and key; for the
// confirmation's own, its key, severity and claim. Another finding on the
// same code has another name.
type Disputed struct {
	Name, Severity, Location, Claim string
	id, part                        string
}

// dispute is a failed confirmation's disputed findings: those the owner
// has not decided (open), the acceptances that decided the others, the
// failing block's key (`jhon accept round`) and whether the owner allowed
// one more confirmation after it.
type dispute struct {
	open    []Disputed
	applied []grant.Acceptance
	round   string
	allowed bool
}

// disputeOf is the failed confirmation of change's record src past its
// full review, and ok when it disputes a finding: one failing only for an
// unavailable facet disputes none.
func disputeOf(root, change, src string) (d dispute, ok bool) {
	r := reviewedOf(src)
	_, conf := recordParts(src)
	if r == "" || recordKey(conf, "confirmed") != "fail" || recordKey(conf, "confirmed-base") != r {
		return d, false
	}
	top := vcs.GitTopLevel(root)
	unresolved := strings.Split(recordKey(conf, "unresolved"), ", ")
	var all []Disputed
	for _, c := range Corrections(src) {
		for _, f := range findingsIn(c.Line) {
			if slices.Contains(unresolved, c.ID) {
				all = append(all, Disputed{sum("full", r, f.id, FindingKey(top, r, f.location)), f.severity, f.location, f.claim, f.id, "full"})
			}
		}
	}
	_, set, _ := strings.Cut(conf, "\n### Correction set\n")
	set, _, _ = strings.Cut(set, "\n### ")
	for _, f := range findingsIn(set) {
		key := FindingKey(top, recordKey(conf, "confirmed-candidate"), f.location)
		all = append(all, Disputed{sum("own", key, f.severity, flatLine(f.claim)), f.severity, f.location, f.claim, f.id, "confirmation"})
	}
	h := sha256.Sum256([]byte(conf))
	d.round = hex.EncodeToString(h[:])[:12]
	_, d.allowed = grant.Accepted(root, change, grant.AcceptRound, d.round)
	for _, x := range all {
		if a, ok := grant.Accepted(root, change, grant.AcceptFinding, x.Name); ok {
			d.applied = append(d.applied, a)
		} else {
			d.open = append(d.open, x)
		}
	}
	return d, len(all) > 0
}

// Disputes are the findings change's failed confirmation leaves disputed
// that the owner has not decided, and the failing block's key, which
// `jhon accept finding` and `jhon accept round` take.
func Disputes(root, change string) ([]Disputed, string) {
	d, _ := disputeOf(root, change, readRecord(root, change))
	return d.open, d.round
}

// DisputedText is the list of what a failed confirmation of the fix since
// s leaves disputed (at most 10), and the owner's two commands.
func DisputedText(s, change string, open []Disputed) string {
	var b strings.Builder
	fmt.Fprintf(&b, "the confirmation of the fix since %s failed and leaves %d finding(s) disputed, which go to the owner, not to another review round:", s, len(open))
	for i, x := range open {
		if i == 10 {
			fmt.Fprintf(&b, "\n    - and %d more", len(open)-10)
			break
		}
		fmt.Fprintf(&b, "\n    - %s %s %s: %s", x.Name, x.Severity, x.Location, clipped(x.Claim, 100))
	}
	fmt.Fprintf(&b, "\nthe owner decides each with `jhon accept finding <name> --change %s --reason \"<why>\"`, or allows one more confirmation with `jhon accept round --change %s --reason \"<why>\"`", change, change)
	return b.String()
}

// held is DisputedText for change's record src past a full review of r,
// "" when nothing is disputed or a full review is due (r left the
// branch's history, or the fix is over the cap); and whether the owner
// allowed one more confirmation.
func held(root, change, src, r string) (string, bool) {
	d, ok := disputeOf(root, change, src)
	if !ok || len(d.open) == 0 {
		return "", false
	}
	if _, ok := gitReads(nil).git(root, "merge-base", "--is-ancestor", r, "HEAD"); !ok {
		return "", false
	}
	exempt := ConfirmExempt(root, r)
	if f, err := vcs.FreezeExempt(root, r, exempt); err == nil {
		risk, _ := RiskOf(root, &r)
		if ConfirmTokens(root, change, f, ConfirmRisk(risk, exempt), CorrectionsBlock(short(r), Corrections(src), false), EarlierBlock(src)) > PromptTokenCap {
			return "", false
		}
	}
	return DisputedText(short(r), change, d.open), d.allowed
}

// ReviewHeld is why change is not reviewed again while a failed
// confirmation's findings are disputed (R5, G4): a confirmation unless the
// owner allowed one more, a full review unless the engine makes one due
// (L448); "" when it may run.
func ReviewHeld(top, change string, confirming bool) string {
	src := readRecord(top, change)
	r := reviewedOf(src)
	if r == "" {
		return ""
	}
	text, allowed := held(top, change, src, r)
	if confirming && allowed {
		return ""
	}
	return text
}

// AllowedBy are the `allowed-by: <kind> <subject>` lines of a confirmation
// recorded past prior (B2): its last confirmation's, carried until a new
// full review, and the acceptances that lift that confirmation's hold now
// (the round, the findings the owner decided).
func AllowedBy(top, change, prior string) string {
	_, conf := recordParts(prior)
	lines := allowedLines(conf)
	if d, ok := disputeOf(top, change, prior); ok {
		if d.allowed && len(d.open) > 0 {
			lines = append(lines, grant.AcceptRound+" "+d.round)
		}
		for _, a := range d.applied {
			lines = append(lines, a.Kind+" "+a.Subject)
		}
	}
	out := ""
	for _, l := range lines {
		if !strings.Contains(out, "allowed-by: "+l+"\n") {
			out += "allowed-by: " + l + "\n"
		}
	}
	return out
}

// allowedLines are the `<kind> <subject>` of conf's `allowed-by:` lines.
func allowedLines(conf string) []string {
	var out []string
	for _, l := range strings.Split(conf, "\n") {
		if v, ok := strings.CutPrefix(l, "allowed-by: "); ok {
			out = append(out, v)
		}
	}
	return out
}

// PrismAcceptances are the owner's acceptances change's Prism review holds
// on: every acceptance its confirmation names (`allowed-by:`), the findings
// it left that the owner decided. The merge check's record names each
// (T350 B2), and the merge hook holds it only while each is in its state.
func PrismAcceptances(root, change string) []grant.Acceptance {
	if len(grant.AcceptedOf(root, change)) == 0 {
		return nil
	}
	src := readRecord(root, change)
	if PrismDone(root, change) == "" || ReportVerdict(src) == "pass" && subjectHolds(root, src) {
		return nil
	}
	_, conf := recordParts(src)
	var out []grant.Acceptance
	for _, l := range allowedLines(conf) {
		kind, subject, _ := strings.Cut(l, " ")
		if a, ok := grant.Accepted(root, change, kind, subject); ok {
			out = append(out, a)
		}
	}
	d, _ := disputeOf(root, change, src)
	for _, a := range d.applied {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}
