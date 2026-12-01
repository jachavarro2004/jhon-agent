//go:build !windows

package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support/shells"
)

// T308: the note on a member that has not joined names the primary's path,
// whatever its folders' names hold; typed in fish, bash, zsh or sh, the
// join it names hands jhon exactly that path.
func TestT308TheJoinLineNamesThePrimaryLiterally(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("JHON_SETTINGS", filepath.Join(base, "settings.toml"))
	for i, n := range shells.Hostile {
		dir := filepath.Join(base, "w", string(rune('a'+i)), n)
		app, web := filepath.Join(dir, "app"), filepath.Join(dir, "web")
		for _, r := range []string{app, web} {
			if out, err := exec.Command("git", "init", "-q", r).CombinedOutput(); err != nil {
				t.Fatalf("git init %q: %v: %s", r, err, out)
			}
		}
		write(t, filepath.Join(app, "openspec", "config.yaml"), "workspace:\n  web: ../web\n")
		info := Of(app)
		var note string
		for _, s := range info.Notes {
			if strings.Contains(s, "has not joined") {
				note = s
			}
		}
		if note == "" {
			t.Fatalf("%q: no join note in %q", n, info.Notes)
		}
		shells.Literal(t, shells.Cut(t, note, "jhon workspace join ", "` in it"), [][]string{{"jhon", "workspace", "join", app}}, shells.Options{Stubs: []string{"jhon"}})
	}
	if _, err := os.Stat(base); err != nil {
		t.Fatal(err)
	}
}

// T308 PRESERVE: for an ordinary path the note reads as before T308.
func TestT308TheJoinNoteForAnOrdinaryPathIsUnchanged(t *testing.T) {
	base := fourRepos(t)
	app := filepath.Join(base, "work", "app")
	want := "workspace member web (" + filepath.Join(base, "work", "web") + ") has not joined: the owner runs `jhon workspace join " + app + "` in it"
	for _, s := range Of(app).Notes {
		if s == want {
			return
		}
	}
	t.Errorf("no %q in %q", want, Of(app).Notes)
}
