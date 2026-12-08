// `jhon deliver check` (contracts/ldd.md, "Delivery"): an advisory
// reading of whether the revision about to be delivered is the revision that
// was tested. It is ready when the working tree is clean and HEAD's tree is
// the tree of the change's last passing, complete, undisturbed test run (the
// change's own record files aside). A deploy or a release also names an
// immutable artifact by its digest, which a ready check records.
//
// Every fixture is a temporary git repository; the executor runs `true` or
// `false`.
package deliver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestDeliverReady(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	lddtest.Tested(t, root)
	r := lddtest.Check(t, root)
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, r.JSON["ready"], true)
	lddtest.Equal(t, r.JSON["action"], "merge")
	rec := lddtest.Object(t, support.Read(t, filepath.Join(root, lddtest.DeliverDir, "execution-record.json")))
	lddtest.Equal(t, r.JSON["tested_tree"], rec["candidate_tree"])
}

// gitStatus is `git status --porcelain --untracked-files=all` in root: "" when clean.
func gitStatus(t *testing.T, root string) string {
	t.Helper()
	return support.Git(t, root, "status", "--porcelain", "--untracked-files=all")
}

// deliveryRecord is where a ready check records itself: the git common
// dir's jhon/changes/<change>/delivery.json, never the change's folder (T225).
func deliveryRecord(root string) string {
	return filepath.Join(root, ".git", "jhon", "changes", lddtest.DeliverChange, "delivery.json")
}

// T225 S1: a ready merge check on a clean, committed tree leaves it clean:
// `git status`, and the clean-tree check of the next `jhon deliver check`;
// the record goes under the git common dir, where the merge gate reads it.
func TestDeliverReadyCheckLeavesTheTreeClean(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	lddtest.Tested(t, root)
	lddtest.Equal(t, gitStatus(t, root), "", "clean before the check")
	r := lddtest.JhonGit(t, root, "deliver", "check", lddtest.DeliverChange, "--action", "merge")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Match(t, r.Stdout, `(?m)^merge  ready$`)
	lddtest.Equal(t, r.Stderr, "")
	lddtest.Equal(t, gitStatus(t, root), "", "clean after the check: no commit only records it")
	head := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	rec := lddtest.Object(t, support.Read(t, deliveryRecord(root)))
	lddtest.Equal(t, rec["action"], "merge")
	lddtest.Equal(t, rec["head_commit"], head)
	lddtest.Equal(t, lddtest.Exists(filepath.Join(root, lddtest.DeliverDir, "delivery.json")), false, "nothing in the change's folder")
	again := lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, again.Code, 0, again.Out())
	lddtest.Equal(t, gitStatus(t, root), "", "clean after the next check too")
}

// T225 S3: a repository whose change folder tracks a delivery.json an
// earlier jhon wrote keeps working with no migration: the check leaves the
// tracked file as committed, the tree clean, and still reads the tier the
// earlier delivery recorded there (the tier only rises).
func TestDeliverTrackedRecordOfAnEarlierJhon(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	legacy := `{"timestamp": "2026-10-25T00:00:00Z", "action": "merge", "head_commit": "` + strings.Repeat("1", 40) + `", "risk": "high"}` + "\n"
	support.Write(t, root, map[string]string{lddtest.DeliverDir + "/delivery.json": legacy})
	lddtest.Commit(t, root, "an earlier check's record")
	lddtest.Tested(t, root)
	r := lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, lddtest.AnyMatch(r.JSON["reasons"], `high risk \(an earlier delivery of this change was high\)`), true, lddtest.Reasons(r))
	support.Write(t, root, map[string]string{lddtest.DeliverDir + "/verify-report.md": "verdict: pass\n"})
	lddtest.Commit(t, root, "verify")
	r = lddtest.Check(t, root, "--action", "merge")
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, r.JSON["risk"].(map[string]any)["tier"], "high", "the earlier delivery's tier")
	lddtest.Equal(t, gitStatus(t, root), "", "the tracked record is not rewritten")
	lddtest.Equal(t, support.Read(t, filepath.Join(root, lddtest.DeliverDir, "delivery.json")), legacy)
	lddtest.Equal(t, lddtest.Object(t, support.Read(t, deliveryRecord(root)))["risk"], "high")
}

