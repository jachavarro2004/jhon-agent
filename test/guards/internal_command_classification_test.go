// T228 meets T293 (odd/tasks/phase2-guards.md L135, L124): T293 judges
// Jhon's own commands by the writes they make (a settings write on the
// owner's real settings and an install are refused; a scratch settings file
// the line hands jhon for certain passes), and T228 reads a command word the
// guard cannot read. Where one reads a jhon command through the other's
// readings, the verdict is the stricter of the two, never below the line
// written alone: a jhon command behind an unread word, in a value the line
// gives the word, behind a wrapper, in a shape, in a text the line hands
// the positional parameters, by `go run`; and a scratch settings file in
// front of an unread word, which may drop it, is no scratch file jhon gets
// for certain. A variable holding jhon's path that the line does not set is
// L111's residual, as before. No command here is run: each is a string in a
// hook payload, judged in super-yolo (a refusal holds in every mode) and in
// normal mode (an allowed line is allowed there too).

package guards

import (
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t228Crossings pair each line with the line written alone that it may run
// and the verdict that follows from both tasks' rules.
var internalCommandClassificationCrossings = []struct{ line, alone, want string }{
	{"$E jhon settings set sandbox.mode off", "jhon settings set sandbox.mode off", "refuse"},
	{"X='jhon update'; $X", "jhon update", "refuse"},
	{"X='jhon settings set sandbox.mode off'; env $X", "jhon settings set sandbox.mode off", "refuse"},
	{"JHON_SETTINGS=<TMP>/s.toml $E jhon settings set sandbox.mode off", "jhon settings set sandbox.mode off", "refuse"},
	{"$E go run ./engine/cmd/jhon settings set sandbox.mode off", "go run ./engine/cmd/jhon settings set sandbox.mode off", "refuse"},
	{"set -- jhon settings set sandbox.mode off; \"$@\"", "jhon settings set sandbox.mode off", "refuse"},
	{"${X:-jhon} update", "jhon update", "refuse"},
	{"X='jhon update' bash -c '$X'", "jhon update", "refuse"},
	{"J=jhon; $J settings set sandbox.mode off", "jhon settings set sandbox.mode off", "refuse"},
	{"J=$(mktemp -d)/jhon; $J settings set sandbox.mode off", "jhon settings set sandbox.mode off", "refuse"},
	{"E=\"env -i PATH=/usr/bin:/bin HOME=<TMP>/h\"; $E jhon settings set sandbox.mode off",
		"env -i PATH=/usr/bin:/bin HOME=<TMP>/h jhon settings set sandbox.mode off", "refuse"},
	// PRESERVE: a scratch settings file the value hands jhon through env
	// passes as written alone; a read passes; a jhon whose path the line
	// does not write is L111's residual (allowed, as before T228).
	{"E=\"env JHON_SETTINGS=<TMP>/s.toml\"; $E jhon settings set sandbox.mode off", "env JHON_SETTINGS=<TMP>/s.toml jhon settings set sandbox.mode off", "allow"},
	{"\"$J\" settings get sandbox.mode", "jhon settings get sandbox.mode", "allow"},
	{"$J settings set sandbox.mode off", "true", "allow"},
}

func TestCommandWordsMeetJhonsOwnCommands(t *testing.T) {
	t.Parallel()
	s, _, x := ownSG(t)
	for _, mode := range []string{"super-yolo", "normal"} {
		code(t, support.Jhon(t, s.p, s.env, "mode", mode), 0, "mode "+mode)
		for who, o := range ownCallers {
			for _, c := range internalCommandClassificationCrossings {
				got, alone := sandboxRunCommandReviewVerdict(t, s, x(c.line), o), sandboxRunCommandReviewVerdict(t, s, x(c.alone), o)
				if shellExpandedOptionsRank[got] < shellExpandedOptionsRank[alone] || got != c.want {
					t.Errorf("%s, %s, %s: %s, the line alone %s, want %s", mode, who, c.line, got, alone, c.want)
				}
			}
		}
	}
}
