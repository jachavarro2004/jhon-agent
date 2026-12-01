//go:build !windows

package ldd

// T317 verifier (odd/tasks/phase2-guards.md T317; S11, item 3 of the
// round): `jhon settings get <key>` prints a value a script reads in
// $(…): its bytes are the value as stored, a joiner of a Persian folder's
// name (U+200C), a tab and a backslash included, as on main 4b88d43; and a
// usage error echoing an unknown command shows no raw control.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestT317vSettingsGetPrintsTheValueAsStored(t *testing.T) {
	t.Parallel()
	home := temp(t)
	env := support.Env("HOME=" + home)
	dir := temp(t)
	path := filepath.Join(home, "fa-می\u200cخواهم", "x\tTAB\\back")
	if r := support.Jhon(t, dir, env, "settings", "set", "sandbox.allow_write", path); r.Code != 0 {
		t.Fatalf("settings set: exit %d: %s", r.Code, r.Stderr)
	}
	r := support.Jhon(t, dir, env, "settings", "get", "sandbox.allow_write")
	if r.Code != 0 || r.Stdout != path+"\n" {
		t.Errorf("settings get = exit %d %q, want %q", r.Code, r.Stdout, path+"\n")
	}
}

func TestT317vUnknownCommandEchoesNoRawControl(t *testing.T) {
	t.Parallel()
	dir := temp(t)
	for _, args := range [][]string{{"z\x1b]0;own\x07-\r-\u202e"}, {"publish", "z\x1b]0;own\x07"}, {"doctor", "z\x1b]0;own\x07"}} {
		r := support.Jhon(t, dir, support.Env("HOME="+temp(t)), args...)
		if strings.ContainsAny(r.Stderr, "\x1b\x07\r\u202e") {
			t.Errorf("jhon %q: stderr holds a raw control: %q", args, r.Stderr)
		}
	}
}
