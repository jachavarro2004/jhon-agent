//go:build !windows

package ldd

// T317 B1 (odd/tasks/phase2-guards.md, T317's adversarial round): a bare value a script reads
// with $(…) and a --json document carry the value as stored, byte for byte:
// a tab, a backslash, a zero-width non-joiner and joiner, a non-ASCII
// letter. Only Jhon's words for a person escape (typed.Words, typed.Shown).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

// rawValue is a value with a tab, a backslash, U+200C, U+200D and ñ.
const rawValue = "v\t\\\u200c\u200dñ"

// jsonStrings are every string a JSON document holds, its keys too.
func jsonStrings(v any, out *[]string) {
	switch x := v.(type) {
	case string:
		*out = append(*out, x)
	case []any:
		for _, e := range x {
			jsonStrings(e, out)
		}
	case map[string]any:
		for k, e := range x {
			*out = append(*out, k)
			jsonStrings(e, out)
		}
	}
}

func TestRawValuesAreAsStored(t *testing.T) {
	t.Parallel()
	home := lddtest.Temp(t)
	root := filepath.Join(lddtest.Temp(t), "p"+rawValue)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	support.GitRepo(t, root)
	change := "c" + rawValue
	support.Write(t, root, map[string]string{
		"a/go.mod": "module example.com/a\n",
		"a/a.go":   "package a\n",
		"openspec/changes/" + change + "/tasks.md": "- [x] done\n",
		"openspec/config.yaml":                     "test_command_override:\n  a: \"true\"\n",
	})
	lddtest.Commit(t, root, "base")
	env := support.Env("HOME="+home, "JHON_EXECUTIONS_REPORT=")
	run := func(args ...string) support.Result { return support.Jhon(t, root, env, args...) }

	// The bare value: as stored, then its line end.
	stored := filepath.Join(home, "fa-"+rawValue)
	if r := run("settings", "set", "sandbox.allow_write", stored); r.Code != 0 {
		t.Fatalf("settings set: exit %d: %s", r.Code, r.Stderr)
	}
	if r := run("settings", "get", "sandbox.allow_write"); r.Code != 0 || r.Stdout != stored+"\n" {
		t.Errorf("settings get = exit %d %q, want %q", r.Code, r.Stdout, stored+"\n")
	}
	// Each document holds the value as it is, never as Jhon's words show
	// it (typed.Shown: the tab and the joiners escaped). A note that names
	// a value no line can type names it in its own words (typed.Untypable,
	// `\u00f1` for the ñ), which is no copy of the value.
	shown := `v\t\\u200c\u200dñ`
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"settings", "get", "sandbox.allow_write", "--json"}, stored},
		{[]string{"settings", "list", "--json"}, stored},
		{[]string{"status", "--json"}, change},
		{[]string{"status", change, "--json"}, change},
		{[]string{"init", "--json"}, root},
		{[]string{"context", change, "--phase", "apply"}, change},
		{[]string{"sandbox", "status", "--json"}, root},
	} {
		r := run(c.args...)
		var doc any
		if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
			t.Errorf("%q: exit %d, stdout is no JSON document (%v): %q %q", c.args, r.Code, err, r.Stdout, r.Stderr)
			continue
		}
		var all []string
		jsonStrings(doc, &all)
		found := false
		for _, s := range all {
			found = found || strings.Contains(s, c.want)
			if strings.Contains(s, shown) {
				t.Errorf("%q: a string holds the value as words show it: %q", c.args, s)
			}
		}
		if !found {
			t.Errorf("%q: no string holds %q as stored: %q", c.args, c.want, r.Stdout)
		}
	}
}
