package update

// T233 S25-S29 (odd/tasks/t233-release-artifacts.md): the installed binary
// makes its own release a pair. In the step that installs the runtime
// projections from a release (`jhon render-engine --install`, which
// activation and `jhon setup`'s Install step run), with pi on, a released
// version and no shell/ in the release, it fetches jhon-shell-<its
// version>.tar.gz, its .sha256 and its .sigstore.json from its own release,
// verifies them, and places the shell as the release's shell/; a fetch that
// fails still renders the other runtimes, then fails the step with the fix,
// leaving nothing of it. pi off, a shell/ already there, or a development
// version: no request at all.
//
// The release's own binary is packed without the jhon_testroot tag, so it
// checks a signature against the public Sigstore: the install step here is
// run by this tree's jhon of the same version built with the tag (cli),
// rooted at the release as release.InstallTo roots it (JHON_ROOT=current).
// The release is installed with pi off and pi turned on after, as `jhon
// setup` turns it on after a core-only install (S6, S27).

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/testing/ca"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func shellName(v string) string { return "jhon-shell-" + v + ".tar.gz" }

// piSetting pins runtimes.pi in e's settings file, so a test gives the same
// result on a machine with pi on PATH or ~/.pi and on a runner with neither.
func piSetting(t *testing.T, e env, on bool) {
	t.Helper()
	support.Write(t, e.home, map[string]string{".config/jhon/settings.toml": fmt.Sprintf("schema = 1\n\n[runtimes]\npi = %t\n", on)})
}

// entryNames is the names in dir, sorted; none when it does not exist.
func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

// files is every file under dir, by its path relative to dir, with its
// bytes, or its link's target.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			out[rel] = "-> " + l
		case fi.Mode().IsRegular():
			out[rel] = support.Read(t, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	return l[len(l)-1]
}

