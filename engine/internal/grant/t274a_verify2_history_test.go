package grant

// T274a verify, second look (A3): History merges the grants' and the always
// history in grant order, and a revocation ends only its own scope.
// Target: engine/internal/grant/t274a_verify2_history_test.go.

import (
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/isodate"
)

func TestT274aVerify2HistoryOrderAndRevocationScopes(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	proj := t.TempDir()
	at := func(d time.Duration) string { return isodate.Format(time.Now().Add(d)) }
	if err := Write(Record{Class: "push", Root: proj, GrantedAt: at(-2 * time.Hour), ExpiresAt: at(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantAlways(proj, "push", ""); err != nil {
		t.Fatal(err)
	}
	if err := Write(Record{Class: "remote", Root: proj, GrantedAt: at(time.Minute), ExpiresAt: at(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	h := History()
	if len(h) != 3 || h[0].Scope != "" || h[1].Scope != ScopeAlways || h[2].Class != "remote" {
		t.Fatalf("History() not in grant order: %+v", h)
	}
	if err := Revoke(proj, "push"); err != nil {
		t.Fatal(err)
	}
	if !Always(proj, "push") {
		t.Error("revoking push for a while ended its always grant")
	}
	for _, r := range History() {
		if r.Scope == ScopeAlways && r.ExpiresAt != Forever {
			t.Errorf("the always grant's history line ended with the grant for a while: %+v", r)
		}
	}
	if err := RevokeAlways(proj, "push", ""); err != nil {
		t.Fatal(err)
	}
	if Always(proj, "push") {
		t.Error("RevokeAlways left push always")
	}
	if !Live(proj, "remote") {
		t.Error("revoking push always ended remote for a while")
	}
}

// ADVISORY: the store at another state home's path is the owner's as
// jhon/grants is (grantsPath), whatever XDG_STATE_HOME the guard sees.
func TestT274aVerify2AlwaysAtAnyStatePathIsTheOwners(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, p := range []string{"/other/jhon/always/k.json", "/h/.local/state/jhon/always/k.json"} {
		if !InGrants(p) {
			t.Errorf("InGrants(%s) = false; /other/jhon/grants/x is true", p)
		}
	}
}
