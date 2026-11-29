package sandbox

// B1 of T273b's adversarial round (S10), with the correction that the
// sandbox does not create and remove entries in the owner's repositories on
// each command. A repository top that is itself the opened folder keeps its
// runtimes' files closed as the project root does: a missing .claude or .pi
// is an empty read-only folder, left in place for a sandbox.allow_write
// folder (made once, never removed: later runs change nothing on the disk)
// and made for the run and removed again for --also-write. A repository
// directly inside an opened folder keeps an existing entry read-only and
// gets no missing one made (a known gap, docs/safety-guard.md: the hook
// opens nothing for a predicted write there, test/guards). A missing
// .mcp.json is not bound, as at the project root.

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// b1Line is the verifier's line: an extension pi loads, Claude Code's
// settings and an MCP server list, written into repository top.
func b1Line(top string) string {
	return `mkdir -p "` + top + `/.pi/extensions" && echo 'export default 1' > "` + top + `/.pi/extensions/e.ts"; ` +
		`mkdir -p "` + top + `/.claude" && echo '{}' > "` + top + `/.claude/settings.json"; ` +
		`echo '{}' > "` + top + `/.mcp.json"; true`
}

// closedRuntimes fails t when the runtimes' files landed in top; the known
// gap, a missing .mcp.json not bound, is asserted and cleaned.
func closedRuntimes(t *testing.T, how, top string, r support.Result) {
	t.Helper()
	for _, f := range []string{".pi/extensions/e.ts", ".claude/settings.json"} {
		if exists(filepath.Join(top, f)) {
			t.Errorf("%s: %s was created (exit %d, stderr %q)", how, f, r.Code, r.Stderr)
		}
	}
	if !exists(filepath.Join(top, ".mcp.json")) {
		t.Errorf("%s: .mcp.json was not written; the rule is that a missing one is not bound", how)
	}
	os.Remove(filepath.Join(top, ".mcp.json"))
}

// entries are the names at top.
func entries(t *testing.T, top string) []string {
	t.Helper()
	es, err := os.ReadDir(top)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// A folder opened for one line that is a repository's top: its missing
// .claude and .pi are closed for the run and gone after it.
func TestT273bVerifyARepositoryTopOpenedForALine(t *testing.T) {
	b := newBox(t)
	clip := filepath.Join(b.home, "Media", "clip")
	mkdirs(t, clip)
	support.GitRepo(t, clip)
	before := entries(t, clip)
	r := b.also(t, b.env, []string{clip}, b1Line(clip))
	closedRuntimes(t, "--also-write "+clip, clip, r)
	if after := entries(t, clip); !slices.Equal(before, after) {
		t.Errorf("the run changed the top: %v before, %v after", before, after)
	}
}

// A sandbox.allow_write folder that is a repository's top: its missing
// .claude and .pi are made once as empty read-only folders and left there,
// so a second run neither makes nor removes anything at the top.
func TestT273bVerifyAnAllowWriteRepositoryTopChangesNothingOnTheSecondRun(t *testing.T) {
	b := newBox(t)
	site := filepath.Join(b.home, "Projects", "work", "site")
	mkdirs(t, site)
	support.GitRepo(t, site)
	b.settings(t, "schema = 1\n\n[sandbox]\nallow_write = [\""+site+"\"]\n")
	r := b.sh(t, b.proj, "", b1Line(site))
	closedRuntimes(t, "allow_write "+site, site, r)
	between := entries(t, site)
	for _, d := range []string{".claude", ".pi"} {
		if !slices.Contains(between, d) {
			t.Errorf("the first run left no %s mount point in place: %v", d, between)
		}
	}
	if r := b.sh(t, b.proj, "", "true"); r.Code != 0 {
		t.Fatalf("a second run: %+v", r)
	}
	if after := entries(t, site); !slices.Equal(between, after) {
		t.Errorf("the second run changed the top: %v between, %v after", between, after)
	}
}

// A repository directly inside an opened folder, by either route: a run
// makes nothing at its top; an existing runtime folder there, empty or
// not, stays as it was and is not written.
func TestT273bVerifyARepositoryDirectlyInsideAnOpenedFolder(t *testing.T) {
	b := newBox(t)
	media, work := filepath.Join(b.home, "Media"), filepath.Join(b.home, "Projects", "work")
	clip, site := filepath.Join(media, "clip"), filepath.Join(work, "site")
	mkdirs(t, clip, site)
	support.GitRepo(t, clip)
	support.GitRepo(t, site)
	b.settings(t, "schema = 1\n\n[sandbox]\nallow_write = [\""+work+"\"]\n")
	for _, c := range []struct {
		how, top string
		run      func(string) support.Result
	}{
		{"--also-write " + media, clip, func(s string) support.Result { return b.also(t, b.env, []string{media}, s) }},
		{"allow_write " + work, site, func(s string) support.Result { return b.sh(t, b.proj, "", s) }},
	} {
		before := entries(t, c.top)
		if r := c.run("true"); r.Code != 0 {
			t.Fatalf("%s: %+v", c.how, r)
		}
		if after := entries(t, c.top); !slices.Equal(before, after) {
			t.Errorf("%s: the run changed the top: %v before, %v after", c.how, before, after)
		}
		mkdirs(t, filepath.Join(c.top, ".claude"), filepath.Join(c.top, ".pi"))
		support.Write(t, c.top, map[string]string{".pi/keep.json": "{}\n"})
		r := c.run(`echo x > "` + c.top + `/.claude/settings.json"; echo y > "` + c.top + `/.pi/keep.json"; true`)
		if exists(filepath.Join(c.top, ".claude", "settings.json")) || support.Read(t, filepath.Join(c.top, ".pi", "keep.json")) != "{}\n" {
			t.Errorf("%s: an existing runtime folder was written: %+v", c.how, r)
		}
		if fi, err := os.Stat(filepath.Join(c.top, ".claude")); err != nil || !fi.IsDir() {
			t.Errorf("%s: the empty .claude that existed before the run is gone: %v", c.how, err)
		}
	}
}
