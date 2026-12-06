package guards

// T127 verifier probes (L842-L848): route-guard under delivery: change
// counts outlined slices before a PR opens, in every PR-opening form, and
// names the change that still has them.

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

const changeRoutingOutline = "## Intent\nDelivers: X is 2\n\n## Slice 1: a\nDelivers: X is 2\n- [x] 1.1 a\n\n## Slice 2: b\nDelivers: X is shown\n"
const completedChangeRoutingOutline = "## Intent\nDelivers: X is 2\n\n## Slice 1: a\nDelivers: X is 2\n- [x] 1.1 a\n\n## Slice 2: b\nDelivers: X is shown\n- [x] 2.1 b\n"

func runChangeRoutingGuard(t *testing.T, config string, tasks map[string]string) rgEnv {
	t.Helper()
	r := newRG(t, config)
	files := map[string]string{"src/app.py": "X = 2\n", "tests/test_app.py": "def test_x(): pass\n"}
	for c, src := range tasks {
		files["openspec/changes/"+c+"/tasks.md"] = src
	}
	support.Write(t, r.p, files)
	for c := range tasks {
		redGreen(t, r.p, "openspec/changes/"+c+"/execution-record.json")
	}
	return r
}

var pullRequestRoutingCases = []string{
	"gh pr create --title x --body y",
	"gh pr new --fill",
	"gh -R o/r pr create --fill",
	"gh --repo o/r pr create --fill",
	"gh pr create --repo o/r --fill",
	"true && gh pr create --fill",
	"X=gh; $X pr create --fill",
	"bash -c 'gh pr create --fill'",
}

func TestRouteGuardPullRequestForms(t *testing.T) {
	t.Parallel()
	want := "delivery note (not a refusal; the call ran): c1: delivery: change in openspec/config.yaml merges the change once, after its last slice; 1 slice(s) of tasks.md are outlined with no tasks yet (Slice 2: b): commit each slice on the change's branch and merge when every slice is done. The merge to main stops without it."
	out := runChangeRoutingGuard(t, "delivery: change\n", map[string]string{"c1": changeRoutingOutline})
	done := runChangeRoutingGuard(t, "delivery: change\n", map[string]string{"c1": completedChangeRoutingOutline})
	perSlice := runChangeRoutingGuard(t, "", map[string]string{"c1": changeRoutingOutline})
	for _, c := range pullRequestRoutingCases {
		for _, top := range []bool{true, false} {
			res := out.call(t, "Bash", cmd(c), top)
			res.Stderr = noted(t, res, c)
			matches(t, res.Stderr, "^"+regexp.QuoteMeta(want)+`$`, c)
			code(t, done.call(t, "Bash", cmd(c), top), 0, c+" (every slice done)")
			code(t, perSlice.call(t, "Bash", cmd(c), top), 0, c+" (no delivery: change)")
		}
	}
	// T272: a merge on the host names its commit; one main holds opens no PR and delivers nothing.
	held := strings.TrimSpace(support.Git(t, out.p, "rev-parse", "HEAD"))
	for _, c := range []string{"gh pr create --help", "gh pr view 1", "gh pr list", "gh pr merge 1 --rebase --delete-branch --match-head-commit " + held, "git status"} {
		code(t, out.call(t, "Bash", cmd(c), true), 0, c+" opens no PR")
	}
}

func TestRouteGuardNamesTheChange(t *testing.T) {
	t.Parallel()
	four := "## Slice 1: a\nDelivers: A\n- [x] 1.1 a\n\n## Slice 2: b\nDelivers: B\n\n## Slice 3: c\nDelivers: C\n\n## Slice 4: d\nDelivers: D\n\n## Slice 5: e\nDelivers: E\n"
	r := runChangeRoutingGuard(t, "delivery: change\n", map[string]string{"c1": completedChangeRoutingOutline, "c2": four})
	res := r.call(t, "Bash", cmd("gh pr create --fill"), true)
	res.Stderr = noted(t, res, "c2 outlined")
	matches(t, res.Stderr, `(?:^|; )delivery note \(not a refusal; the call ran\): c2: delivery: change in openspec/config\.yaml merges the change once, after its last slice; 4 slice\(s\) of tasks\.md are outlined with no tasks yet \(Slice 2: b, Slice 3: c, Slice 4: d, Slice 5: e\): `, "names c2 and its 4 slices")
}
