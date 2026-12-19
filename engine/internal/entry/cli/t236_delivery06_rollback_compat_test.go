package cli

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

// A path occupied by an external file cannot contain a managed command link.
// The no-op rollback must preserve the file and its existing CLI contract.
func TestRollbackWithoutToolLinkPreservesCommandDirectoryFile(t *testing.T) {
	home := toolHome(t, studioOn, "0.5.0", "")
	bin := filepath.Join(home, ".local", "bin")
	must(t, os.MkdirAll(filepath.Dir(bin), 0755))
	contents := []byte("not a directory, not Jhon data\n")
	must(t, os.WriteFile(bin, contents, 0644))
	code, stdout, stderr := captureAll(t, []string{"update", "--rollback"})
	t.Logf("exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	const want = "jhon: no release older than jhon 0.5.0 is kept; nothing was changed\n"
	if code != 1 || stdout != "" || stderr != want {
		t.Errorf("want exit=1 stdout empty stderr=%q", want)
	}
	got, err := os.ReadFile(bin)
	must(t, err)
	if sha256.Sum256(got) != sha256.Sum256(contents) {
		t.Error("external file bytes changed")
	}
}