func TestDeliverProductionChangeAfterRun(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	lddtest.Tested(t, root)
	support.Write(t, root, map[string]string{"a/a.go": "package a\n\nvar X = 1\n"})
	lddtest.Commit(t, root, "later")
	r := lddtest.Check(t, root)
	lddtest.Equal(t, r.Code, 1)
	lddtest.Equal(t, r.JSON["ready"], false)
	lddtest.Equal(t, lddtest.AnyMatch(r.JSON["reasons"], `a/a\.go`), true, lddtest.Reasons(r))
}

func TestDeliverUncommittedFile(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	lddtest.Tested(t, root)
	support.Write(t, root, map[string]string{"a/new.go": "package a\n"})
	r := lddtest.Check(t, root)
	lddtest.Equal(t, r.Code, 1)
	lddtest.Equal(t, lddtest.AnyMatch(r.JSON["reasons"], `not clean|uncommitted`), true, lddtest.Reasons(r))
}

func TestDeliverNoFailingOrDirtyRun(t *testing.T) {
	t.Parallel()
	none := lddtest.DeliverProject(t, "true")
	lddtest.Equal(t, lddtest.Check(t, none).Code, 1)
	lddtest.Equal(t, lddtest.AnyMatch(lddtest.Check(t, none).JSON["reasons"], `no recorded test run`), true)

	failing := lddtest.DeliverProject(t, "false")
	lddtest.Tested(t, failing)
	f := lddtest.Check(t, failing)
	lddtest.Equal(t, f.Code, 1)
	lddtest.Equal(t, lddtest.AnyMatch(f.JSON["reasons"], `did not pass`), true, lddtest.Reasons(f))

	dirty := lddtest.DeliverProject(t, "touch made")
	lddtest.Tested(t, dirty)
	d := lddtest.Check(t, dirty)
	lddtest.Equal(t, d.Code, 1)
	lddtest.Equal(t, lddtest.AnyMatch(d.JSON["reasons"], `changed during the last test run`), true, lddtest.Reasons(d))
}

func TestDeliverArtifactDigest(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	lddtest.Tested(t, root)
	for _, action := range []string{"deploy", "release"} {
		lddtest.Equal(t, lddtest.Check(t, root, "--action", action).Code, 2, action+" without an artifact")
		lddtest.Equal(t, lddtest.Check(t, root, "--action", action, "--artifact", "registry.example/app:latest").Code, 2, action+" with a mutable tag")
	}
	lddtest.Equal(t, lddtest.Exists(deliveryRecord(root)), false, "a refusal writes nothing")
	r := lddtest.Check(t, root, "--action", "deploy", "--artifact", lddtest.Digest)
	lddtest.Equal(t, r.Code, 0, r.Out())
	rec := lddtest.Object(t, support.Read(t, deliveryRecord(root)))
	lddtest.Equal(t, rec["action"], "deploy")
	lddtest.Equal(t, rec["artifact"], lddtest.Digest)
	lddtest.Equal(t, rec["tested_tree"], r.JSON["tested_tree"])
	lddtest.Equal(t, lddtest.Check(t, root, "--action", "deploy", "--artifact", lddtest.Digest).Code, 0, "the delivery record never makes the tree unclean")
	m := lddtest.Check(t, root, "--action", "merge", "--artifact", lddtest.Digest)
	lddtest.Equal(t, m.Code, 0, "a merge may name a digest, as before: "+m.Out())
	lddtest.Equal(t, lddtest.Object(t, support.Read(t, deliveryRecord(root)))["artifact"], lddtest.Digest)
}

func TestDeliverRetiredSubcommands(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	for _, sub := range []string{"override", "archive-check"} {
		lddtest.Equal(t, lddtest.JhonGit(t, root, "deliver", sub, lddtest.DeliverChange).Code, 2, sub)
	}
}

