package guard

import (
	"strings"
	"testing"
)

// T273: the wait lift under `foreground` holds only on positive proof
// (WaitsInForeground): every loop the detector reports is located by the
// shell reader, in the foreground, under programs whose names it resolved.
func TestT273WaitsInForegroundNeedsEveryLoopLocated(t *testing.T) {
	const loop = "while ! test -f /tmp/done; do sleep 5; done"
	for c, want := range map[string]bool{
		"LOOP":                          true,
		"LOOP; tail -3 x":               true,
		"echo hi && LOOP":               true,
		"bash -c 'LOOP'":                true,
		`sh -c "LOOP"`:                  true,
		"LOOP | cat":                    true,
		"(LOOP) &":                      false,
		"LOOP &":                        false,
		"nohup sh -c 'LOOP' &":          false,
		"setsid bash -c 'LOOP'":         false,
		"eval 'LOOP &'":                 false,
		"echo 'LOOP &' | bash":          false,
		"bash <<< 'LOOP &'":             false,
		`"nohup" bash -c 'LOOP'`:        false,
		`\nohup bash -c 'LOOP'`:         false,
		"script -qc 'LOOP &' /dev/null": false,
		`python3 -c 'import os; os.system("LOOP &")'`:              false,
		"$runner bash -c 'LOOP'":                                   false,
		`bash -c "$(echo LOOP)"`:                                   false,
		"cat <(LOOP)":                                              false,
		"LOOP; echo 'while x; do sleep 1; done'":                   false,
		"bash -c 'LOOP &'":                                         false,
		"while read l; do echo $l; done < f; LOOP":                 true,
		"if true; then LOOP; fi":                                   true,
		"for i in 1 2; do echo; done; LOOP":                        true,
		"LOOP; while ! test -f /tmp/b; do sleep 1; done":           true,
		"while ! test -f /tmp/b; do sleep 1; done & LOOP":          false,
		"bash -c 'LOOP' &":                                         false,
		"bash -o pipefail -c 'LOOP'":                               true,
		"x=1 bash -c 'LOOP'":                                       true,
		"'bash' -c 'LOOP'":                                         true,
		"$(echo bash) -c 'LOOP'":                                   false,
		"this is not ( a line":                                     false,
		"while ! test -f /tmp/d; do sleep 5; end":                  false,
		"until test -f /tmp/d; do sleep 5; done":                   true,
		"until test -f /tmp/d; do sleep 5; done >/dev/null 2>&1 &": false,
	} {
		line := strings.ReplaceAll(c, "LOOP", loop)
		if got := WaitsInForeground(line); got != want {
			t.Errorf("WaitsInForeground(%q) = %v, want %v", line, got, want)
		}
	}
}
