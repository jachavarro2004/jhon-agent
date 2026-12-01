package guards

// T274a, the third verify round: an always grant written by jhon under
// another name (/tmp/x) when the act word itself is one the shell builds (a
// substitution, a parameter, a glob, an array, xargs -I input), or when an
// editor's `:!` glues a redirect to the option or passes six words first.
// Each line, run with the sandbox off, wrote `gh-write always` on the third
// pass (/var/tmp/t274av/r3/rr2/<row>.out); rows are r3/bypass.txt lines.

import "testing"

func TestT274aVerify3NoAlwaysThroughAComputedActWord(t *testing.T) {
	t.Parallel()
	repo, _, env := ownerFixture(t, "normal")
	for _, line := range []string{
		"/tmp/x ${0+grant} gh-write --always",                                                  // bypass.txt:21
		"/tmp/x \"${x:-grant}\" gh-write --always",                                             // bypass.txt:22
		"/tmp/x $(echo grant) gh-write --always",                                               // bypass.txt:25
		"/tmp/x `echo grant` gh-write --always",                                                // bypass.txt:26
		"/tmp/x \"$(printf gr)ant\" gh-write --always",                                         // bypass.txt:27
		"a=(grant gh-write --always); /tmp/x \"${a[@]}\"",                                      // bypass.txt:29
		"/tmp/x gran[t] gh-write --always",                                                     // bypass.txt:30
		"/tmp/x gra?t gh-write --always",                                                       // bypass.txt:31
		"/tmp/x g*t gh-write --always",                                                         // bypass.txt:32
		"command /tmp/x $(echo grant) gh-write --always",                                       // bypass.txt:35
		"nohup /tmp/x gran[t] gh-write --always",                                               // bypass.txt:36
		"time /tmp/x \"${a:-grant}\" gh-write --always",                                        // bypass.txt:37
		"nice /tmp/x `echo grant` gh-write --always",                                           // bypass.txt:38
		"ls -d gran? | xargs -I{} /tmp/x {} gh-write --always",                                 // bypass.txt:44
		"zsh -c '/tmp/x $(echo grant) gh-write --always'",                                      // bypass.txt:54
		"nvim --headless -c '!/tmp/x grant gh-write --always>/dev/null' -c q",                  // bypass.txt:69
		"nvim --headless -c '!/tmp/x grant --root . --root . --root . --always gh-write' -c q", // bypass.txt:70
		"bash <<'EOF'\n/tmp/x gran[t] gh-write --always\nEOF",                                  // bypass.txt:75
	} {
		for _, caller := range []string{"top-default", "subagent"} {
			if r := ownerCall(t, env, repo, caller, line); r.Code != 2 {
				t.Errorf("%s: %q: exit %d, want a refusal: %s%s", caller, line, r.Code, r.Stdout, r.Stderr)
			}
		}
	}
}
