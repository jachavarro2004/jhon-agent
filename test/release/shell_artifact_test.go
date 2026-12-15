// The two release artifacts (T233 S10-S13, odd/tasks/t233-release-artifacts.md):
// `jhon release pack` writes the core, jhon-<v>-linux-<arch>.tar.gz (what it
// packed before, without shell/), and the shell, jhon-shell-<v>.tar.gz, each
// with its .sha256 and its SBOM. The shell tarball's root is the one folder
// shell/ (entries shell/, shell/package.json, ...), as git archives it, its
// package.json and package-lock.json stamped with the version.
// `jhon release install <core>` installs the pair when the shell artifact of
// the same version lies beside the core: it unpacks it as the release's
// shell/, and refuses a shell whose checksum or stamped version does not
// match, leaving what was active active.
package release

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func shellArtifactName(version string) string { return "jhon-shell-" + version + ".tar.gz" }

func shellSBOMName(version string) string { return "jhon-shell-" + version + ".spdx.json" }

// entriesOf is every entry tar lists in the tarball, as written.
func entriesOf(t *testing.T, tarball string) []string {
	t.Helper()
	out := strings.Split(strings.TrimSpace(sh(t, filepath.Dir(tarball), "tar", "-tzf", tarball)), "\n")
	slices.Sort(out)
	return out
}

// sameTree fails unless a and b hold the same paths and every file the same bytes.
func sameTree(t *testing.T, a, b string) {
	t.Helper()
	paths := tree(t, a)
	equal(t, tree(t, b), paths)
	for _, p := range paths {
		if fi, err := os.Lstat(filepath.Join(a, p)); err == nil && fi.Mode().IsRegular() {
			equal(t, support.Read(t, filepath.Join(b, p)), support.Read(t, filepath.Join(a, p)), p)
		}
	}
}

// lockVersions is the top-level version and packages[""].version of the
// shell/package-lock.json under root.
func lockVersions(t *testing.T, root string) []string {
	t.Helper()
	var lock struct {
		Version  string
		Packages map[string]struct{ Version string }
	}
	if err := json.Unmarshal([]byte(support.Read(t, filepath.Join(root, "shell", "package-lock.json"))), &lock); err != nil {
		t.Fatal(err)
	}
	return []string{lock.Version, lock.Packages[""].Version}
}

// beside is a new folder holding the named files of from (each under its
// own name) and the given contents.
func beside(t *testing.T, from string, copied []string, written map[string]string) string {
	t.Helper()
	dir := temp(t)
	files := map[string]string{}
	for _, n := range copied {
		files[n] = support.Read(t, filepath.Join(from, n))
	}
	for n, c := range written {
		files[n] = c
	}
	support.Write(t, dir, files)
	return dir
}

