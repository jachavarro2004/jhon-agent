package execution

import (
	"os"
	"path/filepath"
	"testing"
)

// T299 verifier B4: the folder of the pytest-testmon records is under the
// cache, which a sandboxed command can write (the sandbox's writable areas
// include ~/.cache). A run file a command planted there as a symbolic link,
// with a link beside it as its write-ahead log, is never adopted: the
// record never becomes a link to a file elsewhere, and jhon changes the mode
// of no file the links lead to (publish's chmod follows links).
func TestAPlantedLinkIsNeverAdopted(t *testing.T) {
	dir := tempDir(t)
	outside := tempDir(t)
	data := filepath.Join(dir, "0123456789abcdef.db")
	victim := filepath.Join(outside, "victim.db")
	testmonFake(t, victim, 3, 5)
	secret := filepath.Join(outside, "id_secret")
	write(t, secret, "secret\n")
	if err := os.Chmod(secret, 0o600); err != nil {
		t.Fatal(err)
	}
	planted := data + ".2-11.building"
	if err := os.Symlink(victim, planted); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, planted+"-wal"); err != nil {
		t.Fatal(err)
	}
	unheld(t, planted)
	if c, ok := Adopt(data); ok {
		t.Errorf("a planted link was adopted: %+v", c)
	}
	if st, err := os.Lstat(data); err == nil && st.Mode()&os.ModeSymlink != 0 {
		t.Error("the record is now a link to a file outside the records' folder")
	}
	st, err := os.Stat(secret)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("the file a planted link led to is now %o, was 600", st.Mode().Perm())
	}
}
