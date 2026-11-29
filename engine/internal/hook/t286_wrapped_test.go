package hook

import (
	"fmt"
	"testing"
)

// T286 S2: the run of a wrapped call reads back the agent's command from
// its own program, in every shape the runtimes build (wrappedLine, pi's
// `<shell> -c <command>`), and from no other program.
func TestWrappedCommandReadsTheAgentsCommandBack(t *testing.T) {
	const shell, command = "/usr/bin/bash", "aws s3 rm s3://b/x --recursive | cat"
	file := "/tmp/jhon-cwd-0123456789abcdef0123456789abcdef"
	for _, c := range []struct {
		name    string
		program []string
		want    string
	}{
		{"pi and a background call", []string{shell, "-c", command}, command},
		{"a command that opens with -", []string{shell, "-c", "--", "-x"}, "-x"},
		{"a call in the foreground", []string{shell, "-c", fmt.Sprintf(reportLastDir, file), shell, command}, command},
		{"pi's login shell", []string{shell, "-l", "-c", command}, command},
		{"another script in front", []string{shell, "-c", "eval \"$1\"", shell, command}, ""},
		{"another file", []string{shell, "-c", fmt.Sprintf(reportLastDir, "/tmp/x"), shell, command}, ""},
		{"no -c", []string{shell, "deploy.sh"}, ""},
		{"-c first", []string{"-c", command}, ""},
		{"words after the command", []string{shell, "-c", command, "x", "y"}, ""},
	} {
		if got := WrappedCommand(c.program); got != c.want {
			t.Errorf("%s: %q; want %q", c.name, got, c.want)
		}
	}
}
