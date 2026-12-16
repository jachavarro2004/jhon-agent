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
	must(t, os.WriteFile(filepath.Join(shell, ShellPackage), []byte("{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.3.0\"\n}\n"), 0o644))
	for src, name := range map[string]string{core: ArtifactName("0.3.0", "amd64"), shell: ShellArtifactName("0.3.0")} {
		dst := filepath.Join(dir, name)
		must(t, tarball(src, dst, epoch))
		sum, err := sha256File(dst)
		must(t, err)
		must(t, os.WriteFile(dst+".sha256", []byte(sum+"  "+name+"\n"), 0o644))
	}
	return filepath.Join(dir, ArtifactName("0.3.0", "amd64"))
}

// shellOfAnotherOwner makes the shell artifact beside core another user's
// (owner, until the test ends), and returns the refusal InstallArtifact
// says of it on stderr.
func shellOfAnotherOwner(t *testing.T, core string) (refusal string) {
	t.Helper()
	was := owner
	t.Cleanup(func() { owner = was })
	owner = func(fi os.FileInfo) (uint32, bool) {
		uid, ok := was(fi)
		if strings.HasPrefix(fi.Name(), "jhon-shell-") {
			uid++
		}
		return uid, ok
	}
	shell := filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0"))
	return "jhon: " + shell + " does not belong to the owner of " + core + ": another user may have put it there; remove it to install the core alone, or install the pair from a folder of your own; nothing was changed\n"
}

func TestReleaseInstallRefusesAShellArtifactOfAnotherOwner(t *testing.T) {
	core := artifactPair(t)
	want := shellOfAnotherOwner(t, core)
	share := t.TempDir()
	var w, e bytes.Buffer

	code := InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core)
	if code != 1 {
		t.Fatalf("InstallArtifact = %d; want 1\nstdout:\n%s\nstderr:\n%s", code, w.String(), e.String())
	}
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
	if b, err := os.ReadFile(filepath.Join(release, ShellPackage)); err != nil || !strings.Contains(string(b), `"version": "0.3.0"`) {
		t.Errorf("the release's shell/package.json is %q (%v); want the shell artifact's", b, err)
	}
}

// T233 S33: the shell artifact is opened once, a link not followed: a
// link is refused, even to a file of the core's owner, and nothing is
// unpacked.
func TestReleaseInstallRefusesAShellArtifactThatIsALink(t *testing.T) {
	core := artifactPair(t)
	shell := filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0"))
	must(t, os.Rename(shell, filepath.Join(filepath.Dir(core), "real.tar.gz")))
	must(t, os.Symlink("real.tar.gz", shell))
	share := t.TempDir()
	var w, e bytes.Buffer

	code := InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core)
	if code != 1 {
		t.Fatalf("InstallArtifact = %d; want 1\nstdout:\n%s\nstderr:\n%s", code, w.String(), e.String())
	}
	want := "jhon: " + shell + " is a link: put the file itself beside the core artifact; nothing was changed\n"
	if e.String() != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", e.String(), want)
	}
	if es := entries(t, filepath.Join(share, "releases")); len(es) != 0 {
		t.Errorf("releases/ holds %q; want nothing placed or unpacked", es)
	}
	if _, err := os.Lstat(filepath.Join(share, "current")); !os.IsNotExist(err) {
		t.Errorf("current: %v; want no link", err)
	}
}

// T233 S33: the bytes whose checksum is checked are the bytes unpacked: a
// file put in the shell artifact's place once it is open (here when its
// owner is read) is neither checked nor unpacked; the open one is.
func TestReleaseInstallUnpacksTheShellArtifactItOpened(t *testing.T) {
	core := artifactPair(t)
	shell := filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0"))
	other := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(other, "shell"), 0o755))
	must(t, os.WriteFile(filepath.Join(other, ShellPackage), []byte("{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.3.0\"\n}\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(other, "shell", "swapped.ts"), []byte("swapped\n"), 0o644))
	swapped := filepath.Join(t.TempDir(), "swapped.tar.gz")
	must(t, tarball(other, swapped, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)))
	was := owner
	t.Cleanup(func() { owner = was })
	owner = func(fi os.FileInfo) (uint32, bool) {
		if fi.Name() == filepath.Base(shell) && swapped != "" {
			must(t, os.Rename(swapped, shell))
			swapped = ""
		}
		return was(fi)
	}
	share := t.TempDir()
	var w, e bytes.Buffer

	code := InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core)
	if code != 0 {
		t.Fatalf("InstallArtifact = %d; want 0\nstdout:\n%s\nstderr:\n%s", code, w.String(), e.String())
	}
	if swapped != "" {
		t.Fatal("the shell artifact's owner was never read")
	}
	release := filepath.Join(share, "releases", strings.Repeat("a", 40))
	if es := entries(t, filepath.Join(release, "shell")); !slices.Equal(es, []string{"package.json"}) {
		t.Errorf("the release's shell/ holds %q; want the opened artifact's [package.json]", es)
	}
}