func TestReleaseTwoArtifacts(t *testing.T) {
	parallel(t)
	src := scratchSource(t)
	// A home whose active release is the first commit's, synced: what a
	// refused install of the second must leave active.
	active := scratchHome(t)
	wantCode(t, syncOf(t, active, src), 0)
	activeLink, _ := os.Readlink(filepath.Join(share(active.home), "current"))

	// The second commit: a lockfile with a package that is not dev-only,
	// which the shell's SBOM names and the core's does not.
	lock := filepath.Join(src, "shell", "package-lock.json")
	packages := "  \"packages\": {\n"
	text := support.Read(t, lock)
	if strings.Count(text, packages) != 1 {
		t.Fatalf("shell/package-lock.json holds %q %d times", packages, strings.Count(text, packages))
	}
	fixture := "    \"node_modules/jhon-sbom-fixture\": {\n      \"version\": \"1.2.3\",\n      \"license\": \"MIT\"\n    },\n"
	support.Write(t, filepath.Dir(lock), map[string]string{"package-lock.json": strings.Replace(text, packages, packages+fixture, 1)})
	support.Git(t, src, "commit", "-q", "--no-verify", "-am", "a shell dependency")
	second := head(t, src)

	packer := scratchHome(t)
	out := temp(t)
	packed := run(t, packer, cliOf(src), []string{"release", "pack", "--version", "0.3.0", "--out", out})
	wantCode(t, packed, 0)
	core := artifactName("0.3.0")
	shell := shellArtifactName("0.3.0")
	sumOf := func(name string) string {
		s, _, _ := strings.Cut(support.Read(t, filepath.Join(out, name+".sha256")), " ")
		return s
	}
	// The shell tarball unpacked, for what an install must leave as shell/;
	// the cases that read it fail when pack wrote none.
	shellTree := temp(t)
	unpack := exec.Command("tar", "-xzf", filepath.Join(out, shell))
	unpack.Dir = shellTree
	_ = unpack.Run()

	t.Run("pack writes the core's tarball, .sha256 and SBOM and the shell's, six files, and each .sha256 matches its tarball", func(t *testing.T) {
		six := []string{sbomName("0.3.0"), core, core + ".sha256", shellSBOMName("0.3.0"), shell, shell + ".sha256"}
		equal(t, names(t, out), six)
		for _, n := range six {
			match(t, packed.Stdout, `(?m)^  ok    `+regexp.QuoteMeta(filepath.Join(out, n))+`$`)
		}
		for _, n := range []string{core, shell} {
			match(t, sh(t, out, "sha256sum", "-c", n+".sha256"), `(?m)^`+regexp.QuoteMeta(n)+`: OK$`)
		}
	})

	t.Run("the core tarball holds what it held but shell/: the archived HEAD and build/jhon", func(t *testing.T) {
		archived := strings.Split(strings.TrimSpace(sh(t, src, "sh", "-c", "git archive --format=tar HEAD | tar -t")), "\n")
		want := []string{"build/", "build/jhon"}
		for _, e := range archived {
			if e != "shell/" && !strings.HasPrefix(e, "shell/") {
				want = append(want, e)
			}
		}
		slices.Sort(want)
		equal(t, entriesOf(t, filepath.Join(out, core)), want)
	})

	t.Run("the shell tarball is the archived shell/ folder, its package.json and lockfile's root versions stamped", func(t *testing.T) {
		archived := strings.Split(strings.TrimSpace(sh(t, src, "sh", "-c", "git archive --format=tar HEAD shell | tar -t")), "\n")
		slices.Sort(archived)
		equal(t, entriesOf(t, filepath.Join(out, shell)), archived)
		dev := `"version": "` + shellVersion(t, src) + `"`
		for file, n := range map[string]int{"package.json": 1, "package-lock.json": 2} {
			was := support.Read(t, filepath.Join(src, "shell", file))
			equal(t, strings.Count(was, dev), n, file)
			equal(t, support.Read(t, filepath.Join(shellTree, "shell", file)), strings.ReplaceAll(was, dev, `"version": "0.3.0"`), file)
		}
		equal(t, shellVersion(t, shellTree), "0.3.0")
		equal(t, lockVersions(t, shellTree), []string{"0.3.0", "0.3.0"})
	})

	t.Run("the core's SBOM has no npm half; the shell's SBOM is the npm half, of the shell tarball", func(t *testing.T) {
		bom := support.Read(t, filepath.Join(out, sbomName("0.3.0")))
		for _, want := range []string{`"packageFileName": "` + core + `"`, `"checksumValue": "` + sumOf(core) + `"`, `"referenceLocator": "pkg:golang/stdlib@go`} {
			if !strings.Contains(bom, want) {
				t.Errorf("the core's SBOM lacks %s", want)
			}
		}
		noMatch(t, bom, `pkg:npm/`)
		shellBOM := support.Read(t, filepath.Join(out, shellSBOMName("0.3.0")))
		for _, want := range []string{`"name": "jhon-shell"`, `"versionInfo": "0.3.0"`, `"packageFileName": "` + shell + `"`, `"checksumValue": "` + sumOf(shell) + `"`, `"referenceLocator": "pkg:npm/jhon-sbom-fixture@1.2.3"`} {
			if !strings.Contains(shellBOM, want) {
				t.Errorf("the shell's SBOM lacks %s", want)
			}
		}
		noMatch(t, shellBOM, `pkg:golang/`)
	})

	t.Run("install with the shell artifact beside the core: the release's shell/ is the artifact's, at the version the binary reports, and doctor's shell row is ok", func(t *testing.T) {
		env := scratchHome(t)
		support.Write(t, env.home, map[string]string{".pi/.keep": ""})
		wantCode(t, run(t, env, cliOf(src), []string{"release", "install", filepath.Join(out, core)}), 0)
		current := filepath.Join(share(env.home), "current")
		equal(t, realpath(t, current), filepath.Join(share(env.home), "releases", second))
		sameTree(t, filepath.Join(shellTree, "shell"), filepath.Join(current, "shell"))
		jhon := filepath.Join(env.home, ".local", "bin", "jhon")
		equal(t, binaryVersion(t, env, jhon), "0.3.0")
		equal(t, shellVersion(t, current), "0.3.0")
		match(t, run(t, env, jhon, []string{"doctor"}).Stdout, `(?m)^  ok    pi \(jhon-shell\) 0\.3\.0 speaks `)
	})

	// pi off: with pi on the release's binary fetches its shell (S25), from
	// GitHub, which no test reaches.
	t.Run("install with no shell artifact beside the core and pi off installs the core alone", func(t *testing.T) {
		env := scratchHome(t)
		support.Write(t, env.home, map[string]string{".config/jhon/settings.toml": "schema = 1\n\n[runtimes]\npi = false\n"})
		lone := beside(t, out, []string{core, core + ".sha256"}, nil)
		wantCode(t, run(t, env, cliOf(src), []string{"release", "install", filepath.Join(lone, core)}), 0)
		current := filepath.Join(share(env.home), "current")
		equal(t, realpath(t, current), filepath.Join(share(env.home), "releases", second))
		equal(t, exists(filepath.Join(current, "shell")), false)
		equal(t, binaryVersion(t, env, filepath.Join(env.home, ".local", "bin", "jhon")), "0.3.0")
	})

	// A shell tarball whose shell/package.json is stamped 0.4.0, named and
	// summed as the 0.3.0 one.
	mismatched := func(t *testing.T) string {
		t.Helper()
		dir := temp(t)
		sh(t, dir, "tar", "-xzf", filepath.Join(out, shell))
		pkg := filepath.Join(dir, "shell", "package.json")
		support.Write(t, filepath.Dir(pkg), map[string]string{"package.json": strings.Replace(support.Read(t, pkg), `"version": "0.3.0"`, `"version": "0.4.0"`, 1)})
		sh(t, dir, "tar", "-czf", shell, "shell")
		return beside(t, out, []string{core, core + ".sha256"}, map[string]string{shell: support.Read(t, filepath.Join(dir, shell)), shell + ".sha256": sh(t, dir, "sha256sum", shell)})
	}
	refusals := map[string]struct {
		dir  func(t *testing.T) string
		said string
	}{
		"a shell whose checksum does not match": {func(t *testing.T) string {
			b := []byte(support.Read(t, filepath.Join(out, shell)))
			b[len(b)/2] ^= 0xff
			return beside(t, out, []string{core, core + ".sha256", shell + ".sha256"}, map[string]string{shell: string(b)})
		}, `(?m)^jhon: checksum mismatch for ` + regexp.QuoteMeta(shell) + `; nothing was changed$`},
		"a shell with no .sha256": {func(t *testing.T) string {
			return beside(t, out, []string{core, core + ".sha256", shell}, nil)
		}, `(?m)^jhon: no checksum beside the artifact: .*/` + regexp.QuoteMeta(shell) + `\.sha256; nothing was changed$`},
		"a shell stamped with another version than the core's": {mismatched,
			`(?m)^jhon: ` + regexp.QuoteMeta(shell) + ` holds jhon-shell 0\.4\.0, not the core's 0\.3\.0 \(a mismatched pair never runs\); nothing was changed$`},
		// Its shell entry a link to a folder outside, which holds a
		// package.json stamped 0.3.0: not a shell/ folder.
		"a shell whose shell/ is a link to a folder outside": {func(t *testing.T) string {
			outside := temp(t)
			support.Write(t, outside, map[string]string{"package.json": support.Read(t, filepath.Join(shellTree, "shell", "package.json"))})
			dir := temp(t)
			if err := os.Symlink(outside, filepath.Join(dir, "shell")); err != nil {
				t.Fatal(err)
			}
			sh(t, dir, "tar", "-czf", shell, "shell")
			return beside(t, out, []string{core, core + ".sha256"}, map[string]string{shell: support.Read(t, filepath.Join(dir, shell)), shell + ".sha256": sh(t, dir, "sha256sum", shell)})
		}, `(?m)^jhon: ` + regexp.QuoteMeta(shell) + ` holds no shell/ folder; nothing was changed$`},
		// The real shell/ and a ../escape.txt member, which the system tar
		// refuses to unpack.
		"a shell holding a ../escape.txt member": {func(t *testing.T) string {
			dir := temp(t)
			src := filepath.Join(dir, "src")
			support.Write(t, dir, map[string]string{"escape.txt": "escaped\n"})
			if err := os.Mkdir(src, 0o755); err != nil {
				t.Fatal(err)
			}
			sh(t, src, "tar", "-xzf", filepath.Join(out, shell))
			sh(t, src, "tar", "-czPf", filepath.Join(dir, shell), "shell", "../escape.txt")
			if !slices.Contains(entriesOf(t, filepath.Join(dir, shell)), "../escape.txt") {
				t.Fatal("the tarball holds no ../escape.txt member")
			}
			return beside(t, out, []string{core, core + ".sha256"}, map[string]string{shell: support.Read(t, filepath.Join(dir, shell)), shell + ".sha256": sh(t, dir, "sha256sum", shell)})
		}, `(?m)^jhon: cannot unpack ` + regexp.QuoteMeta(shell) + `; nothing was changed$`},
	}
	for name, c := range refusals {
		t.Run("install refuses "+name+", naming the file, and what was active stays active", func(t *testing.T) {
			before := tree(t, share(active.home))
			current := filepath.Join(share(active.home), "current")
			versions := []string{binaryVersion(t, active, filepath.Join(current, "build", "jhon")), shellVersion(t, current)}
			r := run(t, active, cliOf(src), []string{"release", "install", filepath.Join(c.dir(t), core)})
			wantFail(t, r)
			match(t, r.Stderr, c.said)
			equal(t, tree(t, share(active.home)), before)
			link, _ := os.Readlink(current)
			equal(t, link, activeLink)
			equal(t, []string{binaryVersion(t, active, filepath.Join(current, "build", "jhon")), shellVersion(t, current)}, versions)
			// Nothing unpacked beside the releases folder or in it.
			for _, p := range []string{share(active.home), filepath.Join(share(active.home), "releases")} {
				equal(t, exists(filepath.Join(p, "escape.txt")), false, p)
			}
		})
	}

	t.Run("a shell tarball's entries outside shell/ are not unpacked: the release's binary is the core's", func(t *testing.T) {
		dir := temp(t)
		sh(t, dir, "tar", "-xzf", filepath.Join(out, shell))
		support.Write(t, dir, map[string]string{"build/jhon": "#!/bin/sh\necho planted\n", "planted.txt": "planted\n"})
		sh(t, dir, "tar", "-czf", shell, "shell", "build", "planted.txt")
		planted := beside(t, out, []string{core, core + ".sha256"}, map[string]string{shell: support.Read(t, filepath.Join(dir, shell)), shell + ".sha256": sh(t, dir, "sha256sum", shell)})
		env := scratchHome(t)
		wantCode(t, run(t, env, cliOf(src), []string{"release", "install", filepath.Join(planted, core)}), 0)
		release := filepath.Join(share(env.home), "releases", second)
		equal(t, binaryVersion(t, env, filepath.Join(release, "build", "jhon")), "0.3.0")
		equal(t, exists(filepath.Join(release, "planted.txt")), false)
		equal(t, shellVersion(t, release), "0.3.0")
		equal(t, names(t, filepath.Join(share(env.home), "releases")), []string{second})
	})

	t.Run("install over a dev sync of the same commit with no shell artifact beside stamps the release's shell: equal versions", func(t *testing.T) {
		env := scratchHome(t)
		wantCode(t, syncOf(t, env, src), 0)
		current := filepath.Join(share(env.home), "current")
		equal(t, shellVersion(t, current), "0.0.0-dev+"+second[:7])
		lone := beside(t, out, []string{core, core + ".sha256"}, nil)
		wantCode(t, run(t, env, cliOf(src), []string{"release", "install", filepath.Join(lone, core)}), 0)
		equal(t, binaryVersion(t, env, filepath.Join(current, "build", "jhon")), "0.3.0")
		equal(t, shellVersion(t, current), "0.3.0")
		equal(t, lockVersions(t, current), []string{"0.3.0", "0.3.0"})
	})

	t.Run("install over a dev sync of the same commit with the shell artifact beside: a mismatched shell changes nothing, the matching one is the release's shell", func(t *testing.T) {
		env := scratchHome(t)
		wantCode(t, syncOf(t, env, src), 0)
		releases := filepath.Join(share(env.home), "releases")
		current := filepath.Join(share(env.home), "current")
		before := tree(t, releases)
		devPkg := support.Read(t, filepath.Join(current, "shell", "package.json"))
		r := run(t, env, cliOf(src), []string{"release", "install", filepath.Join(mismatched(t), core)})
		wantFail(t, r)
		match(t, r.Stderr, ` holds jhon-shell 0\.4\.0, not the core's 0\.3\.0 `)
		equal(t, tree(t, releases), before)
		equal(t, binaryVersion(t, env, filepath.Join(current, "build", "jhon")), "0.0.0-dev+"+second[:7])
		equal(t, support.Read(t, filepath.Join(current, "shell", "package.json")), devPkg)

		// A stale file in the release's shell/: the artifact's shell replaces
		// the folder, so it does not survive.
		support.Write(t, filepath.Join(current, "shell"), map[string]string{"stale.txt": "x"})
		wantCode(t, run(t, env, cliOf(src), []string{"release", "install", filepath.Join(out, core)}), 0)
		equal(t, binaryVersion(t, env, filepath.Join(current, "build", "jhon")), "0.3.0")
		sameTree(t, filepath.Join(shellTree, "shell"), filepath.Join(current, "shell"))
		equal(t, tree(t, releases), before)
	})
}

