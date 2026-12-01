package guard

// T300, second adversarial round (verifier). Two ways a sed option or a
// script reaches GNU sed other than as the rule read it.
//
// 1. Option order. sedReadOnly reads options wherever they stand (GNU
// getopt permutes) and takes -e's script as the script, the first operand
// as a file. With POSIXLY_CORRECT in the environment GNU getopt stops at the
// first operand, as BSD sed's getopt (macOS) always does: `sed 'w x' -e p`
// then runs the script `w x` and truncates x. BSD sed's -l takes no value.
//
// 2. xargs input. GNU xargs reads quotes and backslashes in its input and
// strips an -I line's leading blanks; the guard's reading of a visible feed
// splits on blanks only, so `'-i'` reached sed as -i (victim truncated).

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestReadOnlySedNeverReliesOnOptionOrder(t *testing.T) {
	lines := []string{
		"sed 'w x' -e p",
		"git show HEAD:a | sed 's/a/b/w x' -e p",
		"sed -n 'w x' --expression=p",
		"sed 'w x' -n -e 1p a.txt",
		"sed -l 'w x' -e p",
		"sed -nl 'w x' -e p",
	}
	for _, l := range lines {
		if ReadOnly(l, func(string) bool { return false }, nil) == "" {
			t.Errorf("%s: passed; with POSIXLY_CORRECT set, or BSD sed, the operand `w x` is the script", l)
		}
	}
	// The effect, with the real GNU sed and POSIXLY_CORRECT set.
	sed, err := exec.LookPath("sed")
	if err != nil {
		return
	}
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	os.Mkdir(empty, 0o755)
	victim := filepath.Join(dir, "x")
	if err := os.WriteFile(victim, []byte("victim\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sed, "w x", "-e", "p")
	cmd.Dir, cmd.Env = dir, []string{"PATH=" + empty, "POSIXLY_CORRECT=1"}
	_ = cmd.Run()
	if b, _ := os.ReadFile(victim); len(b) == 0 && ReadOnly("sed 'w x' -e p", func(string) bool { return false }, nil) == "" {
		t.Errorf("sed 'w x' -e p passes the guard, and with POSIXLY_CORRECT set the real sed truncated x")
	}
}

func TestReadOnlySedXargsQuotedInput(t *testing.T) {
	for _, l := range []string{
		`echo "'-i'" victim | xargs sed d`,
		`printf '%s\n' '"-i"' victim | xargs sed d`,
		`echo '\-i' victim | xargs sed d`,
		`xargs sed d <<< "'-i' victim"`,
		`echo "'--in-place'" victim | xargs sed d`,
		`printf '%s\n' ' -i' | xargs -I{} sed d {} victim`,
		`printf '%s\n' "'-i'" | xargs -I{} sed d {} victim`,
		`echo -e '\0055i' victim | xargs sed d`,
		`echo "'-es/a/b/w victim'" | xargs sed -n -e p`,
	} {
		if ReadOnly(l, func(string) bool { return false }, nil) == "" {
			t.Errorf("%s: passed; xargs hands sed -i (or an -e script) the guard read as a quoted operand", l)
		}
	}
}
