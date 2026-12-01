//go:build !windows

package hook

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// findTableNames are the folder names TestT305TheFindLineIsLiteralForEveryName
// types (T305, B1 of odd/tasks/phase2-guards.md L183): every byte 0x01-0x7f
// but `/` alone, and each with a quote, a backslash, a double quote, `$`, a
// backtick, a newline, `;`, `#`, `~`, `{` or `*` before and after it, after
// a leading dash and before a trailing backslash; then a few UTF-8 names.
func findTableNames() []string {
	specials := []string{"'", `\`, `"`, "$", "`", "\n", ";", "#", "~", "{", "*"}
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if n == "." || n == ".." || strings.ContainsAny(n, "/\x00") || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	for b := 0x01; b <= 0x7f; b++ {
		c := string(rune(b))
		add(c)
		for _, s := range specials {
			add(c + s)
			add(s + c)
		}
		add("-" + c)
		add(c + `\`)
	}
	for _, n := range []string{"ñandú", "日本語", "emoji 🙂", "é'\\\"", " nbsp", "ä\\"} {
		add(n)
	}
	return out
}

// Every name of findTableNames, in a folder holding one FIFO: FindBlocking's
// line, typed in bash, zsh, fish and sh (each one present), prints exactly
// that FIFO and creates nothing in the folder it is typed in. The lines go
// to each shell in batches, each followed by a marker, so a line that ran
// anything else, or swallowed the next, shows in the batch's output.
func TestT305TheFindLineIsLiteralForEveryName(t *testing.T) {
	names := findTableNames()
	root := t.TempDir()
	type entry struct{ line, want string }
	entries := make([]entry, len(names))
	for i, n := range names {
		d := filepath.Join(root, fmt.Sprint(i), n)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("%q: %v", n, err)
		}
		fifo := filepath.Join(d, "inc")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		entries[i] = entry{FindBlocking([]string{d}), fifo + "\n"}
	}
	shells := [][]string{
		{"bash", "--norc", "--noprofile", "-c"},
		{"zsh", "-f", "-c"},
		{"fish", "--no-config", "-c"},
		{"sh", "-c"},
	}
	typed := 0
	for _, sh := range shells {
		if _, err := exec.LookPath(sh[0]); err != nil {
			t.Logf("%s is not installed: not typed there", sh[0])
			continue
		}
		const batch = 100
		for start := 0; start < len(entries); start += batch {
			end := min(start+batch, len(entries))
			var script, want strings.Builder
			for i := start; i < end; i++ {
				fmt.Fprintf(&script, "%s\necho @@%d\n", entries[i].line, i)
				fmt.Fprintf(&want, "%s@@%d\n", entries[i].want, i)
			}
			work, home := t.TempDir(), t.TempDir()
			cmd := exec.Command(sh[0], append(sh[1:], script.String())...)
			cmd.Dir = work
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
			out, err := cmd.Output()
			if err != nil || string(out) != want.String() {
				// Name the first line that went wrong, typed alone.
				for i := start; i < end; i++ {
					one := exec.Command(sh[0], append(sh[1:], entries[i].line)...)
					one.Dir, one.Env = t.TempDir(), cmd.Env
					if got, err := one.Output(); err != nil || string(got) != entries[i].want {
						t.Errorf("%s, folder %q: typing %q gave %q, %v", sh[0], names[i], entries[i].line, got, err)
						break
					}
				}
				t.Errorf("%s: batch %d-%d: %v", sh[0], start, end-1, err)
			}
			if left, _ := os.ReadDir(work); len(left) != 0 {
				t.Errorf("%s: batch %d-%d ran a command: %s is in the folder it was typed in", sh[0], start, end-1, left[0].Name())
			}
			typed += end - start
		}
	}
	t.Logf("%d names, %d lines typed", len(names), typed)
	if typed == 0 {
		t.Skip("no shell to type the lines in")
	}
}
