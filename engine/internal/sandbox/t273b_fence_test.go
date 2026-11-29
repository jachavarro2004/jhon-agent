package sandbox

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// T273b (odd/tasks/phase2-guards.md S6, S10): one fence for every folder the
// sandbox may be opened on that is not its own. Its principle: no folder
// opens where a program started later, outside the sandbox, reads code or
// configuration: a hidden part anywhere in the path, as written or where it
// leads, the XDG homes wherever they point, a file, /, the home or above,
// and what the sandbox already kept closed.

// entries is a fake disk's Input.Entries: the names directly in dir.
func (d disk) entries(dir string) []string {
	var out []string
	for p := range d {
		if rest, ok := strings.CutPrefix(p, dir+"/"); ok && rest != "" && !strings.Contains(rest, "/") {
			out = append(out, rest)
		}
	}
	slices.Sort(out)
	return out
}

// fenceDisk is the sample machine with the owner's startup files and
// configuration, his media, his repositories and a few names nobody listed.
var fenceDisk = with(machine, disk{
	"/home/u/.bashrc": "file", "/home/u/.profile": "file", "/home/u/.zshrc": "file", "/home/u/.gitconfig": "file",
	"/home/u/.config": "dir", "/home/u/.config/fish": "dir", "/home/u/.config/autostart": "dir", "/home/u/.config/systemd": "dir",
	"/home/u/.config/systemd/user": "dir", "/home/u/.config/environment.d": "dir", "/home/u/.config/git": "dir",
	"/home/u/.local": "dir", "/home/u/.local/share": "dir", "/home/u/.local/share/systemd": "dir", "/home/u/.vim": "dir",
	"/home/u/.zzz-tool": "dir", "/home/u/.zzz-tool/x": "dir",
	"/home/u/Projects": "dir", "/home/u/Projects/.stash": "dir", "/home/u/Projects/.stash/mid": "dir",
	"/home/u/Projects/work": "dir", "/home/u/Projects/work/site": "dir", "/home/u/Projects/work/site/.git": "dir",
	"/home/u/Projects/work/site/.claude": "dir", "/home/u/Projects/work/site/src": "dir",
	"/home/u/Music": "dir", "/home/u/Music/clip": "dir", "/home/u/Music/clip/.git": "dir",
	"/mnt": "dir", "/mnt/media": "dir", "/mnt/.vault": "dir", "/mnt/.vault/x": "dir", "/home/u/vault": "-> /mnt/.vault",
	"/home/u/notes.txt": "file", "/home/u/conf": "dir", "/home/u/conf/fish": "dir", "/srv": "dir", "/data": "dir", "/data/xdg": "dir",
	"/home/u/tools": "dir", "/home/u/tools/bin": "dir", "/home/u/src": "dir", "/home/u/src/jhon": "dir",
	"/srv/jhon": "dir", "/srv/jhon/settings.toml": "file", "/srv/state": "dir", "/srv/state/jhon": "dir",
	"/home/u/.aws": "dir", "/home/u/.claude": "dir", "/home/u/.pi": "dir", "/home/u/project/.claude": "dir",
	"/home/u/.local/share/jhon/releases": "dir", "/home/u/scratch": "dir", "/home/u/.tmpx": "dir",
})

// fenced is the sample project on fenceDisk, with the owner's own files
// where JHON_SETTINGS and XDG_STATE_HOME put them, PATH and the source.
func fenced() Input {
	in := sample(fenceDisk)
	in.Entries = fenceDisk.entries
	in.Path = []string{"/home/u/tools/bin", "/usr/bin"}
	in.Protected = append(in.Protected, "/srv/jhon/settings.toml", "/srv/state/jhon", "/home/u/src/jhon")
	in.Env["XDG_CONFIG_HOME"] = "/home/u/conf"
	in.Env["XDG_STATE_HOME"] = "/data/xdg"
	return in
}

// bound is whether args bind folder writable.
func bound(args []string, folder string) bool { return index(args, "--bind", folder) >= 0 }

