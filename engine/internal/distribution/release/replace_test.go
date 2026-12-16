package release

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// T233 S15: over an existing release the shell and the binary are replaced
// as one step; when a replacement fails, what was already replaced is put
// back, and a put-back that fails is said in the error.

var errInjected = errors.New("injected rename failure")

// failRename makes rename fail with errInjected when fail says so of its
// arguments, until the test ends.
func failRename(t *testing.T, fail func(from, to string) bool) {
	t.Helper()
	was := rename
	t.Cleanup(func() { rename = was })
	rename = func(from, to string) error {
		if fail(from, to) {
			return errInjected
		}
		return was(from, to)
	}
}

// replacing is whether a rename replaces target with a staged entry (not a
// put-back of what it held).
func replacing(target string) func(from, to string) bool {
	return func(from, to string) bool { return to == target && !strings.HasSuffix(from, ".old") }
}

// tree is every file under dir with its bytes, by relative path.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[rel] = string(b)
		return err
	}))
	return out
}

const devLock = "{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.0.0-dev+abc\",\n  \"lockfileVersion\": 3,\n  \"packages\": {\n    \"\": {\n      \"name\": \"jhon-shell\",\n      \"version\": \"0.0.0-dev+abc\"\n    }\n  }\n}\n"

const devPkg = "{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.0.0-dev+abc\"\n}\n"

