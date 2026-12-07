package audit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	grantstore "github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"time"
)

// T274a: the grants' history keeps the folder of an outside-write always,
// so the audit never reads it as the project's whole class; an always of
// a class covers the project as a grant for a while does, until revoked.
func TestAuditReadsAnOutsideWriteAlwaysByItsFolder(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	saved := grantstore.AlwaysFence
	grantstore.AlwaysFence = func(string) string { return "" }
	t.Cleanup(func() { grantstore.AlwaysFence = saved })
	folder := filepath.Join(t.TempDir(), "media")
	must(t, os.Mkdir(folder, 0o700))
	_, err := grantstore.GrantAlways(testRoot, "outside-write", folder)
	must(t, err)
	_, err = grantstore.GrantAlways(testRoot, "push", "")
	must(t, err)
	s, errs := LoadSession(piSessionWith(t, pstart("tui")))
	if len(errs) > 0 {
		t.Fatalf("session: %+v", errs)
	}
	grants := ownerGrants(s)
	at := isodate.Format(time.Now().Add(time.Minute))
	if g := liveGrant(grants, []string{"outside-write"}, at, testRoot); g != nil {
		t.Errorf("an outside-write always of one folder reads as the project's class: %+v", *g)
	}
	if g := liveGrant(grants, []string{"push"}, at, testRoot); g == nil {
		t.Error("push always does not cover the project")
	}
	real, _ := filepath.EvalSymlinks(folder)
	found := false
	for _, r := range grantstore.History() {
		found = found || (r.Class == "outside-write" && r.Folder == real)
	}
	if !found {
		t.Errorf("the history lost the folder: %+v", grantstore.History())
	}
	must(t, grantstore.RevokeAlways(testRoot, "push", ""))
	if g := liveGrant(ownerGrants(s), []string{"push"}, at, testRoot); g != nil {
		t.Errorf("a revoked always still covers: %+v", *g)
	}
}
