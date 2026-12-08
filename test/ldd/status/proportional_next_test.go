package status

import (
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// What status suggests follows what the change needs (T31b, L328 advisories
// 1, 2, 5 and 7): an unneeded proposal is never next, a folder change is not
// archived before its light verify passes, a folderless change lists no
// folder artifacts, and a light verify passes only a RED before GREEN.

// folderChange is lddtest.SmallRepo with a folder for change c1 holding files.
func folderChange(t *testing.T, files map[string]string) string {
	t.Helper()
	root := lddtest.SmallRepo(t)
	support.Write(t, root, files)
	return root
}

// A partial proposal.md the change does not need is not suggested.
func TestPartialProposalNotNeededIsNotNext(t *testing.T) {
	t.Parallel()
	root := folderChange(t, map[string]string{"openspec/changes/c1/proposal.md": "## Why\n"})
	s := lddtest.StatusJSON(t, root, "c1")
	lddtest.Equal(t, s["needs"].(map[string]any)["proposal"], false, s["needs"])
	lddtest.Equal(t, s["next"], "apply", s["notes"])
}

// A folder change whose light verify is due is verified before it is
// archived; a failing light verify, or one of another tree, keeps it at
// verify.
func TestFolderChangeVerifiesBeforeArchive(t *testing.T) {
	t.Parallel()
	root := folderChange(t, map[string]string{"openspec/changes/c1/tasks.md": "## Intent\nDelivers: B is 1\n\n- [x] B is 1\n"})
	lddtest.RedGreenRuns(t, root, "c1")
	lddtest.Equal(t, lddtest.StatusJSON(t, root, "c1")["next"], "verify", "light verify due")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "verify", "c1", "--verdict", "fail").Code, 0)
	lddtest.Equal(t, lddtest.StatusJSON(t, root, "c1")["next"], "verify", "a failing light verify")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "verify", "c1", "--verdict", "pass").Code, 0)
	lddtest.Equal(t, lddtest.StatusJSON(t, root, "c1")["next"], "verify", "a pass of HEAD's tree, not the tested one")
	lddtest.Commit(t, root, "slice")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", "c1").Code, 0, "GREEN on the slice commit")
	lddtest.Equal(t, lddtest.StatusJSON(t, root, "c1")["next"], "verify", "a newer GREEN")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "verify", "c1", "--verdict", "pass").Code, 0)
	lddtest.Equal(t, lddtest.StatusJSON(t, root, "c1")["next"], "archive", "a passing light verify of the tested tree")
}

// A folderless change lists no artifacts: it has no folder to hold them.
func TestFolderlessListsNoArtifacts(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	raw := []byte(lddtest.JhonGit(t, root, "status", lddtest.SmallChange, "--json").Stdout)
	lddtest.Equal(t, string(lddtest.Field(t, raw, "artifacts")), "[]")
}

// A passing light verify of a change with no RED before GREEN is refused,
// and writes nothing; a failing one is recorded.
func TestExecutionsVerifyPassNeedsRedBeforeGreen(t *testing.T) {
	t.Parallel()
	root := lddtest.SmallRepo(t)
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "run", lddtest.SmallChange).Code, 0, "GREEN without RED")
	before := support.Read(t, filepath.Join(root, lddtest.SmallRecord))
	r := lddtest.JhonGit(t, root, "executions", "verify", lddtest.SmallChange, "--verdict", "pass")
	lddtest.Equal(t, r.Code, 2, r.Stderr)
	lddtest.Equal(t, r.Stdout, "")
	lddtest.Equal(t, r.Stderr, "jhon executions: no RED before GREEN on record for "+lddtest.SmallChange+": a light verify passes a change whose new test failed first; run `jhon executions run "+lddtest.SmallChange+" --affected <base>` while its new test fails (RED), a unit's run (`--affected`) between, and `--affected <base>` again once it passes (GREEN), where <base> is the commit the slice started from (with none, a full `jhon executions run "+lddtest.SmallChange+"`)\n")
	lddtest.Equal(t, support.Read(t, filepath.Join(root, lddtest.SmallRecord)), before, "nothing written")
	lddtest.Equal(t, lddtest.JhonGit(t, root, "executions", "verify", lddtest.SmallChange, "--verdict", "fail").Code, 0, "a fail is recorded")
	lddtest.Equal(t, len(lddtest.LightVerifyNotes(t, filepath.Join(root, lddtest.SmallRecord))), 1)
}