// closedFolders are what the fence keeps closed: what runs later, by no
// name of its own (a name nobody listed, a hidden part in the middle, an
// XDG home moved to a folder that is not hidden), and everything S10 keeps
// closed (credentials, Jhon's settings, state, modes, grants, releases and
// source, runtime homes and hook files, PATH folders, the home or above).
var closedFolders = []string{
	"/home/u/.bashrc", "/home/u/.profile", "/home/u/.zshrc", "/home/u/.gitconfig",
	"/home/u/.config/fish", "/home/u/.config/autostart", "/home/u/.config/systemd/user", "/home/u/.local/share/systemd",
	"/home/u/.config/environment.d", "/home/u/.config/git", "/home/u/.vim", "/home/u/.config", "/home/u/.local",
	"/home/u/.zzz-tool/x", "/home/u/Projects/.stash/mid", "/mnt/.vault/x",
	"/home/u/conf", "/home/u/conf/fish", "/data",
	"/home/u/notes.txt",
	"/home/u/.ssh", "/home/u/.aws", "/home/u/.config/gh",
	"/home/u/.config/jhon", "/srv/jhon/settings.toml", "/srv/state/jhon", "/home/u/.local/state/jhon",
	"/home/u/.local/share/jhon/releases", "/home/u/src/jhon",
	"/home/u/.claude", "/home/u/.pi", "/home/u/project/.claude",
	"/home/u/tools/bin",
	"/home/u", "/home", "/",
}

func TestT273bTheFenceClosesThroughAllowWriteAndAlsoWrite(t *testing.T) {
	for _, f := range closedFolders {
		in := fenced()
		in.AllowWrite = []string{f}
		if args := Args(in); bound(args, f) {
			t.Errorf("sandbox.allow_write %s is bound writable:\n%s", f, strings.Join(args, " "))
		}
		in = fenced()
		in.AlsoWrite = []string{f}
		if args := Args(in); bound(args, f) {
			t.Errorf("--also-write %s is bound writable:\n%s", f, strings.Join(args, " "))
		}
		if why := AlsoWriteProblem(in, f); why == "" {
			t.Errorf("--also-write %s: no reason to refuse it", f)
		}
		if why := OpenProblem(in, f); why == "" {
			t.Errorf("OpenProblem(%s) = \"\", want a reason", f)
		}
	}
	// A real path that is hidden behind a link that is not.
	if why := OpenProblem(fenced(), "/home/u/vault/x"); !strings.Contains(why, "the hidden part .vault (/mnt/.vault)") {
		t.Errorf("a hidden real path behind a link: %q", why)
	}
	if why := OpenProblem(fenced(), "/home/u/.zzz-tool/x"); !strings.HasPrefix(why, "its path has the hidden part .zzz-tool (/home/u/.zzz-tool): a hidden entry is where programs keep their startup files") {
		t.Errorf("a name nobody listed: %q", why)
	}
	if why := OpenProblem(fenced(), "/home/u/conf/fish"); !strings.HasPrefix(why, "it lies in $XDG_CONFIG_HOME (/home/u/conf)") {
		t.Errorf("an XDG home moved to a folder that is not hidden: %q", why)
	}
	if why := OpenProblem(fenced(), "/data"); !strings.HasPrefix(why, "it holds $XDG_STATE_HOME (/data/xdg)") {
		t.Errorf("a folder that holds a moved XDG home: %q", why)
	}
	if why := OpenProblem(fenced(), "/home/u/notes.txt"); why != "it is a file, not a folder: the sandbox opens folders only" {
		t.Errorf("a file: %q", why)
	}
}

// A folder that holds what S10 keeps closed: the owner's setting opens it
// with that path read-only inside, or stops the run (KeptProblem), as
// before; a one-line opening never does.
func TestT273bAFolderThatHoldsAKeptPath(t *testing.T) {
	in := fenced()
	in.AllowWrite = []string{"/home/u/tools"}
	args := Args(in)
	if open, ro := index(args, "--bind", "/home/u/tools"), index(args, "--ro-bind", "/home/u/tools/bin"); open < 0 || ro < open {
		t.Errorf("allow_write that holds a PATH folder: writable at %d, the PATH folder read-only at %d:\n%s", open, ro, strings.Join(args, " "))
	}
	for _, f := range []string{"/home/u/tools", "/home/u/src", "/srv/jhon", "/srv/state"} {
		in := fenced()
		in.AlsoWrite = []string{f}
		if why := AlsoWriteProblem(in, f); why == "" || bound(Args(in), f) {
			t.Errorf("--also-write %s: refused %q, bound %v", f, why, bound(Args(in), f))
		}
	}
}

