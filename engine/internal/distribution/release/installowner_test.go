package release

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// T233 S16: release install takes the shell artifact beside the core only
// when it belongs to the core artifact's owner.

// artifactPair writes into a new folder the core artifact of 0.3.0 (a
// build/jhon that reports it, stampedRelease's) and the shell artifact of
// 0.3.0, each with its .sha256, and returns the core's path.
func artifactPair(t *testing.T) string {
	t.Helper()
	dir, epoch := t.TempDir(), time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	core, shell := t.TempDir(), t.TempDir()
	stampedRelease(t, core, "0.3.0", "")
	must(t, os.RemoveAll(filepath.Join(core, "shell")))
	must(t, os.MkdirAll(filepath.Join(shell, "shell"), 0o755))
	must(t, os.WriteFile(filepath.Join(shell, shellPackage), []byte("{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.3.0\"\n}\n"), 0o644))
	for src, name := range map[string]string{core: ArtifactName("0.3.0", "amd64"), shell: ShellArtifactName("0.3.0")} {
		dst := filepath.Join(dir, name)
		must(t, tarball(src, dst, epoch))
		sum, err := sha256File(dst)
		must(t, err)
		must(t, os.WriteFile(dst+".sha256", []byte(sum+"  "+name+"\n"), 0o644))
	}
	return filepath.Join(dir, ArtifactName("0.3.0", "amd64"))
}

func TestReleaseInstallRefusesAShellArtifactOfAnotherOwner(t *testing.T) {
	core := artifactPair(t)
	shell := filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0"))
	was := owner
	t.Cleanup(func() { owner = was })
	owner = func(fi os.FileInfo) (uint32, bool) {
		uid, ok := was(fi)
		if strings.HasPrefix(fi.Name(), "jhon-shell-") {
			uid++
		}
		return uid, ok
	}
	share := t.TempDir()
	var w, e bytes.Buffer

	code := InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core)
	if code != 1 {
		t.Fatalf("InstallArtifact = %d; want 1\nstdout:\n%s\nstderr:\n%s", code, w.String(), e.String())
	}
	want := "jhon: " + shell + " does not belong to the owner of " + core + ": another user may have put it there; remove it to install the core alone, or install the pair from a folder of your own; nothing was changed\n"
	if e.String() != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", e.String(), want)
	}
	if w.Len() != 0 {
		t.Errorf("stdout:\n%s\nwant nothing", w.String())
	}
	if es := entries(t, filepath.Join(share, "releases")); len(es) != 0 {
		t.Errorf("releases/ holds %q; want nothing placed or unpacked", es)
	}
	if _, err := os.Lstat(filepath.Join(share, "current")); !os.IsNotExist(err) {
		t.Errorf("current: %v; want no link", err)
	}
}

// The same pair, its owner the core's: the owner check refuses nothing and
// the pair is installed and activated.
func TestReleaseInstallTakesAShellArtifactOfTheCoresOwner(t *testing.T) {
	core := artifactPair(t)
	share := t.TempDir()
	var w, e bytes.Buffer

	code := InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core)
	if code != 0 {
		t.Fatalf("InstallArtifact = %d; want 0\nstdout:\n%s\nstderr:\n%s", code, w.String(), e.String())
	}
	if strings.Contains(e.String(), "does not belong to the owner of") {
		t.Errorf("the shell artifact was refused as another user's:\n%s", e.String())
	}
	release := filepath.Join(share, "releases", strings.Repeat("a", 40))
	if got, err := os.Readlink(filepath.Join(share, "current")); err != nil || got != release {
		t.Errorf("current -> %q (%v); want %s", got, err, release)
	}
	if b, err := os.ReadFile(filepath.Join(release, shellPackage)); err != nil || !strings.Contains(string(b), `"version": "0.3.0"`) {
		t.Errorf("the release's shell/package.json is %q (%v); want the shell artifact's", b, err)
	}
}

// The shell artifact's own entry is judged: a link, not what it points at.
func TestSameOwnerJudgesTheLinkItself(t *testing.T) {
	dir := t.TempDir()
	core, link := filepath.Join(dir, ArtifactName("0.3.0", "amd64")), filepath.Join(dir, ShellArtifactName("0.3.0"))
	must(t, os.WriteFile(core, []byte("core"), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "target"), []byte("shell"), 0o644))
	must(t, os.Symlink("target", link))
	if !sameOwner(core, link) {
		t.Fatalf("sameOwner(core, a link of the core's owner) = false; want true")
	}
	was := owner
	t.Cleanup(func() { owner = was })
	owner = func(fi os.FileInfo) (uint32, bool) {
		uid, ok := was(fi)
		if fi.Mode()&os.ModeSymlink != 0 {
			uid++
		}
		return uid, ok
	}
	if sameOwner(core, link) {
		t.Errorf("sameOwner(core, a link of another user) = true; want false: the link itself is judged")
	}
}

// Another user's shell artifact is refused before its checksum is checked
// or it is unpacked, and what was active stays active.
func TestReleaseInstallJudgesTheOwnerBeforeTheChecksum(t *testing.T) {
	core := artifactPair(t)
	shell := filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0"))
	must(t, os.WriteFile(shell+".sha256", []byte(strings.Repeat("0", 64)+"  "+filepath.Base(shell)+"\n"), 0o644))
	was := owner
	t.Cleanup(func() { owner = was })
	owner = func(fi os.FileInfo) (uint32, bool) {
		uid, ok := was(fi)
		if strings.HasPrefix(fi.Name(), "jhon-shell-") {
			uid++
		}
		return uid, ok
	}
	share := t.TempDir()
	prev := filepath.Join(share, "releases", "prev")
	must(t, os.MkdirAll(prev, 0o755))
	current := filepath.Join(share, "current")
	must(t, os.Symlink(prev, current))
	var w, e bytes.Buffer

	code := InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core)
	if code != 1 {
		t.Fatalf("InstallArtifact = %d; want 1\nstdout:\n%s\nstderr:\n%s", code, w.String(), e.String())
	}
	want := "jhon: " + shell + " does not belong to the owner of " + core + ": another user may have put it there; remove it to install the core alone, or install the pair from a folder of your own; nothing was changed\n"
	if e.String() != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", e.String(), want)
	}
	if got, err := os.Readlink(current); err != nil || got != prev {
		t.Errorf("current -> %q (%v); want %s", got, err, prev)
	}
	if es := entries(t, filepath.Join(share, "releases")); !slices.Equal(es, []string{"prev"}) {
		t.Errorf("releases/ holds %q; want only prev", es)
	}
}
