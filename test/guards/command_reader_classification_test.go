package guards

import "testing"

// t228L7Data are lines that name a removal only as data to a program that
// never runs its arguments, by its own bare name, with no function or
// alias of that name on the line: they keep their verdict.
var commandReaderClassificationData = []string{
	"ls src", "cat notes.txt", `echo "rm -rf ~"`, `printf '%s\n' 'rm -rf ~'`, "printf -v x '%s' y", "test -v HOME",
	"[ -v HOME ]", `print -P '%F{red}x%f'`, "grep -rn 'rm -rf' .", "rg 'rm -rf ~' docs", "git -c core.sshCommand='ssh -i k' fetch",
	"GIT_SSH_COMMAND='ssh -o BatchMode=yes' git fetch", "EDITOR=vim git commit", "PAGER=cat git log", "git difftool -y",
	"git grep -O x", "git clone . x", "sed -n '/rm -rf/p' x.sh", "sed 's/a/b/' x", "ls *(e:'[[ -d $REPLY ]]':)",
}

// TestL7Blockers: each is refused or unreadable, never allowed.
func TestL7Blockers(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range commandReaderCasesBlock {
		notAllowed(t, s, c)
	}
}

// TestL7AllowedAndData: harmless e strings and data keep their verdict.
func TestL7AllowedAndData(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range append(append([]string{}, commandReaderCasesAllow...), commandReaderClassificationData...) {
		allowed(t, s, c)
	}
}

// TestL7KnownHoles pins the lines L8 left outside this round: they are allowed as before.
func TestL7KnownHoles(t *testing.T) {
	t.Parallel()
	s := newSG(t)
	for _, c := range commandReaderCasesKnown {
		allowed(t, s, c)
	}
}
