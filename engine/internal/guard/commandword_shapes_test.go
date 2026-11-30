package guard

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// T228 B3 (odd/tasks/phase2-guards.md L125): the readings of a command
// word's parameter operators always hold what the shell makes of it. Each
// case is run by bash --norc and zsh -f with harmless words only (printf
// prints the expansion; nothing else runs), with the name unset, set
// empty and set on the line, and the shell's words must be one of
// wordVariants' readings. A shell that stops (`${X?}`) runs nothing.
func TestT228B3ReadingsHoldWhatTheShellDoes(t *testing.T) {
	words := []string{
		"${X:+y}echo", "${X+y}echo", "echo${X:+y}", "${X-y}echo", "${X:-y}echo", "${X=y}echo", "${X:=y}echo",
		"${X?}echo", "${X:?}echo", "${X:+y}${Z+w}echo", "a${X:-b}c",
	}
	lines := []struct {
		assign string
		vars   map[string]string
	}{
		{"", map[string]string{}},
		{"X=; ", map[string]string{"X": ""}},
		{"X=z; ", map[string]string{"X": "z"}},
	}
	for _, shell := range [][]string{{"bash", "--norc", "--noprofile", "-c"}, {"zsh", "-f", "-c"}} {
		path, err := exec.LookPath(shell[0])
		if err != nil {
			t.Logf("%s: not here, skipped", shell[0])
			continue
		}
		for _, l := range lines {
			for _, w := range words {
				c := exec.Command(path, append(shell[1:], l.assign+"printf '%s\\n' "+w)...)
				c.Env = []string{"PATH=/usr/bin:/bin"}
				out, err := c.Output()
				if err != nil {
					continue // the shell stopped: nothing runs
				}
				got := strings.Join(strings.Fields(string(out)), " ")
				var readings []string
				for _, v := range wordVariants(w, l.vars, nil) {
					readings = append(readings, strings.Join(strings.Fields(v), " "))
				}
				if !slices.Contains(readings, got) {
					t.Errorf("%s, %q%s: the shell gives %q, the readings %q", shell[0], l.assign, w, got, readings)
				}
			}
		}
	}
}