// orchestrator.md "Risk": a high-risk change is delivered only with an
// independent verification on record.
func TestDeliverHighRiskNeedsVerification(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	support.Git(t, root, "checkout", "-q", "-b", "feat")
	support.Write(t, root, map[string]string{"a/a.go": "package a\n\nvar Limit = 10\n"})
	lddtest.Commit(t, root, "code without a test")
	// Its RED first, as the merge check holds it (T272).
	support.Write(t, root, map[string]string{"openspec/config.yaml": "test_command_override:\n  a: \"false\"\n"})
	lddtest.JhonGit(t, root, "executions", "run", lddtest.DeliverChange, "--json")
	support.Write(t, root, map[string]string{"openspec/config.yaml": "test_command_override:\n  a: \"true\"\n"})
	support.Git(t, root, "update-index", "-q", "--refresh")
	lddtest.Tested(t, root)
	r := lddtest.Check(t, root)
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, r.JSON["risk"].(map[string]any)["tier"], "high")
	lddtest.Equal(t, lddtest.AnyMatch(r.JSON["reasons"], `high risk \(a/a\.go: .*\) and has no independent verification`), true, lddtest.Reasons(r))

	support.Write(t, root, map[string]string{lddtest.DeliverDir + "/verify-report.md": "# Verify\n\nverdict: fail\n"})
	lddtest.Commit(t, root, "failed verify")
	lddtest.Equal(t, lddtest.Check(t, root).Code, 1, "a failing verdict verifies nothing")

	support.Write(t, root, map[string]string{lddtest.DeliverDir + "/verify-report.md": "# Verify\n\n**Verdict**: PASS WITH WARNINGS\n",
		// The record and the Prism review risk high asks for, which the merge holds (T272).
		lddtest.DeliverDir + "/tasks.md": "No spec change: a limit.\n\n- [x] done\n", lddtest.DeliverDir + "/review-prism.md": "facets: behavior\nverdict: pass\n"})
	lddtest.Commit(t, root, "verify")
	v := lddtest.Check(t, root)
	lddtest.Equal(t, v.Code, 0, v.Out())
	lddtest.Equal(t, v.JSON["verified_by"], "verify-report.md (verdict: pass)")

	// A Judgment Day record verifies nothing: Judgment Day was removed (T172).
	if err := os.Remove(filepath.Join(root, lddtest.DeliverDir, "verify-report.md")); err != nil {
		t.Fatal(err)
	}
	support.Write(t, root, map[string]string{lddtest.DeliverDir + "/judgments/2026-10-24-limit.md": "## CLOSE\n\n```json\n{\"verdict\":\"APPROVED\"}\n```\n"})
	lddtest.Commit(t, root, "judgment")
	lddtest.Equal(t, lddtest.Check(t, root).Code, 1, "a Judgment Day record is no verification")
}

func TestDeliverBelowHighRisk(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	lddtest.Tested(t, root)
	r := lddtest.Check(t, root)
	lddtest.Equal(t, r.Code, 0, r.Out())
	if r.JSON["risk"].(map[string]any)["tier"] == "high" {
		t.Error("tier is high")
	}
	lddtest.Equal(t, r.JSON["verified_by"], nil)
}

// A change whose delta specs name a scenario no test names is not ready, and
// says which; once a test names it, the same change is ready.
func TestDeliverUnnamedScenario(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	support.Write(t, root, map[string]string{
		lddtest.DeliverDir + "/specs/login/spec.md": "## ADDED Requirements\n### Requirement: Login\nThe system SHALL lock.\n#### Scenario: Locks after five tries\n- WHEN y\n- THEN locked\n",
	})
	lddtest.Commit(t, root, "spec")
	lddtest.Tested(t, root)
	r := lddtest.Check(t, root)
	lddtest.Equal(t, r.Code, 1, r.Out())
	lddtest.Equal(t, r.JSON["ready"], false)
	lddtest.Equal(t, lddtest.AnyMatch(r.JSON["reasons"], `"Locks after five tries"`), true, lddtest.Reasons(r))

	support.Write(t, root, map[string]string{"a/a_test.go": "package a\n\n// scenario: Locks after five tries\n"})
	lddtest.Commit(t, root, "test")
	lddtest.Tested(t, root)
	r = lddtest.Check(t, root)
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, r.JSON["ready"], true, lddtest.Reasons(r))
}

