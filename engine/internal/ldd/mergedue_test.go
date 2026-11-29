package ldd

import (
	"path/filepath"
	"testing"
)

// T272 (S5, condition 4): the merge check holds each step a PR now only
// notes, in BranchDue's words: docs_with_code, a review review_required
// names, and the verify of a verified route whose tier the project lowered.
func TestMergeCheckHoldsWhatThePRNotes(t *testing.T) {
	redGreen := `"history": [{"timestamp": "2026-01-01T00:00:00.000Z", "passed": false}], `
	setup := func(t *testing.T, config string, files map[string]string) string {
		t.Helper()
		root := deliverRepo(t)
		write(t, filepath.Join(root, "openspec", "config.yaml"), config)
		deliverCommit(t, root)
		gitT(t, root, "checkout", "-q", "-b", "feat")
		for rel, body := range files {
			write(t, filepath.Join(root, rel), body)
		}
		deliverCommit(t, root)
		deliverTested(t, root, "pass", redGreen)
		return root
	}
	change := map[string]string{"a/a.go": "package a\n\nvar X = 1\n", "a/a_test.go": "package a\n\n// X\n"}

	ready := setup(t, "", change)
	if c := deliverRun(t, ready); !c.Ready {
		t.Fatalf("a change with its RED before GREEN and nothing else due: %+v", c.Reasons)
	}

	docs := setup(t, "docs_with_code: true\n", map[string]string{"a/a.go": "package a\n\nvar X = 1\n", "a/a_test.go": "package a\n\n// X\n", "a/go.mod": "module a\n"})
	write(t, filepath.Join(docs, "a", "docs", "x.md"), "# x\n")
	gitT(t, docs, "checkout", "-q", "main")
	deliverCommit(t, docs)
	gitT(t, docs, "checkout", "-q", "feat")
	gitT(t, docs, "rebase", "-q", "main")
	deliverTested(t, docs, "pass", redGreen)
	if c := deliverRun(t, docs); c.Ready || !deliverReason(c, `^docs_with_code: a change\(s\) code but not its docs/: update the documentation the change makes stale, or state `+"`No docs change: <why>`"+` in the change's tasks\.md\.$`) {
		t.Errorf("docs_with_code: %+v", c.Reasons)
	}

	checker := setup(t, "review_required:\n  - change: v\n    review: checker\n", change)
	if c := deliverRun(t, checker); c.Ready || !deliverReason(c, `^checker is due before delivery \(review_required: change v\): launch the `+"`jhon-checker`"+` agent and record its verify-report\.md`) {
		t.Errorf("a required checker: %+v", c.Reasons)
	}

	lowered := setup(t, "route_verified_tier: medium\n", change)
	if c := deliverRun(t, lowered); c.Ready || !deliverReason(c, `^the route is verified \(risk medium reaches the verified tier \(medium\)\): verify is due before delivery`) {
		t.Errorf("a verified route under risk high: %+v", c.Reasons)
	}
	write(t, filepath.Join(lowered, deliverDir, "verify-report.md"), "verdict: pass\n")
	// The verified tier asks for its Prism review too.
	write(t, filepath.Join(lowered, deliverDir, "review-prism.md"), "facets: behavior\nverdict: pass\n")
	deliverCommit(t, lowered)
	if c := deliverRun(t, lowered); !c.Ready {
		t.Errorf("verified: %+v", c.Reasons)
	}
}
