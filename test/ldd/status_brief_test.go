package ldd

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T277 C1 (phase2-guards L414): one `jhon status --brief` answers "is this
// small and low-risk": it carries the risk tier in one line where status
// read the change's route, says so in one line where no change is selected,
// and its other lines stay as they were. `jhon status`, `--json` and `jhon
// risk` print no such line.

// briefLines are the lines --brief printed before T277, in order; the risk
// line is the one T277 adds.
var briefLines = []string{`^change      `, `^(next|command)     `, `^command     `, `^tasks       \d+/\d+ checked$`, `^slices      `, `^route       `, `^tests       `, `^strict_tdd  (true|false)$`, `^tree        `}

// briefRiskLine runs --brief in root and returns its risk line, after checking
// the exit code, an empty stderr, one risk line right after the change
// line, and every other line one --brief printed before, in its order.
func briefRiskLine(t *testing.T, root string, code int) string {
	t.Helper()
	b := jhonGit(t, root, "status", "--brief")
	equal(t, b.Code, code, b.Out())
	equal(t, b.Stderr, "")
	lines := strings.Split(strings.TrimRight(b.Stdout, "\n"), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "change      ") || !strings.HasPrefix(lines[1], "risk        ") {
		t.Fatalf("no risk line after the change line:\n%s", b.Stdout)
	}
	i := 0
	for _, l := range append(lines[:1:1], lines[2:]...) {
		for i < len(briefLines) && !regexp.MustCompile(briefLines[i]).MatchString(l) {
			i++
		}
		if i == len(briefLines) {
			t.Fatalf("line %q is not one --brief printed, or out of order:\n%s", l, b.Stdout)
		}
	}
	return lines[1]
}

// noRiskLine checks that status, its JSON and jhon risk print no tier line of
// --brief's (the PRESERVE half: their outputs are unchanged).
func noRiskLine(t *testing.T, root string) {
	t.Helper()
	h := jhonGit(t, root, "status")
	noMatch(t, h.Stdout, `(?m)^risk        `)
	js := jhonGit(t, root, "status", "--json")
	noMatch(t, js.Stdout, `small change"|no change selected"`)
	r := jhonGit(t, root, "risk")
	noMatch(t, r.Stdout, `small change|not small|no change selected`)
}

func TestBriefNoChangeSelected(t *testing.T) {
	t.Parallel()
	equal(t, briefRiskLine(t, onMain(t), 0), "risk        none: no change selected")
}

func TestBriefNoLayout(t *testing.T) {
	t.Parallel()
	root := support.GitRepo(t, temp(t))
	support.Write(t, root, map[string]string{"a.txt": "a\n"})
	commit(t, root, "base")
	code := jhonGit(t, root, "status").Code
	equal(t, briefRiskLine(t, root, code), "risk        none: no change selected")
}

func TestBriefSmallChangeAtPassiveRisk(t *testing.T) {
	t.Parallel()
	root := smallRepo(t)
	support.Git(t, root, "stash", "-u", "-q")
	support.Write(t, root, map[string]string{"a/README.md": "# a\n"})
	equal(t, briefRiskLine(t, root, 0), "risk        passive, small change")
	noRiskLine(t, root)
}

func TestBriefSmallChangeAtMediumRisk(t *testing.T) {
	t.Parallel()
	root := smallRepo(t)
	equal(t, briefRiskLine(t, root, 0), "risk        medium, small change")
	noRiskLine(t, root)
}

func TestBriefTrackedChange(t *testing.T) {
	t.Parallel()
	root := recordRepo(t, map[string]string{
		"a/b.go": "package a\n\nvar B = 1\n", "a/b_test.go": "package a\n",
		"openspec/changes/c1/tasks.md": "## Intent\n\nx\n\nDelivers: x\n\n- [ ] 1.1 x\n",
	})
	equal(t, briefRiskLine(t, root, 0), "risk        medium, not small")
	noRiskLine(t, root)
}

// A change with no folder at high risk (code changed, no test touched) is
// not small: the line says high, and the rule sends it to the full status
// and jhon risk.
func TestBriefHighRisk(t *testing.T) {
	t.Parallel()
	root := smallRepo(t)
	support.Git(t, root, "stash", "-u", "-q")
	support.Write(t, root, map[string]string{"a/b.go": "package a\n\nvar B = 1\n"})
	equal(t, briefRiskLine(t, root, 0), "risk        high, not small")
	noRiskLine(t, root)
	match(t, jhonGit(t, root, "risk").Stdout, `(?m)\bhigh\b`)
}