func TestRestampWithAShellArtifactPutsTheShellBackWhenTheBinaryCannotBeReplaced(t *testing.T) {
	releases := t.TempDir()
	release, unpacked := filepath.Join(releases, "rel"), filepath.Join(releases, ".unpacking-1")
	stampedRelease(t, release, "0.0.0-dev+abc", devPkg)
	must(t, os.WriteFile(filepath.Join(release, "shell", "old.ts"), []byte("old\n"), 0o644))
	stampedRelease(t, unpacked, "0.3.0", "")
	artifact := filepath.Join(releases, ".unpacking-shell-1", "shell")
	must(t, os.MkdirAll(artifact, 0o755))
	must(t, os.WriteFile(filepath.Join(artifact, "package.json"), []byte("{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.3.0\"\n}\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(artifact, "new.ts"), []byte("new\n"), 0o644))
	shellBefore, binBefore := tree(t, filepath.Join(release, "shell")), tree(t, filepath.Join(release, "build"))
	failRename(t, replacing(filepath.Join(release, Binary)))

	if err := restamp(unpacked, release, "0.3.0", artifact); err != errInjected {
		t.Fatalf("restamp = %v; want %v and nothing more", err, errInjected)
	}
	if got := tree(t, filepath.Join(release, "shell")); fmt.Sprint(got) != fmt.Sprint(shellBefore) {
		t.Errorf("the release's shell/ is %q; want it as it was, %q", got, shellBefore)
	}
	if got := tree(t, filepath.Join(release, "build")); fmt.Sprint(got) != fmt.Sprint(binBefore) {
		t.Errorf("the release's build/ is %q; want it as it was, %q", got, binBefore)
	}
	if _, ver := stamp(release); ver != "0.0.0-dev+abc" {
		t.Errorf("the release's binary reports %q; want 0.0.0-dev+abc", ver)
	}
	for dir, want := range map[string][]string{release: {"build", "shell"}, filepath.Join(release, "build"): {"jhon"}, filepath.Join(release, "shell"): {"old.ts", "package.json"}} {
		if e := entries(t, dir); !slices.Equal(e, want) {
			t.Errorf("%s holds %q; want %q, no temporary or .old entry", dir, e, want)
		}
	}
}

func TestRestampWithStampedFilesPutsThemBackWhenTheBinaryCannotBeReplaced(t *testing.T) {
	release, unpacked := t.TempDir(), t.TempDir()
	stampedRelease(t, release, "0.0.0-dev+abc", devPkg)
	must(t, os.WriteFile(filepath.Join(release, shellLock), []byte(devLock), 0o644))
	stampedRelease(t, unpacked, "0.3.0", "")
	binBefore, err := os.ReadFile(filepath.Join(release, Binary))
	must(t, err)
	failRename(t, replacing(filepath.Join(release, Binary)))

	if err := restamp(unpacked, release, "0.3.0", ""); err != errInjected {
		t.Fatalf("restamp = %v; want %v and nothing more", err, errInjected)
	}
	for file, was := range map[string]string{ShellPackage: devPkg, shellLock: devLock, Binary: string(binBefore)} {
		got, err := os.ReadFile(filepath.Join(release, file))
		must(t, err)
		if string(got) != was {
			t.Errorf("%s changed:\n%s", file, got)
		}
	}
	if _, ver := stamp(release); ver != "0.0.0-dev+abc" {
		t.Errorf("the release's binary reports %q; want 0.0.0-dev+abc", ver)
	}
	for dir, want := range map[string][]string{filepath.Join(release, "build"): {"jhon"}, filepath.Join(release, "shell"): {"package-lock.json", "package.json"}} {
		if e := entries(t, dir); !slices.Equal(e, want) {
			t.Errorf("%s holds %q; want %q, no temporary or .old entry", dir, e, want)
		}
	}
}

func TestStampShellPutsThePackageBackWhenTheLockfileCannotBeReplaced(t *testing.T) {
	release := shellFiles(t, devPkg, devLock)
	failRename(t, replacing(filepath.Join(release, shellLock)))

	if err := stampShell(release, "0.3.0"); err != errInjected {
		t.Fatalf("stampShell = %v; want %v and nothing more", err, errInjected)
	}
	for file, was := range map[string]string{ShellPackage: devPkg, shellLock: devLock} {
		got, err := os.ReadFile(filepath.Join(release, file))
		must(t, err)
		if string(got) != was {
			t.Errorf("%s changed:\n%s", file, got)
		}
	}
	if e := entries(t, filepath.Join(release, "shell")); !slices.Equal(e, []string{"package-lock.json", "package.json"}) {
		t.Errorf("shell/ holds %q; want no temporary or .old entry", e)
	}
}

func TestAPutBackThatFailsIsSaidWithWhereTheOldOneLies(t *testing.T) {
	release := shellFiles(t, devPkg, devLock)
	pkg := filepath.Join(release, ShellPackage)
	old := fmt.Sprintf("%s.%d.old", pkg, os.Getpid())
	lockReplaced := replacing(filepath.Join(release, shellLock))
	failRename(t, func(from, to string) bool { return lockReplaced(from, to) || (from == old && to == pkg) })

	err := stampShell(release, "0.3.0")
	want := fmt.Sprintf("%v; cannot put back %s, what it held lies at %s: %v", errInjected, pkg, old, errInjected)
	if err == nil || err.Error() != want {
		t.Fatalf("stampShell = %v; want %q", err, want)
	}
	if !errors.Is(err, errInjected) {
		t.Errorf("the error %v does not wrap the failed replacement", err)
	}
	// Where the error says the old one lies, it lies.
	if b, err := os.ReadFile(old); err != nil || string(b) != devPkg {
		t.Errorf("%s holds %q (%v); want the package.json it replaced", old, b, err)
	}
	if b, err := os.ReadFile(filepath.Join(release, shellLock)); err != nil || string(b) != devLock {
		t.Errorf("the lockfile changed: %q (%v)", b, err)
	}
}

// abc is a folder holding the targets a (a regular file, mode 0755, "a-old")
// and b (a folder holding f, "b-old"), with c holding nothing, and the
// staged entry of each (a's and c's written by stageBytes, b's a folder in
// the same folder), by name.
func abc(t *testing.T) (dir string, staged map[string][2]string) {
	t.Helper()
	dir = t.TempDir()
	a, b, c := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")
	must(t, os.WriteFile(a, []byte("a-old"), 0o755))
	must(t, os.Chmod(a, 0o755))
	must(t, os.MkdirAll(b, 0o755))
	must(t, os.WriteFile(filepath.Join(b, "f"), []byte("b-old"), 0o644))
	sa, err := stageBytes([]byte("a-new"), a, 0o644)
	must(t, err)
	sb := filepath.Join(dir, "b-staged")
	must(t, os.MkdirAll(sb, 0o755))
	must(t, os.WriteFile(filepath.Join(sb, "f"), []byte("b-new"), 0o644))
	sc, err := stageBytes([]byte("c-new"), c, 0o644)
	must(t, err)
	return dir, map[string][2]string{"a": {sa, a}, "b": {sb, b}, "c": {sc, c}}
}

// wantABCAsBefore fails unless dir holds a and b as abc wrote them, and
// nothing else.
func wantABCAsBefore(t *testing.T, dir string) {
	t.Helper()
	a := filepath.Join(dir, "a")
	if b, err := os.ReadFile(a); err != nil || string(b) != "a-old" {
		t.Errorf("a holds %q (%v); want a-old", b, err)
	}
	if fi, err := os.Lstat(a); err != nil || fi.Mode() != 0o755 {
		t.Errorf("a: %v (%v); want a regular file of mode 0755", fi.Mode(), err)
	}
	if got := tree(t, filepath.Join(dir, "b")); fmt.Sprint(got) != fmt.Sprint(map[string]string{"f": "b-old"}) {
		t.Errorf("b holds %q; want only f, b-old", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "c")); !os.IsNotExist(err) {
		t.Errorf("c: %v; want it absent, as it was", err)
	}
	if e := entries(t, dir); !slices.Equal(e, []string{"a", "b"}) {
		t.Errorf("the folder holds %q; want [a b], no .old, .tmp or staged entry", e)
	}
}

// failAt makes rename fail the replacement of target, and fails the test
// when a regular file, a, is renamed away or is ever absent: it is replaced
// by one rename over it.
func failAt(t *testing.T, dir, target string) {
	t.Helper()
	a := filepath.Join(dir, "a")
	failRename(t, func(from, to string) bool {
		if from == a {
			t.Errorf("rename(%s, %s) moves the regular file a away", from, to)
		}
		if _, err := os.Lstat(a); err != nil {
			t.Errorf("a is absent at rename(%s, %s): %v", from, to, err)
		}
		return replacing(target)(from, to)
	})
}

func TestReplaceAllPutsEveryTargetBackWhicheverReplacementFails(t *testing.T) {
	for pos, name := range []string{"a", "b", "c"} {
		t.Run(fmt.Sprintf("failing at %d, %s", pos, name), func(t *testing.T) {
			dir, staged := abc(t)
			failAt(t, dir, staged[name][1])
			if err := replaceAll([][2]string{staged["a"], staged["b"], staged["c"]}); err != errInjected {
				t.Fatalf("replaceAll = %v; want %v and nothing more", err, errInjected)
			}
			wantABCAsBefore(t, dir)
		})
	}
}

func TestReplaceAllRemovesATargetThatHeldNothingWhenALaterOneFails(t *testing.T) {
	dir, staged := abc(t)
	failAt(t, dir, staged["b"][1])
	if err := replaceAll([][2]string{staged["c"], staged["a"], staged["b"]}); err != errInjected {
		t.Fatalf("replaceAll = %v; want %v and nothing more", err, errInjected)
	}
	wantABCAsBefore(t, dir)
}

// T233 S34: a regular file whose replacement failed was never replaced: its
// kept copy is removed, not renamed over it, so no put-back of it can fail
// or be reported.
func TestReplaceAllDropsTheCopyOfAFileItNeverReplaced(t *testing.T) {
	dir, staged := abc(t)
	a := staged["a"][1]
	failRename(t, func(from, to string) bool { return to == a })
	if err := replaceAll([][2]string{staged["a"], staged["b"], staged["c"]}); err != errInjected {
		t.Fatalf("replaceAll = %v; want %v and nothing more", err, errInjected)
	}
	wantABCAsBefore(t, dir)
}
