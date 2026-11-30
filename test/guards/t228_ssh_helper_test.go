// T228's general rule, the owner's choice (odd/tasks/phase2-guards.md
// L135): only the texts a line hands a name or the positional parameters
// are judged as what a computed command word may run. The owner's line
// that decided it, with invented names: a function that hands its argument
// to ssh, called with a quoted remote command that holds sudo. Judging
// every quoted string refused it locally in every mode; it keeps the
// verdict 5dd2058 gave it: the class rule's question about the text a
// program the guard cannot read is handed (asked at the top and refused to
// a sub-agent in normal and yolo, passed with a note in super-yolo). No
// command here is run: each is a string in a hook payload.

package guards

import (
	"strings"
	"testing"
)

// t228SSHHelper is the owner's shape: the remote command is the function's
// argument, which its body hands to ssh's input, never runs.
const t228SSHHelper = `r() { printf '%s\n' "$1" | timeout 30 $SSH -o BatchMode=yes ops@build.example.invalid bash -s; }; ` +
	`r 'sudo systemctl restart demo-api; sudo journalctl -u demo-api -n 20 --no-pager'`

func TestT228AnSSHHelpersRemoteCommandKeepsItsVerdict(t *testing.T) {
	t.Parallel()
	want := map[string]map[string]string{
		"normal":     {"top": "ask", "sub": "refuse"},
		"yolo":       {"top": "ask", "sub": "refuse"},
		"super-yolo": {"top": "allow", "sub": "allow"},
	}
	for _, mode := range t292Modes {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s, _ := t228Setup(t, mode)
			for _, c := range t292Callers() {
				where := "sub"
				if c.o.top {
					where = "top"
				}
				r := s.bash(t, t228SSHHelper, c.o)
				if got := t292VerdictOf(t, r); got != want[mode][where] || strings.Contains(r.Stdout+r.Stderr, "written on the line") {
					t.Errorf("%s, %s: %s (%s%s), want %s, the class rule's question, and no text judged as a local line", mode, c.name, got, r.Stdout, r.Stderr, want[mode][where])
				}
			}
		})
	}
}
