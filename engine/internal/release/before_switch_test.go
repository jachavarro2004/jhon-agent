package release

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	if code, ok := activate(r, o, "b", next, false, false); code != 0 || !ok {
		t.Fatalf("activate b: %d %v %s", code, ok, e.String())
	}
	if code, ok := activate(r, o, "c", bad, false, false); code != 1 || ok {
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
