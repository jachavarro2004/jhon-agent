// The shell's version is the release's (T233 S4, odd/tasks/t233-release-artifacts.md):
// the packaging stamps the version the release's binary is built with into
// shell/package.json, so in every release tree, packed and installed or
// synced from a checkout, jhon-shell and the binary name the same version.
// In the repository the shell carries no release number of its own: it is
// the unstamped binary's 0.0.0-dev.
package release

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// shellVersion is the version field of the shell/package.json under root.
func shellVersion(t *testing.T, root string) string {
	t.Helper()
	var pkg struct{ Version string }
	if err := json.Unmarshal([]byte(support.Read(t, filepath.Join(root, "shell", "package.json"))), &pkg); err != nil {
		t.Fatal(err)
	}
	return pkg.Version
}

// binaryVersion is the version `jhon version --json` reports for bin.
func binaryVersion(t *testing.T, env scratch, bin string) string {
	t.Helper()
	r := run(t, env, bin, []string{"version", "--json"})
	wantCode(t, r, 0)
	var v struct{ Version string }
	if err := json.Unmarshal([]byte(r.Stdout), &v); err != nil {
		t.Fatal(err, r.Stdout)
	}
	return v.Version
}

func TestReleaseShellVersionIsTheBinarys(t *testing.T) {
	parallel(t)
	src := scratchSource(t)
	first := head(t, src)
	packer := scratchHome(t)
	out := temp(t)
	wantCode(t, run(t, packer, cliOf(src), []string{"release", "pack", "--version", "0.3.0", "--out", out}), 0)
	artifact := filepath.Join(out, artifactName("0.3.0"))

	t.Run("in the repository the shell's version is the unstamped binary's, 0.0.0-dev, and its lockfile repeats it", func(t *testing.T) {
		equal(t, shellVersion(t, support.Root()), "0.0.0-dev")
		equal(t, binaryVersion(t, packer, support.Bin(t)), "0.0.0-dev")
		var lock struct {
			Version  string
			Packages map[string]struct{ Version string }
		}
		if err := json.Unmarshal([]byte(support.Read(t, filepath.Join(support.Root(), "shell", "package-lock.json"))), &lock); err != nil {
			t.Fatal(err)
		}
		equal(t, []string{lock.Version, lock.Packages[""].Version}, []string{"0.0.0-dev", "0.0.0-dev"})
	})

	t.Run("pack stamps the version into the packed shell/package.json and changes no other byte of it", func(t *testing.T) {
		unpacked := temp(t)
		// The shell is its own artifact (T233 S10).
		sh(t, unpacked, "tar", "-xzf", filepath.Join(out, shellArtifactName("0.3.0")), "shell/package.json")
		packed := support.Read(t, filepath.Join(unpacked, "shell", "package.json"))
		archived := support.Read(t, filepath.Join(src, "shell", "package.json"))
		v := `"version": "` + shellVersion(t, src) + `"`
		if strings.Count(archived, v) != 1 {
			t.Fatalf("the archived shell/package.json holds %s %d times", v, strings.Count(archived, v))
		}
		equal(t, packed, strings.Replace(archived, v, `"version": "0.3.0"`, 1))
	})

	t.Run("an installed artifact's shell is the version its binary reports, and doctor's shell row says it", func(t *testing.T) {
		env := scratchHome(t)
		support.Write(t, env.home, map[string]string{".pi/.keep": ""})
		wantCode(t, run(t, env, cliOf(src), []string{"release", "install", artifact}), 0)
		jhon := filepath.Join(env.home, ".local", "bin", "jhon")
		current := filepath.Join(share(env.home), "current")
		equal(t, binaryVersion(t, env, jhon), "0.3.0")
		equal(t, shellVersion(t, current), "0.3.0")
		d := run(t, env, jhon, []string{"doctor"})
		match(t, d.Stdout, `(?m)^  ok    pi \(jhon-shell\) `+regexp.QuoteMeta("0.3.0")+` speaks `)
	})

	t.Run("a release synced from the checkout carries the shell at the dev version its binary reports", func(t *testing.T) {
		env := scratchHome(t)
		wantCode(t, syncOf(t, env, src), 0)
		current := filepath.Join(share(env.home), "current")
		equal(t, binaryVersion(t, env, filepath.Join(current, "build", "jhon")), "0.0.0-dev+"+first[:7])
		equal(t, shellVersion(t, current), "0.0.0-dev+"+first[:7])
	})

	t.Run("an artifact installed over a dev sync of its commit re-stamps the shell with the binary", func(t *testing.T) {
		env := scratchHome(t)
		wantCode(t, syncOf(t, env, src), 0)
		wantCode(t, run(t, env, cliOf(src), []string{"release", "install", artifact}), 0)
		current := filepath.Join(share(env.home), "current")
		equal(t, binaryVersion(t, env, filepath.Join(current, "build", "jhon")), "0.3.0")
		equal(t, shellVersion(t, current), "0.3.0")
	})
}
