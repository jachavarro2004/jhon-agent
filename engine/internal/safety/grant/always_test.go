package grant

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
)

// GrantAlways refuses destroy, publish and deploy whoever calls it, saying
// what is offered instead, and writes nothing; Always ignores a record of
// one made by hand.
func TestAlwaysNeverForDestroyPublishDeploy(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	for _, cls := range NeverAlways {
		_, err := GrantAlways(root, cls, "")
		want := cls + " is never granted always (the owner's rule: destroy, publish and deploy are asked each time): answer its ask once, or grant it for a while with `jhon grant " + cls + " --for 30m`"
		if err == nil || err.Error() != want {
			t.Errorf("GrantAlways(%s) = %v; want %q", cls, err, want)
		}
		if _, err := os.Stat(AlwaysDir()); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("a refused always wrote %s: %v", AlwaysDir(), err)
		}
	}
	if err := os.MkdirAll(AlwaysDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, cls := range NeverAlways {
		forged := `{"class":"` + cls + `","root":"` + root + `","granted_at":"x","expires_at":"` + Forever + `","scope":"always"}`
		if err := os.WriteFile(AlwaysFile(root, cls, ""), []byte(forged), 0o600); err != nil {
			t.Fatal(err)
		}
		if Always(root, cls) {
			t.Errorf("a hand-made always of %s grants it", cls)
		}
	}
	if got := AlwaysRecords(); len(got) != 0 {
		t.Errorf("AlwaysRecords lists hand-made records of classes never always: %+v", got)
	}
}

