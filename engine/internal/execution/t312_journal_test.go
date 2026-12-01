//go:build unix

package execution

import (
	"os"
	"syscall"
	"testing"
)

// T312 (verifier): sqlite opens a rollback-mode record's `-journal` by name
// when it looks for a hot journal; the record's header is the sandbox's to
// choose. A FIFO there must be no record, at once, as one at `-wal` is.
func TestT312AFIFOAtTheRecordsJournalIsNoRecord(t *testing.T) {
	cache := tempDir(t)
	t.Setenv("XDG_CACHE_HOME", cache)
	data, missing := TestmonPath("", "lib"), TestmonPath("", "missing")
	for _, r := range recordReaders {
		os.RemoveAll(testmonDir())
		testmonFake(t, data, 3, 2) // rollback mode: no -wal
		if err := syscall.Mkfifo(data+"-journal", 0o600); err != nil {
			t.Fatal(err)
		}
		want := r.read(missing)
		got, ok := within(t, func() string { return r.read(data) }, openFIFO(data+"-journal"))
		switch {
		case !ok:
			t.Errorf("%s: waited past 15 s on a FIFO at -journal", r.name)
		case got != want:
			t.Errorf("%s: %s, where a missing record gives %s", r.name, got, want)
		}
	}
}