func TestInstallStepFetchesTheShell(t *testing.T) {
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	trusted := trustedRoot(t, vs)
	e := scratch(t, trusted)
	src, art := packedSource(t, e)
	read := func(n string) []byte { return []byte(support.Read(t, filepath.Join(art, n))) }
	core, shell := name("0.1.0"), shellName("0.1.0")
	const signer = "https://github.com/jachavarro2004/jhon-agent/.github/workflows/release.yml@refs/tags/v0.1.0"
	sumOf := func(b []byte, n string) []byte {
		s := sha256.Sum256(b)
		return []byte(hex.EncodeToString(s[:]) + "  " + n + "\n")
	}
	// Release 0.1.0 as published: the core's three assets and the shell's.
	published := func() map[string][]byte {
		return map[string][]byte{
			core: read(core), core + ".sha256": read(core + ".sha256"), core + ".sigstore.json": signBundle(t, vs, signer, read(core)),
			shell: read(shell), shell + ".sha256": read(shell + ".sha256"), shell + ".sigstore.json": signBundle(t, vs, signer, read(shell)),
		}
	}
	rel := &releases{}
	var base string
	srv := httptest.NewServer(rel.handler(&base))
	defer srv.Close()
	base = srv.URL
	url := "JHON_RELEASES_URL=" + srv.URL + "/latest"
	rel.set("v0.1.0", published())

	// The shell artifact unpacked: what the release's shell/ must be.
	want := temp(t)
	if b, err := exec.Command("tar", "-xzf", filepath.Join(art, shell), "-C", want).CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}

	// A core installed alone, as an updater that knows one artifact leaves
	// it, with pi off.
	jhon := cli(t, "0.1.0")
	piSetting(t, e, false)
	lone := temp(t)
	support.Write(t, lone, map[string]string{core: string(read(core)), core + ".sha256": string(read(core + ".sha256"))})
	wantCode(t, e.run(t, jhon, []string{"release", "install", filepath.Join(lone, core)}, url), 0)
	equal(t, len(rel.requests()), 0)
	current := filepath.Join(share(e.home), "current")
	releaseDir := installedBinary(t, current)
	commit := filepath.Base(releaseDir)
	releasesDir := filepath.Dir(releaseDir)
	shellDir := filepath.Join(releaseDir, "shell")
	installed := filepath.Join(e.home, ".local", "bin", "jhon")
	orchestrator := filepath.Join(e.home, ".claude", "agents", "jhon-orchestrator.md")
	if _, err := os.Stat(shellDir); !os.IsNotExist(err) {
		t.Fatalf("the core installed alone has a shell/: %v", err)
	}

	// step is the install step, as release.InstallTo runs it, by bin, its
	// temporary files in tmp.
	step := func(t *testing.T, bin, tmp string, extra ...string) support.Result {
		t.Helper()
		return e.run(t, bin, []string{"render-engine", "--install", "--source", releaseDir}, append([]string{"JHON_ROOT=" + current, "TMPDIR=" + tmp, url}, extra...)...)
	}
	// fakePi is a pi that records that it ran.
	fakePi := func(t *testing.T) (pi, seen string) {
		dir := temp(t)
		pi, seen = filepath.Join(dir, "pi"), filepath.Join(dir, "seen")
		if err := os.WriteFile(pi, []byte("#!/bin/sh\necho ran > '"+seen+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return pi, seen
	}

	t.Run("S25: with pi off the install step fetches nothing and places no shell", func(t *testing.T) {
		r := step(t, jhon, temp(t))
		wantCode(t, r, 0)
		equal(t, strings.Join(rel.requests(), " "), "")
		equal(t, exists(shellDir), false)
		equal(t, strings.Contains(r.Out(), "jhon-shell-"), false)
	})

	piSetting(t, e, true)

	t.Run("S28: a development version fetches nothing and its install step does not fail for it", func(t *testing.T) {
		r := step(t, cli(t, ""), temp(t))
		wantCode(t, r, 0)
		equal(t, strings.Join(rel.requests(), " "), "")
		equal(t, exists(shellDir), false)
		equal(t, strings.Contains(r.Out(), "jhon-shell-"), false)
	})

	t.Run("S29: jhon start pi on a release with no shell refuses with the fix that fits an install with no checkout", func(t *testing.T) {
		pi, seen := fakePi(t)
		r := e.run(t, installed, []string{"start", "pi", "--approve-hooks"}, "JHON_PI="+pi, "JHON_ROOT=", "JHON_SOURCE=")
		wantCode(t, r, 1)
		equal(t, r.Stderr, "jhon: "+current+" has no shell/package.json, so pi has no jhon-shell to load; run `jhon setup` first\n")
		equal(t, exists(seen), false)
		// From a source checkout the fix is jhon sync, whose release holds
		// the checkout's shell/ (T233 S37).
		r = e.run(t, installed, []string{"start", "pi", "--approve-hooks"}, "JHON_PI="+pi, "JHON_ROOT=", "JHON_SOURCE="+src)
		wantCode(t, r, 1)
		equal(t, r.Stderr, "jhon: "+current+" has no shell/package.json, so pi has no jhon-shell to load; run `jhon sync` first\n")
		equal(t, exists(seen), false)
	})

	fix := "; run 'jhon setup' again once that is fixed"
	refused := map[string]struct {
		assets func() map[string][]byte
		extra  []string
		said   string
	}{
		"the server not answering": {published, []string{"JHON_RELEASES_URL=http://127.0.0.1:1/latest"},
			`cannot reach http://127\.0\.0\.1:1/tags/v0\.1\.0: .*connection refused`},
		"a release with no shell asset": {func() map[string][]byte {
			a := published()
			for _, n := range []string{shell, shell + ".sha256", shell + ".sigstore.json"} {
				delete(a, n)
			}
			return a
		}, nil, regexp.QuoteMeta("release 0.1.0 has no " + shell)},
		"a checksum that does not match": {func() map[string][]byte {
			a := published()
			a[shell+".sha256"] = []byte(strings.Repeat("0", 64) + "  " + shell + "\n")
			return a
		}, nil, regexp.QuoteMeta("checksum mismatch for " + shell)},
		"a .sha256 that holds the shell's hash but names another file": {func() map[string][]byte {
			a := published()
			a[shell+".sha256"] = sumOf(read(shell), core)
			return a
		}, nil, regexp.QuoteMeta(shell + ".sha256 is not the checksum of " + shell)},
		"a signature that does not verify": {func() map[string][]byte {
			a := published()
			a[shell+".sigstore.json"] = signBundle(t, vs, signer, read(core))
			return a
		}, nil, regexp.QuoteMeta("the signature of "+shell+" does not verify: ") + `.+`},
		"a shell stamped another version": {func() map[string][]byte {
			a := published()
			other := read(shellName("0.2.0"))
			a[shell], a[shell+".sha256"], a[shell+".sigstore.json"] = other, sumOf(other, shell), signBundle(t, vs, signer, other)
			return a
		}, nil, regexp.QuoteMeta(shell + " holds jhon-shell 0.2.0, not the core's 0.1.0 (a mismatched pair never runs)")},
	}
	for what, c := range refused {
		t.Run("S27: "+what+" fails the install step with the artifact, the reason and the fix, after the other runtimes are rendered, and leaves nothing", func(t *testing.T) {
			rel.set("v0.1.0", c.assets())
			defer rel.set("v0.1.0", published())
			if err := os.Remove(orchestrator); err != nil {
				t.Fatal(err)
			}
			before := snapshot(t, e.home)
			tmp := temp(t)
			r := step(t, jhon, tmp, c.extra...)
			if r.Code == 0 {
				t.Fatalf("exit 0\n%s", r.Out())
			}
			match(t, lastLine(r.Stderr), "^jhon: cannot install "+regexp.QuoteMeta(shell)+", the jhon-shell pi loads: "+c.said+regexp.QuoteMeta(fix)+"$")
			equal(t, exists(orchestrator), true)
			equal(t, exists(shellDir), false)
			sameSnapshot(t, snapshot(t, e.home), before)
			equal(t, strings.Join(entryNames(t, releasesDir), " "), commit)
			equal(t, strings.Join(entryNames(t, tmp), " "), "")
		})
	}

	t.Run("S25, S26, S27: once it can, the install step fetches the shell of its version, verified, and places it as the release's shell/", func(t *testing.T) {
		rel.requests()
		if err := os.Remove(orchestrator); err != nil {
			t.Fatal(err)
		}
		// The render runs first: when the shell is first asked for, the
		// Claude Code projection is already written (T233 S37).
		first := ""
		rel.mu.Lock()
		rel.seen = func(p string) {
			if first == "" {
				first = fmt.Sprintf("%s, orchestrator written: %t", p, exists(orchestrator))
			}
		}
		rel.mu.Unlock()
		defer func() {
			rel.mu.Lock()
			rel.seen = nil
			rel.mu.Unlock()
		}()
		tmp := temp(t)
		r := step(t, jhon, tmp)
		wantCode(t, r, 0)
		rel.mu.Lock()
		got := first
		rel.mu.Unlock()
		equal(t, got, "/tags/v0.1.0, orchestrator written: true")
		equal(t, strings.Join(rel.requests(), " "), "/tags/v0.1.0 /dl/"+shell+" /dl/"+shell+".sha256 /dl/"+shell+".sigstore.json")
		match(t, r.Stdout, `(?m)^  ok    fetched `+regexp.QuoteMeta(shell+", sha256 and signature verified (signed by "+signer+"), and placed it at ~/.local/share/jhon/releases/"+commit+"/shell")+`$`)
		equal(t, exists(orchestrator), true)
		gotFiles, wantFiles := files(t, shellDir), files(t, filepath.Join(want, "shell"))
		equal(t, len(gotFiles), len(wantFiles))
		for p, b := range wantFiles {
			if gotFiles[p] != b {
				t.Fatalf("shell/%s is not the artifact's", p)
			}
		}
		match(t, support.Read(t, filepath.Join(shellDir, "package.json")), `(?m)^  "version": "0\.1\.0",$`)
		match(t, e.run(t, installed, []string{"doctor"}).Stdout, `(?m)^  ok    pi \(jhon-shell\) 0\.1\.0 speaks `)
		equal(t, strings.Join(entryNames(t, releasesDir), " "), commit)
		equal(t, strings.Join(entryNames(t, tmp), " "), "")
	})

	t.Run("S25: with a shell/ there the install step fetches nothing and leaves the release as it is", func(t *testing.T) {
		before := snapshot(t, e.home)
		r := step(t, jhon, temp(t))
		wantCode(t, r, 0)
		equal(t, strings.Join(rel.requests(), " "), "")
		equal(t, strings.Contains(r.Out(), "jhon-shell-"), false)
		sameSnapshot(t, snapshot(t, e.home), before)
	})

	t.Run("S29: jhon start pi starts once the release has its shell", func(t *testing.T) {
		pi, seen := fakePi(t)
		r := e.run(t, installed, []string{"start", "pi", "--approve-hooks"}, "JHON_PI="+pi, "JHON_ROOT=", "JHON_SOURCE=")
		wantCode(t, r, 0)
		equal(t, support.Read(t, seen), "ran\n")
	})

	t.Run("S25: a shell/ with no package.json is replaced by the fetched shell, and stays as it was when the fetch fails", func(t *testing.T) {
		if err := os.RemoveAll(shellDir); err != nil {
			t.Fatal(err)
		}
		support.Write(t, shellDir, map[string]string{"stray.txt": "stray\n"})
		stray := map[string]string{"stray.txt": "stray\n"}

		tmp := temp(t)
		r := step(t, jhon, tmp, "JHON_RELEASES_URL=http://127.0.0.1:1/latest")
		if r.Code == 0 {
			t.Fatalf("exit 0\n%s", r.Out())
		}
		match(t, lastLine(r.Stderr), "^jhon: cannot install "+regexp.QuoteMeta(shell)+`, the jhon-shell pi loads: cannot reach http://127\.0\.0\.1:1/tags/v0\.1\.0: .*connection refused`+regexp.QuoteMeta(fix)+"$")
		equal(t, fmt.Sprint(files(t, shellDir)), fmt.Sprint(stray))
		equal(t, strings.Join(entryNames(t, releasesDir), " "), commit)
		equal(t, strings.Join(entryNames(t, tmp), " "), "")

		rel.requests()
		r = step(t, jhon, temp(t))
		wantCode(t, r, 0)
		equal(t, strings.Join(rel.requests(), " "), "/tags/v0.1.0 /dl/"+shell+" /dl/"+shell+".sha256 /dl/"+shell+".sigstore.json")
		equal(t, fmt.Sprint(files(t, shellDir)), fmt.Sprint(files(t, filepath.Join(want, "shell"))))
		equal(t, strings.Join(entryNames(t, releasesDir), " "), commit)
		// The stray shell/ replaceAll moved aside is gone too.
		for _, n := range entryNames(t, releaseDir) {
			if strings.HasSuffix(n, ".old") {
				t.Errorf("%s is left in the release", n)
			}
		}
	})

	t.Run("S25: a pair installed from the two artifacts side by side, pi on, makes no request, nor does its install step", func(t *testing.T) {
		p := scratch(t, trusted)
		piSetting(t, p, true)
		wantCode(t, p.run(t, jhon, []string{"release", "install", filepath.Join(art, core)}, url), 0)
		equal(t, strings.Join(rel.requests(), " "), "")
		cur := filepath.Join(share(p.home), "current")
		before := snapshot(t, p.home)
		r := p.run(t, jhon, []string{"render-engine", "--install", "--source", installedBinary(t, cur)}, "JHON_ROOT="+cur, url)
		wantCode(t, r, 0)
		equal(t, strings.Join(rel.requests(), " "), "")
		sameSnapshot(t, snapshot(t, p.home), before)
	})

	t.Run("jhon sync from a checkout, pi on, makes no request for a shell", func(t *testing.T) {
		s := scratch(t, trusted)
		piSetting(t, s, true)
		wantCode(t, s.run(t, filepath.Join(src, "build", "jhon"), []string{"sync"}, url), 0)
		equal(t, strings.Join(rel.requests(), " "), "")
	})
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
