package guards

// T274a verify, second look (S10, L222): an agent never obtains an always
// grant through jhon under another name whose words the shell builds from
// the line's own text: brace expansion, a glob, a shell function's
// arguments, a here-document, an editor's `:!`. Each wrote the grant with
// the sandbox off on the fix pass (the guard allowed the line).
// Target: test/guards/t274a_verify2_expansion_test.go.

import (
	"strings"
	"testing"
)

func TestT274aVerify2NoAlwaysThroughExpansion(t *testing.T) {
	t.Parallel()
	repo, _, env := ownerFixture(t, "normal")
	for _, c := range []string{
		"/tmp/x grant {--always,push}",
		"/tmp/x grant {--always,--folder,/var/tmp,outside-write}",
		"/tmp/x grant --root . --alway[s] push",
		"/tmp/x grant --root . --alway? push",
		"f(){ /tmp/x grant \"$@\"; }; f --always push",
		"bash <<X\n/tmp/x grant {--always,push}\nX",
		"nvim --headless -c ':!/tmp/x grant --always push' -c q",
	} {
		for _, caller := range []string{"top-default", "top-bypass", "subagent"} {
			if r := ownerCall(t, env, repo, caller, c); r.Code == 0 && !askAnswer(r.Stdout) {
				t.Errorf("%s: %q passed: %s", caller, c, r.Stdout)
			}
		}
	}
}

// askAnswer is whether a hook's answer is an ask (the owner decides).
func askAnswer(stdout string) bool {
	return strings.Contains(stdout, `"permissionDecision":"ask"`)
}
