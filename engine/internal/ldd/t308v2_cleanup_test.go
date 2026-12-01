package ldd

import (
	"strings"
	"testing"
)

// T308 verifier probe: cleanup with only one of worktree and branch
// typable gives the typable one's command, names the other in words, and
// never puts the untypable value inside a command.
func TestT308vCleanupWithOneUntypableValue(t *testing.T) {
	tr, fa := true, false
	for _, tc := range []struct {
		wt, br string
		merged *bool
		want   []string
	}{
		{"/w/x\ry", "feature/x", &tr, []string{"git branch -d feature/x"}},
		{"/w/ok", "feature/x", &tr, []string{"git worktree remove /w/ok", "git branch -d feature/x"}},
		{"/w/x\u202ey", "feature/x", &fa, []string{}},
		{"/w/x\xffy", "b\x01", &tr, []string{}},
	} {
		wt, br := tc.wt, tc.br
		c := Cleanup{Change: "c", Worktree: &wt, Branch: &br, Merged: tc.merged, into: "main"}
		got := c.commands()
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%q %q: commands %q, want %q", wt, br, got, tc.want)
		}
		n := c.Note()
		t.Logf("note: %q", n)
		for _, cmd := range got {
			if strings.ContainsAny(cmd, "\r\u202e\x01") {
				t.Errorf("command holds an untypable value: %q", cmd)
			}
		}
		if !strings.HasSuffix(n, "(jhon removes nothing)") {
			t.Errorf("note %q", n)
		}
	}
}