// The owner's kind of folders still open: a sibling repository, a folder
// of repositories, a media folder under the home and one outside it.
func TestT273bTheOwnersFoldersStillOpen(t *testing.T) {
	for _, f := range []string{"/home/u/Projects/work/site", "/home/u/Projects/work", "/home/u/Music", "/mnt/media"} {
		in := fenced()
		in.AllowWrite = []string{f}
		if args := Args(in); !bound(args, f) {
			t.Errorf("sandbox.allow_write %s is not bound writable:\n%s", f, strings.Join(args, " "))
		}
		in = fenced()
		in.AlsoWrite = []string{f}
		if args := Args(in); !bound(args, f) {
			t.Errorf("--also-write %s is not bound writable:\n%s", f, strings.Join(args, " "))
		}
		if why := AlsoWriteProblem(in, f); why != "" {
			t.Errorf("--also-write %s refused: %s", f, why)
		}
	}
}

// Inside an opened folder the runtimes' files of a repository top there
// (the folder, or a folder directly in it) stay read-only; a one-line
// opening keeps its git folder read-only too, while the owner's setting
// leaves it writable (he delivers there).
func TestT273bInsideAnOpenedFolder(t *testing.T) {
	in := fenced()
	in.AllowWrite = []string{"/home/u/Projects/work"}
	args := Args(in)
	if index(args, "--ro-bind", "/home/u/Projects/work/site/.claude") < 0 {
		t.Errorf("a repository's .claude in an allow_write folder is writable:\n%s", strings.Join(args, " "))
	}
	if index(args, "--ro-bind", "/home/u/Projects/work/site/.git") >= 0 {
		t.Errorf("an allow_write repository's .git is read-only:\n%s", strings.Join(args, " "))
	}
	in = fenced()
	in.AlsoWrite = []string{"/home/u/Music", "/home/u/Projects/work/site"}
	args = Args(in)
	for _, ro := range []string{"/home/u/Music/clip/.git", "/home/u/Projects/work/site/.git", "/home/u/Projects/work/site/.claude"} {
		if index(args, "--ro-bind", ro) < 0 {
			t.Errorf("%s is not read-only in a one-line opening:\n%s", ro, strings.Join(args, " "))
		}
	}
	if got := Refusal(in, "/home/u/Music/clip/.git/config", nil); !strings.Contains(got, "it is in /home/u/Music/clip/.git, the git folder of a repository that a folder opened for this one line (--also-write) holds") {
		t.Errorf("the note on its git folder: %s", got)
	}
}

// A $TMPDIR outside /tmp and /var/tmp opens only through the fence.
func TestT273bAnOutsideTMPDIRGoesThroughTheFence(t *testing.T) {
	in := fenced()
	in.Env["TMPDIR"] = "/home/u/.tmpx"
	in.Tmp = []string{"/tmp", "/home/u/.tmpx"}
	args := strings.Join(Args(in), " ")
	if strings.Contains(args, "--bind /home/u/.tmpx") || !strings.Contains(args, "--setenv TMPDIR /tmp") {
		t.Errorf("a hidden $TMPDIR is opened:\n%s", args)
	}
	in.Env["TMPDIR"] = "/home/u/scratch"
	in.Tmp = []string{"/tmp", "/home/u/scratch"}
	if args := Args(in); !bound(args, "/home/u/scratch") {
		t.Errorf("a $TMPDIR the fence lets open is not bound:\n%s", strings.Join(args, " "))
	}
}

// An existing sandbox.allow_write folder the fence refuses is never silent:
// named with why (status and doctor read ClosedAllowWrite), and the note on
// a write that hits it names it; a missing one is not made, with the same
// reason.
func TestT273bAClosedAllowWriteFolderIsSaid(t *testing.T) {
	in := fenced()
	in.AllowWrite = []string{"/home/u/.config/fish", "/home/u/Music", "/home/u/.zzz-new/a"}
	got := ClosedAllowWrite(in)
	if len(got) != 1 || got[0].Folder != "/home/u/.config/fish" || !strings.HasPrefix(got[0].Why, "its path has the hidden part .config") {
		t.Errorf("ClosedAllowWrite = %+v", got)
	}
	if line := got[0].Line(); !strings.HasPrefix(line, "sandbox.allow_write names /home/u/.config/fish, which the sandbox does not open: its path has the hidden part .config") {
		t.Errorf("Line = %s", line)
	}
	note := Refusal(in, "/home/u/.config/fish/config.fish", nil)
	if !strings.Contains(note, "; sandbox.allow_write names /home/u/.config/fish, which the sandbox does not open: its path has the hidden part .config") {
		t.Errorf("the refused-write note: %s", note)
	}
	missing := MissingAllowWrite(in)
	if len(missing) != 1 || missing[0].Create || !strings.HasPrefix(missing[0].Why, "its path has the hidden part .zzz-new") {
		t.Errorf("MissingAllowWrite = %s", show(missing))
	}
	if !bound(Args(in), "/home/u/Music") {
		t.Errorf("the other folder is not bound")
	}
}

