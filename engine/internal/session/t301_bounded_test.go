//go:build unix

package session

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// T301: the guards' stale-session note reads the install record, its
// legacy copy in the cache (which a sandboxed command may write), and the
// session's transcript: a FIFO at any of them is not read and holds
// nothing.
func TestTheInstallRecordAndTranscriptNeverWaitOnAFIFO(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("JHON_IN_SANDBOX", "")
	legacy := filepath.Join(home, LegacyInstallRecord)
	transcript := filepath.Join(home, "t.jsonl")
	for _, p := range []string{legacy, transcript} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	var ok bool
	var start string
	go func() {
		defer close(done)
		_, ok = ReadInstall(home)
		start = TranscriptStart(transcript)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not return in 5s")
	}
	if ok || start != "" {
		t.Errorf("ReadInstall ok %v, TranscriptStart %q; want neither read", ok, start)
	}
}
