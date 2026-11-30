// T293 U6 (odd/tasks/t293-design.md, "vcs-guard and route-guard behind `jhon
// sandbox run -- git …`"): route-guard's own reader looks behind Jhon's
// wrappers as it looks behind env and sh -c. A commit or a PR behind `jhon
// sandbox run [options] -- …`, `jhon sandbox enter -- …` or `jhon mutate …
// -- …` is delivery: refused until LDD is set up in a repository without its
// layout, and given the PR's delivery notes on an LDD branch.

package guards

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestT293DeliveryBehindJhonsWrappersIsDelivery(t *testing.T) {
	t.Parallel()
	repo, env := noLayoutRepo(t)
	r := newRG(t, "")
	support.Write(t, r.p, map[string]string{"src/app.py": "X = 2\n"})
	commits := []string{
		"jhon sandbox run -- git commit -q -m x",
		"jhon sandbox run --profile unsandboxed -- git commit -m x",
		"jhon sandbox enter -- git commit -m x",
		"jhon mutate --file src/app.py -- git commit -m x",
		"jhon sandbox run -- sh -c 'git commit -m x'",
	}
	prs := []string{
		"jhon sandbox run -- gh pr create --title x --body y",
		"jhon sandbox run --project . --profile unsandboxed -- gh pr create --title x",
	}
	for _, c := range append(append([]string{}, commits...), prs...) {
		for rt, p := range rgPayloads(repo, c) {
			res := hook(t, env, "route-guard", nil, p)
			code(t, res, 2, rt+" no layout: "+c)
			if !strings.Contains(res.Stderr, "LDD is not set up in this project") {
				t.Errorf("%s no layout %q: %q", rt, c, res.Stderr)
			}
		}
	}
	for _, c := range prs {
		for rt, p := range rgPayloads(r.p, c) {
			p["session_id"] = rt + ":" + c
			res := hook(t, r.env, "route-guard", nil, p)
			res.Stderr = noted(t, res, rt+" LDD branch: "+c)
			matches(t, res.Stderr, `this change alters behaviour`, rt+" LDD branch why: "+c)
		}
	}
	// PRESERVE: a wrapper's line that delivers nothing passes.
	for _, c := range []string{"jhon sandbox run -- git status", "jhon mutate --file src/app.py -- go test ./...", "jhon sandbox run -- echo commit"} {
		for rt, p := range rgPayloads(repo, c) {
			code(t, hook(t, env, "route-guard", nil, p), 0, rt+" no layout: "+c)
		}
	}
}