// --also-write opens only a folder that exists.
func TestT273bAlsoWriteOpensOnlyAFolderThatExists(t *testing.T) {
	in := fenced()
	for f, want := range map[string]string{
		"/home/u/Music/new":   "it does not exist, and --also-write opens only a folder that exists",
		"/home/u/Music/../x":  "it does not exist, and --also-write opens only a folder that exists",
		"relative":            "it is not an absolute path",
		filepath.Join("/mnt"): "",
	} {
		if got := AlsoWriteProblem(in, f); got != want {
			t.Errorf("AlsoWriteProblem(%s) = %q, want %q", f, got, want)
		}
	}
}

// B1 (the adversarial round), as corrected: the sandbox does not create
// and remove entries in the owner's repositories on each command. A
// repository top that is itself the opened folder takes an empty
// read-only folder for a missing .claude or .pi: left in place for a
// sandbox.allow_write folder, as the project root's; made for the run and
// removed again for --also-write (MadeMountPoints). A top directly inside
// an opened folder takes none; an existing entry there is read-only. A
// missing .mcp.json is not bound, as at the project root.
func TestT273bAMissingRuntimeFolderInAnOpenedTopIsReadOnly(t *testing.T) {
	tmpfs := func(joined, p string) bool {
		return strings.Contains(joined, "--tmpfs "+p+" ") && strings.Contains(joined, "--remount-ro "+p)
	}
	// Depth 0, --also-write: made for the run.
	in := fenced()
	in.AlsoWrite = []string{"/home/u/Music/clip"}
	joined := strings.Join(Args(in), " ")
	for _, p := range []string{"/home/u/Music/clip/.claude", "/home/u/Music/clip/.pi"} {
		if !tmpfs(joined, p) {
			t.Errorf("--also-write top: %s is not an empty read-only folder:\n%s", p, joined)
		}
	}
	if strings.Contains(joined, "/home/u/Music/clip/.mcp.json") {
		t.Errorf("a missing .mcp.json is mounted:\n%s", joined)
	}
	made := MadeMountPoints(in)
	slices.Sort(made)
	if want := []string{"/home/u/Music/clip/.claude", "/home/u/Music/clip/.pi"}; !slices.Equal(made, want) {
		t.Errorf("MadeMountPoints = %v, want %v", made, want)
	}
	// A run that cannot remove them again (it replaces itself with
	// bubblewrap on a terminal) makes none.
	in.NoMadeMounts = true
	if joined := strings.Join(Args(in), " "); tmpfs(joined, "/home/u/Music/clip/.pi") || len(MadeMountPoints(in)) != 0 {
		t.Errorf("with NoMadeMounts a mount point is made:\n%s", joined)
	}
	// Depth 0, sandbox.allow_write: an empty read-only folder left in
	// place, never removed (no MadeMountPoints), on a terminal too.
	in = fenced()
	in.AllowWrite = []string{"/home/u/Projects/work/site"}
	in.NoMadeMounts = true
	if joined := strings.Join(Args(in), " "); !tmpfs(joined, "/home/u/Projects/work/site/.pi") || len(MadeMountPoints(in)) != 0 {
		t.Errorf("allow_write top: %v made, args:\n%s", MadeMountPoints(in), joined)
	}
	// Depth 1, both routes: an existing entry read-only, a missing one
	// takes nothing.
	in = fenced()
	in.AlsoWrite = []string{"/home/u/Music"}
	in.AllowWrite = []string{"/home/u/Projects/work"}
	args := Args(in)
	joined = strings.Join(args, " ")
	if index(args, "--ro-bind", "/home/u/Projects/work/site/.claude") < 0 {
		t.Errorf("an existing .claude is not read-only:\n%s", joined)
	}
	for _, p := range []string{"/home/u/Music/clip/.claude", "/home/u/Music/clip/.pi", "/home/u/Projects/work/site/.pi"} {
		if strings.Contains(joined, p) {
			t.Errorf("depth 1: %s is mounted:\n%s", p, joined)
		}
	}
	if index(args, "--ro-bind", "/home/u/Music/clip/.git") < 0 {
		t.Errorf("depth 1, --also-write: its .git is not read-only:\n%s", joined)
	}
	if made := MadeMountPoints(in); len(made) != 0 {
		t.Errorf("depth 1: MadeMountPoints = %v", made)
	}
	// A linked worktree (its .git a file) takes none, as the project's other
	// worktrees take none: it would be pinned, and git worktree remove fail.
	wt := with(fenceDisk, disk{"/home/u/Music/wt": "dir", "/home/u/Music/wt/.git": "file"})
	linked := fenced()
	linked.Stat, linked.Entries, linked.AlsoWrite = wt.stat, wt.entries, []string{"/home/u/Music/wt"}
	if got := MadeMountPoints(linked); len(got) != 0 {
		t.Errorf("MadeMountPoints with a linked worktree = %v", got)
	}
}

