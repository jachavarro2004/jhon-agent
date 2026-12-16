package release

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// installBesideFIFO makes fifo, a file beside core (the shell artifact, or
// a .sha256), a FIFO and runs InstallArtifact into a new share folder; one
// that waits on the FIFO fails the test, after a writer's open unblocks
// it, so the test never hangs. It returns the exit code, stderr and the
// share folder.
func installBesideFIFO(t *testing.T, core, fifo string) (code int, stderr, share string) {
	t.Helper()
	must(t, os.Remove(fifo))
	must(t, syscall.Mkfifo(fifo, 0o644))
	share = t.TempDir()
	var w, e bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core) }()
	select {
	case code = <-done:
	case <-time.After(10 * time.Second):
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		<-done
		t.Fatal("InstallArtifact waited on the FIFO; want it refused at once")
	}
	return code, e.String(), share
}

// T233 S16, S33: a shell artifact that is not a regular file (a FIFO another
// user planted) is refused at once with the owner refusal, never waited on.
func TestReleaseInstallRefusesAFIFOOfAnotherOwnerAtOnce(t *testing.T) {
	core := artifactPair(t)
	want := shellOfAnotherOwner(t, core)
	code, stderr, share := installBesideFIFO(t, core, filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0")))
	if code != 1 || stderr != want {
		t.Errorf("InstallArtifact = %d, stderr:\n%s\nwant 1 and:\n%s", code, stderr, want)
	}
	if es := entries(t, filepath.Join(share, "releases")); len(es) != 0 {
		t.Errorf("releases/ holds %q; want nothing", es)
	}
}

// T233 S33: a shell artifact of the core's owner that is not a regular file
// (a FIFO) is refused at once, naming it, never waited on.
func TestReleaseInstallRefusesAFIFOOfTheCoresOwnerAtOnce(t *testing.T) {
	core := artifactPair(t)
	shell := filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0"))
	code, stderr, share := installBesideFIFO(t, core, shell)
	want := "jhon: " + shell + " is not a regular file: put the file itself beside the core artifact; nothing was changed\n"
	if code != 1 || stderr != want {
		t.Errorf("InstallArtifact = %d, stderr:\n%s\nwant 1 and:\n%s", code, stderr, want)
	}
	if es := entries(t, filepath.Join(share, "releases")); len(es) != 0 {
		t.Errorf("releases/ holds %q; want nothing", es)
	}
}

// T233 S40: the .sha256 beside the core or the shell artifact that is a
// FIFO is refused at once, naming it, never waited on, and nothing is
// installed.
func TestReleaseInstallRefusesAChecksumThatIsAFIFOAtOnce(t *testing.T) {
	for name, artifact := range map[string]func(core string) string{
		"the core's":  func(core string) string { return core },
		"the shell's": func(core string) string { return filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0")) },
	} {
		t.Run(name, func(t *testing.T) {
			core := artifactPair(t)
			sum := artifact(core) + ".sha256"
			code, stderr, share := installBesideFIFO(t, core, sum)
			want := "jhon: " + sum + " is a FIFO, which Jhon does not read: only a regular file of at most 4 KiB; nothing was changed\n"
			if code != 1 || stderr != want {
				t.Errorf("InstallArtifact = %d, stderr:\n%s\nwant 1 and:\n%s", code, stderr, want)
			}
			noRelease(t, share)
		})
	}
}

// noRelease fails the test unless share's releases/ is absent or empty.
func noRelease(t *testing.T, share string) {
	t.Helper()
	if es, err := os.ReadDir(filepath.Join(share, "releases")); !os.IsNotExist(err) && (err != nil || len(es) != 0) {
		t.Errorf("releases/ holds %v (%v); want nothing", es, err)
	}
}
