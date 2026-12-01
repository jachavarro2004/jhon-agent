package guard

import "testing"

// A computed word fails closed for the acts that give a permission only:
// other programs' `workspace` and `ldd` subcommands take computed words
// every day.
func TestT274aAComputedWordFailsClosedForPermissionActsOnly(t *testing.T) {
	for _, c := range []struct {
		words []string
		want  string
	}{
		{[]string{"grant", "$X", "push"}, "grant"},
		{[]string{"mode", "$M"}, "mode"},
		{[]string{"workspace", "$PKG", "run", "build"}, ""},
		{[]string{"workspace", "select", "$ENV"}, ""},
		{[]string{"ldd", "$BIN"}, ""},
	} {
		if got := computedAct(c.words); got != c.want {
			t.Errorf("computedAct(%q) = %q, want %q", c.words, got, c.want)
		}
	}
}