// S9: a run asks the fence once per folder (fenceMemo) and reads the tops
// once; every answer is the one asked anew, for the whole table above, and
// so are the arguments and the mount points a run makes (MadeMountPoints
// reads no layout: it names exactly the layout's).
func TestT273bTheFenceAnswersOnceAndTheSame(t *testing.T) {
	folders := slices.Concat(closedFolders, []string{"/home/u/Projects/work/site", "/home/u/Projects/work", "/home/u/Music", "/home/u/Music/clip", "/mnt/media", "/home/u/tools", "/home/u/src", "/srv/jhon", "/home/u/vault/x", "/home/u/Music/new", "relative"})
	for _, f := range folders {
		plain, kept := fenced(), fenced()
		kept.memo = newFenceMemo()
		for range 2 {
			if got, want := OpenProblem(kept, f), openProblem(plain, f); got != want {
				t.Errorf("OpenProblem(%s) with the memo %q, without %q", f, got, want)
			}
			if got, want := AlsoWriteProblem(kept, f), alsoWriteProblem(plain, f); got != want {
				t.Errorf("AlsoWriteProblem(%s) with the memo %q, without %q", f, got, want)
			}
		}
	}
	for _, c := range []struct{ allow, also []string }{
		{nil, nil}, {[]string{"/home/u/Projects/work"}, nil}, {[]string{"/home/u/Projects/work/site"}, []string{"/home/u/Music/clip"}},
		{nil, []string{"/home/u/Music", "/home/u/Projects/work/site"}}, {closedFolders, closedFolders},
	} {
		plain, kept := fenced(), fenced()
		kept.memo = newFenceMemo()
		plain.AllowWrite, plain.AlsoWrite, kept.AllowWrite, kept.AlsoWrite = c.allow, c.also, c.allow, c.also
		for range 2 {
			if got, want := strings.Join(Args(kept), " "), strings.Join(Args(plain), " "); got != want {
				t.Errorf("%v %v: Args with the memo\n%s\nwithout\n%s", c.allow, c.also, got, want)
			}
		}
		mounts, _ := layout(plain, true)
		var want []string
		for _, m := range mounts {
			if m.made {
				want = append(want, m.path)
			}
		}
		got := MadeMountPoints(kept)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%v %v: MadeMountPoints %v, the layout makes %v", c.allow, c.also, got, want)
		}
	}
}

// B1 (a): the fence's principle applies to the target too: a write whose
// target has a hidden part below the folder that would open opens nothing.
func TestT273bAHiddenTargetOpensNothing(t *testing.T) {
	in := fenced()
	for target, want := range map[string]string{
		"/home/u/Music/clip/.pi/extensions/e.ts":   "",
		"/home/u/Music/clip/.claude/settings.json": "",
		"/home/u/Music/clip/.mcp.json":             "",
		"/home/u/Music/.zzz-rc":                    "",
		"/home/u/Music/.bashrc":                    "",
		"/home/u/Music/new/a.txt":                  "/home/u/Music",
		"/home/u/Music/clip/README.md":             "/home/u/Music/clip",
	} {
		if got, why := OpeningFor(in, target); got != want || want == "" && !strings.Contains(why, "hidden part") {
			t.Errorf("OpeningFor(%s) = %q, %q; want %q", target, got, why, want)
		}
	}
}

// A folder the user cannot write outside the sandbox (/etc) is no folder
// for --also-write.
func TestT273bAlsoWriteRefusesAFolderTheUserCannotWrite(t *testing.T) {
	in := fenced()
	in.UserWrites = func(p string) bool { return p != "/mnt/media" }
	if why := AlsoWriteProblem(in, "/mnt/media"); why != "the user cannot write /mnt/media outside the sandbox either" {
		t.Errorf("AlsoWriteProblem = %q", why)
	}
}
