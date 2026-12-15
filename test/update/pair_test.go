package update

// T233 S31 (odd/tasks/t233-release-artifacts.md): `jhon update` with pi on
// and a core artifact that holds no shell/ looks the shell's three assets up
// in the same release, downloads them beside the core, verifies them, and
// installs the pair before activation; any failure changes nothing. A core
// that holds shell/ (a release from before the two artifacts) installs as
// before, and with pi off no shell asset is asked for (TestUpdate).

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/testing/ca"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestUpdateInstallsThePair(t *testing.T) {
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	trusted := trustedRoot(t, vs)
	e := scratch(t, trusted)
	art := packed(t, e)
	read := func(n string) []byte { return []byte(support.Read(t, filepath.Join(art, n))) }
	sumOf := func(b []byte, n string) []byte {
		s := sha256.Sum256(b)
		return []byte(hex.EncodeToString(s[:]) + "  " + n + "\n")
	}
	core, shell := name("0.2.0"), shellName("0.2.0")
	// Release 0.2.0 as published: the core's three assets and the shell's.
	pair := func() map[string][]byte {
		return map[string][]byte{
			core: read(core), core + ".sha256": read(core + ".sha256"), core + ".sigstore.json": signBundle(t, vs, workflow, read(core)),
			shell: read(shell), shell + ".sha256": read(shell + ".sha256"), shell + ".sigstore.json": signBundle(t, vs, workflow, read(shell)),
		}
	}
	rel := &releases{}
	var base string
	srv := httptest.NewServer(rel.handler(&base))
	defer srv.Close()
	base = srv.URL
	// Every run reads the fake release and nothing else: a proxy that
	// refuses blocks any other address (Sigstore's public TUF included),
	// while the loopback server is never proxied.
	refuse := "http://127.0.0.1:1"
	served := func(extra ...string) []string {
		return append([]string{"JHON_RELEASES_URL=" + srv.URL + "/latest", "HTTPS_PROXY=" + refuse, "HTTP_PROXY=" + refuse, "https_proxy=" + refuse, "http_proxy=" + refuse, "NO_PROXY=", "no_proxy="}, extra...)
	}
	coreAsked := "/latest /dl/" + core + " /dl/" + core + ".sha256 /dl/" + core + ".sigstore.json"
	pairAsked := coreAsked + " /dl/" + shell + " /dl/" + shell + ".sha256 /dl/" + shell + ".sigstore.json"

	// The shell artifact unpacked: what the new release's shell/ must be.
	want := temp(t)
	if b, err := exec.Command("tar", "-xzf", filepath.Join(art, shell), "-C", want).CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}

	jhon := cli(t, "0.1.0")
	// fresh is a scratch HOME with pi on and the pair 0.1.0 installed from
	// the two artifacts side by side (no request: the shell is there).
	fresh := func(t *testing.T) env {
		t.Helper()
		p := scratch(t, trusted)
		piSetting(t, p, true)
		rel.requests()
		wantCode(t, p.run(t, jhon, []string{"release", "install", filepath.Join(art, name("0.1.0"))}, served()...), 0)
		equal(t, strings.Join(rel.requests(), " "), "")
		return p
	}
	version := func(t *testing.T, p env) string {
		t.Helper()
		return p.run(t, filepath.Join(p.home, ".local", "bin", "jhon"), []string{"version"}, served()...).Stdout
	}

	t.Run("pi on: the shell's three assets are fetched beside the core, verified, and the pair is installed; the install step fetches nothing", func(t *testing.T) {
		rel.set("v0.2.0", pair())
		p := fresh(t)
		tmp := temp(t)
		r := p.run(t, jhon, []string{"update"}, served("TMPDIR="+tmp)...)
		wantCode(t, r, 0)
		equal(t, strings.Join(rel.requests(), " "), pairAsked)
		match(t, version(t, p), `^jhon 0\.2\.0 `)
		current := filepath.Join(share(p.home), "current")
		shellDir := filepath.Join(installedBinary(t, current), "shell")
		equal(t, fmt.Sprint(files(t, shellDir)), fmt.Sprint(files(t, filepath.Join(want, "shell"))))
		match(t, p.run(t, filepath.Join(p.home, ".local", "bin", "jhon"), []string{"doctor"}, served()...).Stdout, `(?m)^  ok    pi \(jhon-shell\) 0\.2\.0 speaks `)
		equal(t, strings.Join(entryNames(t, tmp), " "), "")
	})

	t.Run("pi on: a shell that cannot be fetched or verified refuses the update and changes nothing", func(t *testing.T) {
		p := fresh(t)
		withShell := func(change func(a map[string][]byte)) map[string][]byte {
			a := pair()
			change(a)
			return a
		}
		other := read(shellName("0.1.0"))
		for _, c := range []struct {
			what   string
			assets map[string][]byte
			asked  string
			stderr string
		}{
			{"the release lists no shell asset", withShell(func(a map[string][]byte) {
				for _, n := range []string{shell, shell + ".sha256", shell + ".sigstore.json"} {
					delete(a, n)
				}
			}), coreAsked, regexp.QuoteMeta("jhon: update failed: release 0.2.0 has no " + shell + "; nothing was changed\n")},
			{"a shell checksum that does not match", withShell(func(a map[string][]byte) {
				a[shell+".sha256"] = []byte(strings.Repeat("0", 64) + "  " + shell + "\n")
			}), pairAsked, regexp.QuoteMeta("jhon: update failed: checksum mismatch for " + shell + "; nothing was changed\n")},
			{"a shell signature that does not verify", withShell(func(a map[string][]byte) {
				a[shell+".sigstore.json"] = signBundle(t, vs, workflow, read(core))
			}), pairAsked, regexp.QuoteMeta("jhon: update failed: the signature of "+shell+" does not verify: ") + `[^\n]+` + regexp.QuoteMeta("; nothing was changed\n")},
			{"a shell stamped another version", withShell(func(a map[string][]byte) {
				a[shell], a[shell+".sha256"], a[shell+".sigstore.json"] = other, sumOf(other, shell), signBundle(t, vs, workflow, other)
			}), pairAsked, regexp.QuoteMeta("jhon: " + shell + " holds jhon-shell 0.1.0, not the core's 0.2.0 (a mismatched pair never runs); nothing was changed\njhon: update failed: the install of 0.2.0 stopped (above)\n")},
		} {
			t.Run(c.what, func(t *testing.T) {
				rel.set("v0.2.0", c.assets)
				before := snapshot(t, p.home)
				tmp := temp(t)
				r := p.run(t, jhon, []string{"update"}, served("TMPDIR="+tmp)...)
				wantCode(t, r, 1)
				match(t, r.Stderr, "^"+c.stderr+"$")
				equal(t, strings.Join(rel.requests(), " "), c.asked)
				sameSnapshot(t, snapshot(t, p.home), before)
				match(t, version(t, p), `^jhon 0\.1\.0 `)
				equal(t, strings.Join(entryNames(t, tmp), " "), "")
			})
		}

		t.Run("--json: stdout is only the object it printed before", func(t *testing.T) {
			rel.set("v0.2.0", pair())
			r := p.run(t, jhon, []string{"update", "--json"}, served()...)
			wantCode(t, r, 0)
			equal(t, r.Stdout, `{"current":"0.1.0","latest":"0.2.0","status":"updated"}`+"\n")
			equal(t, strings.Join(rel.requests(), " "), pairAsked)
			match(t, version(t, p), `^jhon 0\.2\.0 `)
		})
	})

	t.Run("pi on: a core that holds shell/, from before the two artifacts, installs as before with no request for a shell asset", func(t *testing.T) {
		// The fixture: the packed core and shell of 0.2.0 unpacked into one
		// tree, a file only it holds added to shell/, packed again as the
		// core, its .sha256 and signature made for it.
		tree := temp(t)
		for _, a := range []string{core, shell} {
			if b, err := exec.Command("tar", "-xzf", filepath.Join(art, a), "-C", tree).CombinedOutput(); err != nil {
				t.Fatal(err, string(b))
			}
		}
		support.Write(t, tree, map[string]string{"shell/from-core.txt": "the core's own shell\n"})
		oldCore := filepath.Join(temp(t), core)
		if b, err := exec.Command("tar", append([]string{"-czf", oldCore, "-C", tree}, entryNames(t, tree)...)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
		old := []byte(support.Read(t, oldCore))
		a := pair()
		a[core], a[core+".sha256"], a[core+".sigstore.json"] = old, sumOf(old, core), signBundle(t, vs, workflow, old)
		rel.set("v0.2.0", a)
		p := fresh(t)

		r := p.run(t, jhon, []string{"update"}, served()...)
		wantCode(t, r, 0)
		equal(t, strings.Join(rel.requests(), " "), coreAsked)
		match(t, version(t, p), `^jhon 0\.2\.0 `)
		shellDir := filepath.Join(installedBinary(t, filepath.Join(share(p.home), "current")), "shell")
		equal(t, fmt.Sprint(files(t, shellDir)), fmt.Sprint(files(t, filepath.Join(tree, "shell"))))
	})
}
