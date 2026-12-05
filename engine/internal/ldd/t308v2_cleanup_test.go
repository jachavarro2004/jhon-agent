package ldd

import (
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/typed"
)

// T308 verifier probe: cleanup with only one of worktree and branch
// typable gives the typable one's command, names the other in words, and
// never puts the untypable value inside a command.
func TestT308vCleanupWithOneUntypableValue(t *testing.T) {
	for _, tc := range []struct {
		wt, br string
		merged bool
		want   []string
	}{
		{"/w/x\ry", "feature/x", true, []string{"git branch -D feature/x"}},
		{"/w/ok", "feature/x", true, []string{"git worktree remove /w/ok", "git branch -D feature/x"}},
		{"/w/x\u202ey", "feature/x", false, []string{"git branch -D feature/x"}},
		{"/w/x\xffy", "b\x01", true, []string{}},
	} {
		wt, br := tc.wt, tc.br
		c := Cleanup{Change: "c", Worktree: &wt, Branch: &br, Merged: tc.merged, Left: []string{}, into: "main"}
		if !tc.merged {
			c.Left = []string{"1 commit not on main: x"}
		}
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
		// The value no line can hold is named in words, escaped (T308).
		if strings.ContainsAny(n, "\r\u202e\x01") || (!typed.Typable(wt) || !typed.Typable(br)) && !strings.Contains(n, "cannot be typed safely") {
			t.Errorf("note %q", n)
		}
	}
}
