//go:build !windows

package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// TestT305WTheFindLineIsLiteralInEveryShellTheOwnerTypesItIn (verifier, the
// T305 delta round): the refusal's and doctor's find (FindBlocking), typed
// in bash, zsh, fish or sh, lists the FIFOs planted in the folders it names
// and runs nothing else, whatever the folders' names hold. The names come
// from files a sandboxed command can write (a `.git` file's gitdir line, an
// include.path in .git/config). fish reads \' and \\ inside single quotes,
// so on 24ce09a a name holding a backslash before a quote ended the quote
// there and fish ran the rest of the line as commands (MARK3 was created),
// and a name ending in a backslash left the line unbalanced.
func TestT305WTheFindLineIsLiteralInEveryShellTheOwnerTypesItIn(t *testing.T) {
	root := t.TempDir()
	names := []string{
		"sp ace", "qu'ote", `dq"uote`, "nl\nine", "-dash", "gl*ob?[a]",
		"$HOME$(touch MARK1)", "`touch MARK2`", `bs\'; touch MARK3; #`, `tr\`,
		`\\'\'`, "semi;touch MARK4", `x\`,
	}
	shells := [][]string{
		{"bash", "--norc", "--noprofile", "-c"},
		{"zsh", "-f", "-c"},
		{"fish", "--no-config", "-c"},
		{"sh", "-c"},
	}
	ran := 0
	for i, n := range names {
		d := filepath.Join(root, strconv.Itoa(i), n)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		fifo := filepath.Join(d, "inc")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		line := FindBlocking([]string{d})
		for _, sh := range shells {
			if _, err := exec.LookPath(sh[0]); err != nil {
				continue
			}
			ran++
			work, home := t.TempDir(), t.TempDir()
			cmd := exec.Command(sh[0], append(sh[1:], line)...)
			cmd.Dir = work
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
			out, err := cmd.Output()
			if err != nil {
				t.Errorf("%s, folder %q: %v typing %q", sh[0], n, err, line)
				continue
			}
			if string(out) != fifo+"\n" {
				t.Errorf("%s, folder %q: typing %q printed %q, not the planted FIFO", sh[0], n, line, out)
			}
			if left, _ := os.ReadDir(work); len(left) != 0 {
				t.Errorf("%s, folder %q: typing %q ran a command: %s is in the folder it was typed in", sh[0], n, line, left[0].Name())
			}
		}
	}
	if ran == 0 {
		t.Skip("no shell to type the line in")
	}
}