// The store is read and written without following a link: an always
// folder that is a link is refused, and a record that is a link, or a
// copy under another record's name, grants nothing.
func TestAlwaysStoreFollowsNoLink(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root, elsewhere := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, AlwaysDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantAlways(root, "push", ""); err == nil || !strings.Contains(err.Error(), "is not a folder (a link is none)") {
		t.Errorf("GrantAlways through a linked folder: %v", err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("GrantAlways wrote through the link: %v", entries)
	}
	if err := os.Remove(AlwaysDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantAlways(root, "push", ""); err != nil || !Always(root, "push") {
		t.Fatalf("GrantAlways: %v, live %v", err, Always(root, "push"))
	}
	// A link as the record file grants nothing.
	real := filepath.Join(elsewhere, "push.json")
	data, err := os.ReadFile(AlwaysFile(root, "push", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(AlwaysFile(root, "push", "")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, AlwaysFile(root, "push", "")); err != nil {
		t.Fatal(err)
	}
	if Always(root, "push") {
		t.Error("a record that is a link grants push")
	}
	// A valid record copied under another class's name grants nothing.
	if err := os.WriteFile(AlwaysFile(root, "remote", ""), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if Always(root, "remote") {
		t.Error("push's record under remote's name grants remote")
	}
}

// An always grant is the project's and its class's: no other project, no
// other class, and outside-write only per folder, below it, by real path.
func TestAlwaysScope(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	fenceOpen(t)
	root, other, out := t.TempDir(), t.TempDir(), t.TempDir()
	if _, err := GrantAlways(root, "push", ""); err != nil {
		t.Fatal(err)
	}
	if !Always(root, "push") || Always(other, "push") || Always(root, "gh-write") || Always("", "push") {
		t.Error("push always covers more or less than push in its project")
	}
	if _, err := GrantAlways(root, "outside-write", ""); err == nil {
		t.Error("outside-write always with no folder was written")
	}
	if _, err := GrantAlways(root, "push", out); err == nil {
		t.Error("push always with a folder was written")
	}
	if _, err := GrantAlways(root, "outside-write", "/"); err == nil {
		t.Error("outside-write always of / was written")
	}
	sub := filepath.Join(out, "a", "b")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantAlways(root, "outside-write", filepath.Join(out, "a")); err != nil {
		t.Fatal(err)
	}
	realA, _ := filepath.EvalSymlinks(filepath.Join(out, "a"))
	if got := AlwaysCoversWrite(root, filepath.Join(sub, "f.txt")); got != realA {
		t.Errorf("AlwaysCoversWrite below the folder = %q; want %q", got, realA)
	}
	if AlwaysCoversWrite(root, filepath.Join(out, "f.txt")) != "" || AlwaysCoversWrite(other, filepath.Join(sub, "f.txt")) != "" {
		t.Error("outside-write always covers a write beside its folder, or from another project")
	}
	if Always(root, "outside-write") {
		t.Error("a folder's outside-write always covers the class")
	}
	if err := RevokeAlways(root, "outside-write", filepath.Join(out, "a")); err != nil || AlwaysCoversWrite(root, filepath.Join(sub, "f.txt")) != "" {
		t.Errorf("RevokeAlways: %v, still covered: %q", err, AlwaysCoversWrite(root, filepath.Join(sub, "f.txt")))
	}
}

// fenceOpen stands in for the sandbox's fence, which the cli sets, as one
// that opens every folder: the hard line of grant's own still holds.
func fenceOpen(t *testing.T) {
	saved := AlwaysFence
	AlwaysFence = func(string) string { return "" }
	t.Cleanup(func() { AlwaysFence = saved })
}

// The hard line (S10): no outside-write always for /, a system folder,
// another user's home or jhon's state, whatever the fence says; with no
// fence, none at all; and what the fence refuses stays refused. Each
// refusal says why and what is offered instead.
func TestAlwaysFolderHoldsTheHardLine(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	ok := t.TempDir()
	saved := AlwaysFence
	t.Cleanup(func() { AlwaysFence = saved })
	AlwaysFence = nil
	if _, err := AlwaysFolder(ok); err == nil || !strings.HasSuffix(err.Error(), "takes no outside-write always: no fence of the sandbox judges it in this program; answer its ask once or for this session instead") {
		t.Errorf("no fence: %v", err)
	}
	AlwaysFence = func(f string) string {
		if filepath.Base(f) == "closed" {
			return "the fence closes it"
		}
		return ""
	}
	if _, err := AlwaysFolder(ok); err != nil {
		t.Errorf("an ordinary folder: %v", err)
	}
	closed := filepath.Join(ok, "closed")
	if err := os.Mkdir(closed, 0o700); err != nil {
		t.Fatal(err)
	}
	for dir, why := range map[string]string{
		"/":                             "it is /",
		os.Getenv("HOME"):               "it is the home folder (" + os.Getenv("HOME") + ")",
		filepath.Dir(os.Getenv("HOME")): "it holds the home folder (" + os.Getenv("HOME") + ")",
		"/etc":                          "it is a system folder (/etc) or inside it",
		"/usr/lib":                      "it is a system folder (/usr) or inside it",
		"/var":                          "it is a system folder (/var) or inside it",
		"/proc":                         "it is a system folder (/proc) or inside it",
		"/run":                          "it is a system folder (/run) or inside it",
		closed:                          "the fence closes it",
	} {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		_, err := AlwaysFolder(dir)
		if want := dir + " takes no outside-write always: " + why + "; answer its ask once or for this session instead"; err == nil || err.Error() != want {
			t.Errorf("AlwaysFolder(%s) = %v; want %q", dir, err, want)
		}
	}
	// /var/tmp is no system folder for this rule. Where the test's own home is under it (`jhon sync`
	// keeps Go's temporary folder there), it holds the home folder, and that is the refusal.
	if _, err := os.Stat("/var/tmp"); err == nil {
		_, err := AlwaysFolder("/var/tmp")
		home := os.Getenv("HOME")
		if rel, rerr := filepath.Rel("/var/tmp", home); rerr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			if want := "/var/tmp takes no outside-write always: it holds the home folder (" + home + "); answer its ask once or for this session instead"; err == nil || err.Error() != want {
				t.Errorf("AlwaysFolder(/var/tmp) with the home under it = %v; want %q", err, want)
			}
		} else if err != nil {
			t.Errorf("/var/tmp: %v", err)
		}
	}
}

// PRESERVE: the history keeps a grant for a while and an always grant of
// the same class and root apart: revoking one ends neither the other's
// record nor its history entry; Records and List keep the grants for a
// while as before and say always apart.
func TestAlwaysAndAGrantForAWhileAreApart(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	live := isodate.Format(time.Now().Add(time.Hour))
	if err := Write(Record{"push", root, isodate.Format(time.Now()), live}); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantAlways(root, "push", ""); err != nil {
		t.Fatal(err)
	}
	if err := Revoke(root, "push"); err != nil {
		t.Fatal(err)
	}
	if Live(root, "push") || !Always(root, "push") {
		t.Fatalf("after revoking the grant for a while: live %v, always %v", Live(root, "push"), Always(root, "push"))
	}
	// The history reads both files, each grant by its scope (the always
	// one in its own file, beside the grants', A3).
	scoped := func(h []AlwaysRecord, scope string) []AlwaysRecord {
		var out []AlwaysRecord
		for _, r := range h {
			if r.Scope == scope {
				out = append(out, r)
			}
		}
		return out
	}
	h := History()
	if a, w := scoped(h, ScopeAlways), scoped(h, ""); len(h) != 2 || len(w) != 1 || w[0].ExpiresAt == live || len(a) != 1 || a[0].ExpiresAt != Forever {
		t.Errorf("History() = %+v", h)
	}
	if data, err := os.ReadFile(HistoryFile()); err != nil || strings.Contains(string(data), ScopeAlways) {
		t.Errorf("the grants' history holds an always line, which an older jhon reads as a grant: %q %v", data, err)
	}
	if err := Write(Record{"push", root, isodate.Format(time.Now()), live}); err != nil {
		t.Fatal(err)
	}
	if err := RevokeAlways(root, "push", ""); err != nil {
		t.Fatal(err)
	}
	if !Live(root, "push") || Always(root, "push") {
		t.Fatalf("after revoking always: live %v, always %v", Live(root, "push"), Always(root, "push"))
	}
	h = History()
	if a, w := scoped(h, ScopeAlways), scoped(h, ""); len(h) != 3 || len(w) != 2 || w[1].ExpiresAt != live || len(a) != 1 || a[0].ExpiresAt == Forever {
		t.Errorf("History() after revoking always = %+v", h)
	}
	if recs := Records(); len(recs) != 1 || recs[0].ExpiresAt != live || !recs[0].Live {
		t.Errorf("Records() = %+v", recs)
	}
	if got := strings.Join(List(), "\n"); got != "push           "+root+"  live until "+live {
		t.Errorf("List() = %q", got)
	}
}

// A3 and A2: the store is beside the grants (no released jhon reads it),
// and its one reader decides what the guards honour and what is listed:
// a hand-made record of a folder the hard line covers (/etc, the home,
// jhon's state) grants nothing and is not listed. A write's target is
// judged apart from the folder: a hidden folder below a granted one is
// covered (the owner's always names the folder and what is in it), a link
// out of it to a place of the hard line is not. The project's own folders,
// and a folder that holds one, take no always.
func TestAlwaysStoreBesideTheGrantsAndItsOneReader(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	fenceOpen(t)
	if AlwaysDir() != filepath.Join(filepath.Dir(Dir()), "always") {
		t.Fatalf("AlwaysDir() = %s", AlwaysDir())
	}
	proj, out := t.TempDir(), t.TempDir()
	media := filepath.Join(out, "media")
	if err := os.MkdirAll(filepath.Join(media, ".config", "fish"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantAlways(proj, "outside-write", media); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(Dir()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an always grant wrote the grants' folder, which an older jhon reads: %v", err)
	}
	for _, f := range []string{"/etc", os.Getenv("HOME"), filepath.Dir(Dir())} {
		forged := `{"class":"outside-write","root":"` + proj + `","granted_at":"x","expires_at":"` + Forever + `","scope":"always","folder":"` + f + `"}`
		if err := os.WriteFile(AlwaysFile(proj, "outside-write", f), []byte(forged), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := AlwaysCoversWrite(proj, filepath.Join(f, "x")); got != "" {
			t.Errorf("a hand-made always of %s covers a write there: %s", f, got)
		}
	}
	realMedia, _ := filepath.EvalSymlinks(media)
	if recs := AlwaysRecords(); len(recs) != 1 || recs[0].Folder != realMedia {
		t.Errorf("AlwaysRecords() = %+v; want the media folder's alone", recs)
	}
	if got := List(); len(got) != 1 || !strings.Contains(got[0], "writes in "+realMedia) {
		t.Errorf("List() = %q", got)
	}
	if got := AlwaysCoversWrite(proj, filepath.Join(media, ".config", "fish", "config.fish")); got != realMedia {
		t.Errorf("a hidden folder below the granted one: covered by %q, want %q", got, realMedia)
	}
	if err := os.Symlink("/run", filepath.Join(media, "run")); err != nil {
		t.Fatal(err)
	}
	if got := AlwaysCoversWrite(proj, filepath.Join(media, "run", "x.sock")); got != "" {
		t.Errorf("a link out of the folder into /run is covered by %q", got)
	}
	sub := filepath.Join(proj, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{proj, sub, filepath.Dir(proj)} {
		if _, err := AlwaysFolderFor(proj, f); err == nil {
			t.Errorf("AlwaysFolderFor(the project, %s) admits it", f)
		}
	}
}