// T233 S13: an unexpected shell lockfile refuses the build, as an unexpected
// package.json does, and nothing is packed.
func TestReleasePackRefusesAnUnexpectedShellLockfile(t *testing.T) {
	parallel(t)
	src := scratchSource(t)
	support.Write(t, filepath.Join(src, "shell"), map[string]string{"package-lock.json": `{"name":"jhon-shell","version":"0.0.0-dev","lockfileVersion":3,"packages":{"":{"name":"jhon-shell","version":"0.0.0-dev"}}}`})
	support.Git(t, src, "commit", "-q", "--no-verify", "-am", "a minified lockfile")
	out := temp(t)
	r := run(t, scratchHome(t), cliOf(src), []string{"release", "pack", "--version", "0.3.0", "--out", out})
	wantCode(t, r, 1)
	match(t, r.Stderr, `(?m)^cannot stamp the shell's version: .*/shell/package-lock\.json holds 0 top-level version fields, not 1$`)
	match(t, r.Stderr, `(?m)^jhon: release [0-9a-f]{40} failed to build build/jhon; nothing was packed$`)
	equal(t, names(t, out), []string{})
}

// T233 S17: a commit with no shell/ folder is refused before the build, and
// nothing is packed. The same commit breaks the Go build, so only a refusal
// before the build gives its message (the CLI run is the scratch source's
// build/jhon, built already).
func TestReleasePackRefusesACommitWithNoShell(t *testing.T) {
	parallel(t)
	src := scratchSource(t)
	support.Git(t, src, "rm", "-r", "-q", "shell")
	support.Write(t, filepath.Join(src, "engine", "cmd", "jhon"), map[string]string{"broken.go": "package main\n\nvar _ = notDefinedAnywhere\n"})
	support.Git(t, src, "add", filepath.Join("engine", "cmd", "jhon", "broken.go"))
	support.Git(t, src, "commit", "-q", "--no-verify", "-m", "no shell, and a Go build that fails")
	out := temp(t)
	r := run(t, scratchHome(t), cliOf(src), []string{"release", "pack", "--version", "0.3.0", "--out", out})
	wantCode(t, r, 1)
	noMatch(t, r.Stderr, `failed to build`)
	equal(t, r.Stderr, "jhon: release "+head(t, src)+" has no shell/ folder, which jhon-shell is packed from; nothing was packed\n")
	equal(t, names(t, out), []string{})
}
