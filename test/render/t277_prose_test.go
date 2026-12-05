package render

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T277 (phase2-guards L414): the prompt ceremony is proportional to risk.
// C1: a change starts with `jhon status --brief`, the full status and `jhon
// risk` only on a change that is not small. C2: a contract, or a context the
// session holds, is not read again until a compaction; the lean text still
// reads the delegation contract before a sub-agent. C4: the memory search
// per entity is a rule on a change that is not small, else on demand.
func TestT277CeremonyByRisk(t *testing.T) {
	read := func(p string) string { return flat(support.Read(t, treePath(repoRoot, p))) }
	wants := map[string][]string{
		"orchestrator.md": {
			"Before a change, run `jhon status --brief` in its tree, and `jhon status` and `jhon risk` on a change not small.",
			"Before your first delegation prompt, read `contracts/delegation.md`;",
			"On return, merge as `contracts/delegation.md` says.",
			"for each entity the request names, and the project's file memory when present) on a change not small, else when needed.",
			// The delivery read stays as it was (L414: not touched).
			"before its delivery test run, and before a Prism review, run `jhon risk` in its tree and read `contracts/delivery.md`.",
		},
		"contracts/ldd.md":     {"1. Run `jhon status --brief` in its tree, and `jhon status` and `jhon risk` on a change not small."},
		"contracts/routing.md": {"Never reread a contract until a compaction."},
		"lean.md": {
			"## Read, unless in context, when",
			"- Before a sub-agent: `~/.local/share/jhon/current/prose/contracts/delegation.md`.",
		},
	}
	for file, sentences := range wants {
		text := read(file)
		for _, s := range sentences {
			if !strings.Contains(text, s) {
				t.Errorf("%s lacks %q", file, s)
			}
		}
	}
	if o := read("orchestrator.md"); strings.Contains(o, "start with `jhon status` and `jhon risk`") {
		t.Error("orchestrator.md still starts every change with the full status and jhon risk")
	}
}