// Another user's shell artifact is refused before its checksum is checked
// or it is unpacked, and what was active stays active.
func TestReleaseInstallJudgesTheOwnerBeforeTheChecksum(t *testing.T) {
	core := artifactPair(t)
	shell := filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0"))
	must(t, os.WriteFile(shell+".sha256", []byte(strings.Repeat("0", 64)+"  "+filepath.Base(shell)+"\n"), 0o644))
	want := shellOfAnotherOwner(t, core)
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

// T233 S40: the .sha256 beside the core or the shell artifact is read by
// Jhon's bounded reader, a link not followed: a link (even to a file
// holding the right checksum), a directory, a file over the limit (even one
// whose first line is right) and one that cannot be opened are refused with
// the reader's words, and nothing is installed.
func TestReleaseInstallRefusesAChecksumTheReaderRefuses(t *testing.T) {
	const only = ", which Jhon does not read: only a regular file of at most 4 KiB"
	for _, c := range []struct {
		name  string
		root  bool // whether root sees the refusal too
		plant func(t *testing.T, sum string)
		want  func(sum string) string
	}{
		{"a link", true, func(t *testing.T, sum string) {
			must(t, os.Rename(sum, filepath.Join(filepath.Dir(sum), "real.sha256")))
			must(t, os.Symlink("real.sha256", sum))
		}, func(sum string) string {
			return sum + " is a symbolic link" + only + "; fix: put the file itself at " + sum + " in place of the link (it points to real.sha256)"
		}},
		{"a directory", true, func(t *testing.T, sum string) {
			must(t, os.Remove(sum))
			must(t, os.Mkdir(sum, 0o755))
		}, func(sum string) string { return sum + " is a directory" + only }},
		{"over the limit", true, func(t *testing.T, sum string) {
			b, err := os.ReadFile(sum)
			must(t, err)
			must(t, os.WriteFile(sum, append(b, strings.Repeat("#", 4<<10)...), 0o644))
		}, func(sum string) string { return sum + " is a file of more than 4 KiB" + only }},
		{"of mode 0000", false, func(t *testing.T, sum string) {
			must(t, os.Chmod(sum, 0))
		}, func(sum string) string { return sum + " is a file that cannot be opened (permission denied)" + only }},
	} {
		for name, artifact := range map[string]func(core string) string{
			"the core's":  func(core string) string { return core },
			"the shell's": func(core string) string { return filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0")) },
		} {
			t.Run(name+" "+c.name, func(t *testing.T) {
				if !c.root && os.Geteuid() == 0 {
					t.Skip("root opens a file of mode 0000")
				}
				core := artifactPair(t)
				sum := artifact(core) + ".sha256"
				c.plant(t, sum)
				share := t.TempDir()
				var w, e bytes.Buffer

				code := InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core)
				want := "jhon: " + c.want(sum) + "; nothing was changed\n"
				if code != 1 || e.String() != want {
					t.Errorf("InstallArtifact = %d, stderr:\n%s\nwant 1 and:\n%s", code, e.String(), want)
				}
				noRelease(t, share)
			})
		}
	}
}

// T233 S41: a shell artifact the core's owner cannot open is judged by its
// owner: another user's gets the owner refusal, the core's owner's
// "cannot read".
func TestReleaseInstallJudgesTheOwnerOfAShellArtifactItCannotOpen(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a file of mode 0000")
	}
	for name, another := range map[string]bool{"another user's": true, "the core's owner's": false} {
		t.Run(name, func(t *testing.T) {
			core := artifactPair(t)
			shell := filepath.Join(filepath.Dir(core), ShellArtifactName("0.3.0"))
			must(t, os.Chmod(shell, 0))
			want := "jhon: cannot read " + shell + ": open " + shell + ": permission denied; nothing was changed\n"
			if another {
				want = shellOfAnotherOwner(t, core)
			}
			share := t.TempDir()
			var w, e bytes.Buffer

			code := InstallArtifact(Roots{Share: share, Source: t.TempDir()}, &Out{W: &w, E: &e}, core)
			if code != 1 || e.String() != want {
				t.Errorf("InstallArtifact = %d, stderr:\n%s\nwant 1 and:\n%s", code, e.String(), want)
			}
			noRelease(t, share)
		})
	}
}
