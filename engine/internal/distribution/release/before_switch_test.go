package release

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// T345: sync's notice of the guards' changed verdicts runs once a release
// passed its preflight and before current is switched to it; it decides
// nothing, and a release that fails the preflight never reaches it.
func TestBeforeSwitchRunsAfterThePreflightAndBeforeTheSwitch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake release is a shell script")
	}
	share := t.TempDir()
	log := filepath.Join(t.TempDir(), "log")
	release := func(commit, preflight string) string {
		dir := filepath.Join(share, "releases", commit)
		script := "#!/bin/sh\necho \"$2\" >> '" + log + "'\n[ \"$2\" = --preflight ] && exit " + preflight + "\nexit 0\n"
		if err := os.MkdirAll(filepath.Join(dir, "build"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, Binary), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	old, next, bad := release("a", "0"), release("b", "0"), release("c", "1")
	current := filepath.Join(share, "current")
	if err := os.Symlink(old, current); err != nil {
		t.Fatal(err)
	}
	defer func(f func(string, string, *Out)) { BeforeSwitch = f }(BeforeSwitch)
	BeforeSwitch = func(cur, rel string, o *Out) {
		target, _ := os.Readlink(cur)
		f, _ := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0o644)
		f.WriteString("before-switch " + filepath.Base(target) + " -> " + filepath.Base(rel) + "\n")
		f.Close()
		o.W.Write([]byte("  guards: notice\n"))
	}
	var w, e bytes.Buffer
	o := &Out{W: &w, E: &e}
	r := Roots{Share: share, Source: t.TempDir()}
	if code, ok := activate(r, o, "b", next, false, false, nil); code != 0 || !ok {
		t.Fatalf("activate b: %d %v %s", code, ok, e.String())
	}
	if code, ok := activate(r, o, "c", bad, false, false, nil); code != 1 || ok {
		t.Fatalf("activate c: %d %v", code, ok)
	}
	b, _ := os.ReadFile(log)
	if got, want := string(b), "--preflight\nbefore-switch a -> b\n--install\n--preflight\n"; got != want {
		t.Errorf("order:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(w.String(), "  guards: notice\n  ok    current -> ") {
		t.Errorf("the notice is not before the switch's line:\n%s", w.String())
	}
	if target, _ := os.Readlink(current); target != next {
		t.Errorf("current -> %s, want %s", target, next)
	}
}

func TestActivationClaudeMarkdownSafety(t *testing.T) {
	for _, tc := range []struct {
		name, kind, link           string
		disabled, replaced, refuse bool
	}{
		{name: "directory before preflight", kind: "directory", refuse: true},
		{name: "FIFO before preflight", kind: "fifo", refuse: true},
		{name: "final link to FIFO before preflight", kind: "fifo", link: "file", refuse: true},
		{name: "linked parent to directory before preflight", kind: "directory", link: "parent", refuse: true},
		{name: "FIFO introduced by preflight is refused during capture", kind: "fifo", replaced: true, refuse: true},
		{name: "leaf symlink cycle retains capture diagnostic", kind: "loop", refuse: true},
		{name: "parent symlink cycle retains capture diagnostic", kind: "parent-loop", refuse: true},
		{name: "overlong symlink chain to FIFO does not reach preflight", kind: "long-chain", refuse: true},
		{name: "disabled runtime ignores FIFO", kind: "fifo", disabled: true},
		{name: "regular file without markers", kind: "regular"},
		{name: "hardlinked file without markers", kind: "regular", link: "hard"},
		{name: "absent file", kind: "missing"},
		{name: "dangling link", kind: "missing", link: "file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
			t.Setenv("PATH", "/usr/bin:/bin")
			settings := filepath.Join(home, "settings.toml")
			t.Setenv("JHON_SETTINGS", settings)
			runtimes := "[runtimes]\nclaude_code = true\npi = false\n"
			if tc.disabled {
				runtimes = "[runtimes]\nclaude_code = false\npi = true\n"
			}
			must(t, os.WriteFile(settings, []byte(runtimes), 0o600))
			md := filepath.Join(home, ".claude", "CLAUDE.md")
			target, linkPath, linkText := md, "", ""
			switch tc.link {
			case "file":
				target, linkPath, linkText = filepath.Join(home, "target.md"), md, "../target.md"
			case "parent":
				target, linkPath, linkText = filepath.Join(home, "config", "CLAUDE.md"), filepath.Dir(md), "config"
			}
			if tc.kind == "parent-loop" {
				target = filepath.Dir(md)
			}
			must(t, os.MkdirAll(filepath.Dir(target), 0o755))
			if linkPath != "" {
				must(t, os.MkdirAll(filepath.Dir(linkPath), 0o755))
				must(t, os.Symlink(linkText, linkPath))
			}
			const personal = "personal instructions\n"
			if !tc.replaced {
				switch tc.kind {
				case "directory":
					must(t, os.Mkdir(target, 0o750))
				case "fifo":
					must(t, syscall.Mkfifo(target, 0o640))
				case "regular":
					must(t, os.WriteFile(target, []byte(personal), 0o640))
				case "loop":
					must(t, os.Symlink("CLAUDE.md", md))
				case "parent-loop":
					must(t, os.Symlink("other", target))
					must(t, os.Symlink(".claude", filepath.Join(home, "other")))
				case "long-chain":
					// More links than even EvalSymlinks follows, but no cycle.
					for i, at := 0, md; i < 256; i++ {
						next := fmt.Sprintf("hop-%d", i)
						must(t, os.Symlink(next, at))
						at = filepath.Join(filepath.Dir(at), next)
					}
					must(t, syscall.Mkfifo(filepath.Join(filepath.Dir(md), "hop-255"), 0o640))
				}
			}
			hard := filepath.Join(home, "other.md")
			if tc.link == "hard" {
				must(t, os.Link(target, hard))
			}
			before, _ := os.Lstat(target)
			share := filepath.Join(home, "share")
			current := filepath.Join(share, "current")
			next := filepath.Join(share, "releases", "next")
			must(t, os.MkdirAll(filepath.Join(next, "build"), 0o755))
			must(t, os.Symlink("releases/previous", current))
			currentBefore, err := os.Lstat(current)
			must(t, err)
			// This stands in for an older renderer: it deliberately does not
			// know how to guard CLAUDE.md. Never open the synthetic FIFO here.
			script := `#!/bin/sh
printf '%s\n' "$2" >> "$HOME/invocations"
if [ "$2" = --preflight ]; then
`
			if tc.replaced {
				script += `mkfifo "$HOME/.claude/CLAUDE.md" || exit 2` + "\n"
			}
			script += "echo ready\nfi\n"
			must(t, os.WriteFile(filepath.Join(next, Binary), []byte(script), 0o755))
			var stdout, stderr bytes.Buffer
			o := &Out{W: &stdout, E: &stderr}
			code, ok := activate(Roots{Share: share}, o, "next", next, false, false, nil)
			wantOut, wantErr := "release "+Tilde(next)+":\n", ""
			wantCurrent, wantCalls := next, "--preflight\n--install\n"
			wantCode := 0
			if tc.refuse {
				wantCode = 1
				why := "failed the preflight"
				reason := "CLAUDE.md must resolve to a regular file"
				wantCurrent, wantCalls = "releases/previous", ""
				loop := tc.kind == "loop" || tc.kind == "parent-loop"
				if tc.replaced || loop {
					why = "cannot save the runtime projections"
					wantOut += "  ready\n"
					wantCalls = "--preflight\n"
				}
				if loop {
					reason = "EvalSymlinks: too many links"
				} else if tc.kind == "long-chain" {
					reason = "stat " + md + ": " + syscall.ELOOP.Error()
				}
				diagnostic := md + ": " + reason
				if tc.kind == "parent-loop" {
					// A loop in .claude also affects the ownership record,
					// which recovery discovers before it captures CLAUDE.md.
					record := filepath.Join(home, ".claude", "agents", ".jhon-owned")
					diagnostic = record + " is a symbolic link, which Jhon does not read: only a regular file of at most 64 MiB; fix: put the file itself at " + record + " in place of the link"
				}
				wantErr = diagnostic + "\njhon: release next " + why + "; nothing was activated\n"
				currentAfter, err := os.Lstat(current)
				must(t, err)
				if !os.SameFile(currentBefore, currentAfter) {
					t.Error("current inode changed on refusal")
				}
			} else {
				wantOut += "  ready\n  ok    current -> " + Tilde(next) + "\n"
			}
			if ok == tc.refuse || code != wantCode || stdout.String() != wantOut || stderr.String() != wantErr || o.Failed != 0 {
				t.Errorf("code %d (%v), stdout %q, stderr %q, failed counter %d; want code %d, stdout %q, stderr %q, counter 0", code, ok, stdout.String(), stderr.String(), o.Failed, wantCode, wantOut, wantErr)
			}
			if got, err := os.Readlink(current); err != nil || got != wantCurrent {
				t.Errorf("current: %q (%v), want %q", got, err, wantCurrent)
			}
			calls, err := os.ReadFile(filepath.Join(home, "invocations"))
			if wantCalls == "" && !os.IsNotExist(err) || wantCalls != "" && (err != nil || string(calls) != wantCalls) {
				t.Errorf("incoming calls: %q (%v), want %q", calls, err, wantCalls)
			}
			if after, err := os.Lstat(target); before != nil && (err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode()) ||
				tc.replaced && (err != nil || after.Mode()&os.ModeNamedPipe == 0) || tc.kind == "missing" && !os.IsNotExist(err) {
				t.Errorf("unexpected change to %s: %v (%v)", target, after, err)
			}
			if linkPath != "" {
				if got, err := os.Readlink(linkPath); err != nil || got != linkText {
					t.Errorf("link: %q (%v), want %q", got, err, linkText)
				}
			}
			if tc.kind == "regular" {
				if got, err := os.ReadFile(target); err != nil || string(got) != personal {
					t.Errorf("regular contents: %q (%v), want %q", got, err, personal)
				}
				if tc.link == "hard" {
					if fi, err := os.Lstat(hard); err != nil || !os.SameFile(before, fi) {
						t.Errorf("hard link no longer shares the original inode: %v (%v)", fi, err)
					}
				}
			}
			if _, err := os.Lstat(filepath.Join(home, "state")); !os.IsNotExist(err) {
				t.Errorf("unexpected install state directory: %v", err)
			}
		})
	}
}
