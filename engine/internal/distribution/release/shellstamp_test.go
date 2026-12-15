package release

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// T233 S4: the shell's version is the release's, stamped by stampShell with
// the binary's; restamp carries an artifact's pair over an existing release.

// entries is the names in dir, sorted.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	must(t, err)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

func TestStampShellRefusesAVersionFieldNpmDidNotWrite(t *testing.T) {
	for name, pkg := range map[string]string{
		"tab-indented":          "{\n\t\"name\": \"jhon-shell\",\n\t\"version\": \"0.0.0-dev\"\n}\n",
		"minified":              `{"name":"jhon-shell","version":"0.0.0-dev"}`,
		"two version fields":    "{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.0.0-dev\",\n  \"version\": \"0.1.0\"\n}\n",
		"no version field":      "{\n  \"name\": \"jhon-shell\"\n}\n",
		"a nested version only": "{\n  \"name\": \"jhon-shell\",\n  \"jhon\": {\n    \"version\": \"0.0.0-dev\"\n  }\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			release := t.TempDir()
			p := filepath.Join(release, shellPackage)
			must(t, os.MkdirAll(filepath.Dir(p), 0o755))
			must(t, os.WriteFile(p, []byte(pkg), 0o644))
			n := strings.Count(pkg, "\n  \"version\": ")
			err := stampShell(release, "0.3.0")
			want := fmt.Sprintf("cannot stamp the shell's version: %s holds %d top-level version fields, not 1", p, n)
			if err == nil || err.Error() != want {
				t.Fatalf("stampShell = %v; want %q", err, want)
			}
			got, rerr := os.ReadFile(p)
			must(t, rerr)
			if string(got) != pkg {
				t.Errorf("the refused package.json changed:\n%s", got)
			}
			if e := entries(t, filepath.Dir(p)); !slices.Equal(e, []string{"package.json"}) {
				t.Errorf("shell/ holds %q; want only package.json", e)
			}
		})
	}
}

func TestStampShellWithNoShellCreatesNothing(t *testing.T) {
	release := t.TempDir()
	if err := stampShell(release, "0.3.0"); err != nil {
		t.Fatalf("stampShell on a release with no shell = %v; want nil", err)
	}
	if e := entries(t, release); len(e) != 0 {
		t.Errorf("the release holds %q; want nothing", e)
	}
}

func TestStampShellChangesOnlyTheVersion(t *testing.T) {
	repo, err := os.ReadFile(filepath.Join("..", "..", "..", "..", shellPackage))
	must(t, err)
	field := func(v string) string { return `"version": "` + v + `"` }
	var pkg struct{ Version string }
	must(t, json.Unmarshal(repo, &pkg))
	if c := strings.Count(string(repo), field(pkg.Version)); c != 1 {
		t.Fatalf("the repository's shell/package.json holds %s %d times", field(pkg.Version), c)
	}
	release := t.TempDir()
	p := filepath.Join(release, shellPackage)
	must(t, os.MkdirAll(filepath.Dir(p), 0o755))
	must(t, os.WriteFile(p, repo, 0o644))
	// Stamped once, then again over the stamped file with another version.
	for _, ver := range []string{"0.3.0-rc.1", "0.0.0-dev+abc1234"} {
		must(t, stampShell(release, ver))
		got, err := os.ReadFile(p)
		must(t, err)
		if want := strings.Replace(string(repo), field(pkg.Version), field(ver), 1); string(got) != want {
			t.Errorf("stamped %s:\n%s\nwant:\n%s", ver, got, want)
		}
		var stamped struct{ Version string }
		if err := json.Unmarshal(got, &stamped); err != nil || stamped.Version != ver {
			t.Errorf("stamped %s: version %q, %v", ver, stamped.Version, err)
		}
		if e := entries(t, filepath.Dir(p)); !slices.Equal(e, []string{"package.json"}) {
			t.Errorf("shell/ holds %q; want only package.json", e)
		}
	}
}

// stampedRelease is a release under dir whose build/jhon reports ver and whose
// shell/package.json is pkg.
func stampedRelease(t *testing.T, dir, ver, pkg string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Join(dir, "build"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "shell"), 0o755))
	bin := fmt.Sprintf("#!/bin/sh\necho '{\"version\":\"%s\",\"commit\":\"%s\"}'\n", ver, strings.Repeat("a", 40))
	must(t, os.WriteFile(filepath.Join(dir, Binary), []byte(bin), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, shellPackage), []byte(pkg), 0o644))
}

func TestRestampThatCannotWriteTheBinaryChangesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	release, unpacked := t.TempDir(), t.TempDir()
	devPkg := "{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.0.0-dev+abc\"\n}\n"
	stampedRelease(t, release, "0.0.0-dev+abc", devPkg)
	stampedRelease(t, unpacked, "0.3.0", "{\n  \"name\": \"jhon-shell\",\n  \"version\": \"0.3.0\"\n}\n")
	binBefore, err := os.ReadFile(filepath.Join(release, Binary))
	must(t, err)
	build := filepath.Join(release, "build")
	must(t, os.Chmod(build, 0o555))
	t.Cleanup(func() { os.Chmod(build, 0o755) })

	err = restamp(unpacked, release, "0.3.0")
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("restamp = %v; want a permission denied error", err)
	}
	shell, err := os.ReadFile(filepath.Join(release, shellPackage))
	must(t, err)
	if string(shell) != devPkg {
		t.Errorf("the release's shell changed though its binary was not replaced:\n%s", shell)
	}
	bin, err := os.ReadFile(filepath.Join(release, Binary))
	must(t, err)
	if string(bin) != string(binBefore) {
		t.Errorf("the release's binary changed:\n%s", bin)
	}
	if _, ver := stamp(release); ver != "0.0.0-dev+abc" {
		t.Errorf("the release's binary reports %q; want 0.0.0-dev+abc", ver)
	}
	for dir, want := range map[string][]string{build: {"jhon"}, filepath.Join(release, "shell"): {"package.json"}} {
		if e := entries(t, dir); !slices.Equal(e, want) {
			t.Errorf("%s holds %q; want %q, no temporary file", dir, e, want)
		}
	}
}