// An infrastructure deploy names the full commit it deploys from, which must
// be the tested HEAD; a release still needs a content digest.
func TestDeliverDeployNamesItsCommit(t *testing.T) {
	t.Parallel()
	root := lddtest.DeliverProject(t, "true")
	first := support.Git(t, root, "rev-parse", "HEAD")
	lddtest.Tested(t, root)
	head := strings.TrimSpace(support.Git(t, root, "rev-parse", "HEAD"))
	record := deliveryRecord(root)

	refused := "jhon deliver: '%s' is not an immutable artifact identifier: give its content digest (<name@>sha256:<hex>), or for an infrastructure deploy the full commit it deploys from; never a tag or a short sha\n"
	for _, a := range []string{head[:7], "v1.2.3"} {
		r := lddtest.Check(t, root, "--action", "deploy", "--artifact", a)
		lddtest.Equal(t, r.Code, 2, a)
		lddtest.Equal(t, r.Stdout, "")
		lddtest.Equal(t, r.Stderr, strings.ReplaceAll(refused, "%s", a))
	}
	rel := lddtest.Check(t, root, "--action", "release", "--artifact", head)
	lddtest.Equal(t, rel.Code, 2, "a release names a content digest")
	lddtest.Equal(t, rel.Stdout, "")
	lddtest.Equal(t, rel.Stderr, "jhon deliver: a release names its artifact by its content digest (<name@>sha256:<hex>); a commit names only an infrastructure deploy\n")
	merge := lddtest.Check(t, root, "--action", "merge", "--artifact", head)
	lddtest.Equal(t, merge.Code, 2, "a merge names no commit")
	lddtest.Equal(t, merge.Stdout, "")
	lddtest.Equal(t, merge.Stderr, "jhon deliver: a merge names no commit artifact; a commit names only an infrastructure deploy\n")
	named := lddtest.Check(t, root, "--action", "merge", "--artifact", "infra@"+head)
	lddtest.Equal(t, named.Code, 2, "a merge names no commit, named or bare")
	lddtest.Equal(t, named.Stdout, "")
	lddtest.Equal(t, named.Stderr, "jhon deliver: a merge names no commit artifact; a commit names only an infrastructure deploy\n")
	lddtest.Equal(t, lddtest.Exists(record), false, "a refusal writes nothing")

	ghost := lddtest.Check(t, root, "--action", "deploy", "--artifact", strings.Repeat("1", 40))
	lddtest.Equal(t, ghost.Code, 1, ghost.Out())
	lddtest.Equal(t, lddtest.AnyMatch(ghost.JSON["reasons"], `does not exist in this repository`), true, lddtest.Reasons(ghost))
	lddtest.Equal(t, lddtest.Exists(record), false, "a check that is not ready writes nothing")

	old := lddtest.Check(t, root, "--action", "deploy", "--artifact", strings.TrimSpace(first))
	lddtest.Equal(t, old.Code, 1, old.Out())
	lddtest.Equal(t, old.JSON["ready"], false)
	lddtest.Equal(t, lddtest.AnyMatch(old.JSON["reasons"], `is not HEAD`), true, lddtest.Reasons(old))
	lddtest.Equal(t, lddtest.Exists(record), false, "a check that is not ready writes nothing")

	r := lddtest.Check(t, root, "--action", "deploy", "--artifact", "infra@"+head)
	lddtest.Equal(t, r.Code, 0, r.Out())
	lddtest.Equal(t, lddtest.AnyMatch(r.JSON["notes"], `on no remote-tracking branch`), true, r.Out())
	rec := lddtest.Object(t, support.Read(t, record))
	lddtest.Equal(t, rec["action"], "deploy")
	lddtest.Equal(t, rec["artifact"], "infra@"+head)

	bare := lddtest.Check(t, root, "--action", "deploy", "--artifact", head)
	lddtest.Equal(t, bare.Code, 0, bare.Out())
	lddtest.Equal(t, lddtest.Object(t, support.Read(t, record))["artifact"], head, "the bare commit is recorded as given")
}
