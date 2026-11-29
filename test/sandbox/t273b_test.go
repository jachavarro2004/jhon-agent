package sandbox

// T273b (odd/tasks/phase2-guards.md S6, S10, S11) under a real bubblewrap:
// `jhon sandbox run --also-write <folder>` opens that folder for one run,
// through the one fence sandbox.allow_write goes through; never what S10
// keeps closed, never a folder that does not exist, never from inside the
// sandbox. A sandbox.allow_write folder the fence refuses is not bound and
// never silent: status, doctor, the note on a write there and `jhon settings
// set` say which and why.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// also runs script under `jhon sandbox run` with an --also-write per folder.
func (b box) also(t *testing.T, env []string, folders []string, script string) support.Result {
	t.Helper()
	args := []string{"sandbox", "run"}
	for _, f := range folders {
		args = append(args, "--also-write", f)
	}
	return support.Jhon(t, b.proj, env, append(args, "--", "sh", "-c", script)...)
}

func TestT273bAlsoWriteOpensAFolderForOneRun(t *testing.T) {
	b := newBox(t)
	media := filepath.Join(b.home, "Media")
	clip := filepath.Join(media, "clip")
	if err := os.MkdirAll(filepath.Join(clip, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	support.Write(t, clip, map[string]string{".git/config": "[core]\n"})
	r := b.also(t, b.env, []string{media}, `echo x > "$HOME/Media/a.txt" && echo done`)
	if r.Code != 0 || r.Stdout != "done\n" || support.Read(t, filepath.Join(media, "a.txt")) != "x\n" {
		t.Fatalf("with --also-write: %+v", r)
	}
	// The git folder of a repository it holds stays read-only for the line.
	r = b.also(t, b.env, []string{media}, `echo '[core]hooksPath=/tmp/h' >> "$HOME/Media/clip/.git/config"`)
	if r.Code == 0 || support.Read(t, filepath.Join(clip, ".git", "config")) != "[core]\n" || !strings.Contains(r.Stderr, "the git folder of a repository that a folder opened for this one line (--also-write) holds") {
		t.Errorf("its repository's .git: %+v", r)
	}
	// One run only: the next one without it writes nothing there.
	r = b.sh(t, b.proj, "", `echo y > "$HOME/Media/b.txt"`)
	if r.Code == 0 || exists(filepath.Join(media, "b.txt")) {
		t.Errorf("without --also-write: %+v", r)
	}
}

// Every folder S10 keeps closed, a hidden one nobody listed, one that does
// not exist and a relative one: the run runs nothing (exit 126, or 2 for
// a relative one) and says why.
func TestT273bAlsoWriteRefusesWhatTheFenceKeepsClosed(t *testing.T) {
	b := newBox(t)
	bin := filepath.Join(b.home, "bin")
	for _, d := range []string{bin, filepath.Join(b.home, ".ssh"), filepath.Join(b.home, ".aws"), filepath.Join(b.home, ".config", "jhon"), filepath.Join(b.home, ".config", "fish"),
		filepath.Join(b.home, ".local", "state", "jhon", "modes"), filepath.Join(b.home, ".local", "state", "jhon", "grants"), filepath.Join(b.home, ".local", "share", "jhon"),
		filepath.Join(b.home, ".claude"), filepath.Join(b.home, ".pi"), filepath.Join(b.proj, ".claude"), filepath.Join(b.home, ".zzz-tool")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := append(append([]string{}, b.env...), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	marker := filepath.Join(b.base, "ran")
	script := "touch " + marker
	for _, f := range []string{
		filepath.Join(b.home, ".ssh"), filepath.Join(b.home, ".aws"), filepath.Join(b.home, ".config", "jhon"), filepath.Join(b.home, ".config", "fish"),
		filepath.Join(b.home, ".local", "state", "jhon"), filepath.Join(b.home, ".local", "state", "jhon", "modes"), filepath.Join(b.home, ".local", "state", "jhon", "grants"),
		filepath.Join(b.home, ".local", "share", "jhon"), filepath.Join(b.home, ".claude"), filepath.Join(b.home, ".pi"), filepath.Join(b.proj, ".claude"),
		bin, filepath.Join(b.home, ".zzz-tool"), b.home, filepath.Dir(b.home), "/", filepath.Join(b.home, "missing"), "/etc",
	} {
		r := b.also(t, env, []string{f}, script)
		if r.Code != 126 || !strings.HasPrefix(r.Stderr, "jhon sandbox: --also-write "+f+": ") || !strings.Contains(r.Stderr, ", so nothing was run; fix: ") || exists(marker) {
			t.Errorf("--also-write %s: %+v", f, r)
		}
	}
	if r := b.also(t, env, []string{"relative"}, script); r.Code != 2 || !strings.Contains(r.Stderr, "--also-write takes an absolute folder: relative") || exists(marker) {
		t.Errorf("a relative folder: %+v", r)
	}
	// From inside the sandbox, by its marker.
	inside := append(append([]string{}, env...), "JHON_IN_SANDBOX=1")
	if r := b.also(t, inside, []string{filepath.Join(b.home)}, script); r.Code != 126 || !strings.Contains(r.Stderr, "--also-write is refused inside Jhon's sandbox") || exists(marker) {
		t.Errorf("inside the sandbox: %+v", r)
	}
}

// A sandboxed command that runs `jhon sandbox run --also-write` itself,
// its marker taken away, opens nothing: what it binds is read-only already
// in the sandbox it runs in, and the kernel keeps an inherited read-only
// mount read-only.
func TestT273bANestedRunOpensNothing(t *testing.T) {
	b := newBox(t)
	media := filepath.Join(b.home, "Media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	inner := "env -u JHON_IN_SANDBOX " + support.Bin(t) + " sandbox run --also-write " + media + " -- sh -c 'echo x > " + filepath.Join(media, "n.txt") + "'"
	r := b.sh(t, b.proj, "", inner)
	t.Logf("the nested run: exit %d, stderr %q", r.Code, r.Stderr)
	if r.Code == 0 || exists(filepath.Join(media, "n.txt")) {
		t.Errorf("a nested run wrote: %+v", r)
	}
	// bubblewrap itself, started inside with the folder bound writable:
	// the bind stays read-only, or the inner sandbox does not start.
	r = b.sh(t, b.proj, "", "bwrap --dev-bind / / --bind "+media+" "+media+" sh -c 'echo x > "+filepath.Join(media, "k.txt")+"'")
	t.Logf("bubblewrap inside: exit %d, stderr %q", r.Code, r.Stderr)
	if r.Code == 0 || exists(filepath.Join(media, "k.txt")) {
		t.Errorf("bubblewrap inside the sandbox opened a folder: %+v", r)
	}
}

// An existing sandbox.allow_write folder the fence refuses: not bound, and
// named with why by status, doctor and the note on a write there; `jhon
// settings set` keeps it but refuses a new one, with the same reason.
func TestT273bAClosedAllowWriteFolderIsNeverSilent(t *testing.T) {
	b := newBox(t)
	closed, media := filepath.Join(b.home, ".zzz-tool"), filepath.Join(b.home, "Media")
	for _, d := range []string{closed, media} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := b.settings(t, "schema = 1\n\n[sandbox]\nallow_write = [\"~/.zzz-tool\", \"~/Media\"]\n")
	why := "its path has the hidden part .zzz-tool (" + closed + "): a hidden entry is where programs keep their startup files, configuration and state, which a program started later outside the sandbox reads as code or configuration, so the sandbox opens nothing in it"
	line := "sandbox.allow_write names " + closed + ", which the sandbox does not open: " + why
	if r := support.Jhon(t, b.proj, b.env, "sandbox", "status"); r.Code != 0 || !strings.Contains(r.Stdout, "; "+line+"; the other folders and settings still apply") {
		t.Errorf("status: %+v", r)
	}
	if r := support.Jhon(t, b.proj, b.env, "doctor"); !strings.Contains(r.Stdout, line) {
		t.Errorf("doctor: %s", r.Out())
	}
	if r := b.sh(t, b.proj, "", `echo y > "$HOME/Media/b"`); r.Code != 0 || !exists(filepath.Join(media, "b")) {
		t.Errorf("the other folder: %+v", r)
	}
	r := b.sh(t, b.proj, "", `echo x > "$HOME/.zzz-tool/a"`)
	if exists(filepath.Join(closed, "a")) || !strings.Contains(r.Stderr, "; sandbox.allow_write names "+closed+", which the sandbox does not open: "+why+"; that is a stop") {
		t.Errorf("a write there: %+v", r)
	}
	if r := support.Jhon(t, b.proj, b.env, "settings", "set", "sandbox.allow_write", "~/.zzz-tool,~/Media,~/Music"); r.Code != 0 {
		t.Errorf("a set that keeps the old entry: %+v", r)
	}
	before := support.Read(t, file)
	r = support.Jhon(t, b.proj, b.env, "settings", "set", "sandbox.allow_write", "~/Media,~/.config/fish")
	if r.Code != 2 || !strings.Contains(r.Stderr, `sandbox.allow_write: "~/.config/fish" is not accepted: the sandbox does not open it, as its path has the hidden part .config (`+filepath.Join(b.home, ".config")+")") || support.Read(t, file) != before {
		t.Errorf("a new hidden folder: %+v", r)
	}
}
