package cli

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
)

func TestParseGrant(t *testing.T) {
	a, bad := parseGrant([]string{"push", "gh-write", "--for", "2h", "--root", "/p"})
	if bad != "" || a.mode != "grant" || strings.Join(a.classes, ",") != "push,gh-write" || a.ms != 2*3_600_000 || *a.root != "/p" {
		t.Fatalf("parseGrant = %+v, %q", a, bad)
	}
	if a, bad := parseGrant([]string{"push"}); bad != "" || a.ms != 30*60_000 {
		t.Fatalf("default --for: %+v, %q", a, bad)
	}
	if a, bad := parseGrant([]string{"--list"}); bad != "" || a.mode != "list" {
		t.Fatalf("--list: %+v, %q", a, bad)
	}
	if a, bad := parseGrant([]string{"--list", "--json"}); bad != "" || a.mode != "list" || !a.json {
		t.Fatalf("--list --json: %+v, %q", a, bad)
	}
}

// An unknown or repeated class, a bad duration, or no argument is a usage error.
func TestParseGrantUsageErrors(t *testing.T) {
	for args, want := range map[string]string{
		"force-push":       "unknown class 'force-push'",
		"push force-push":  "unknown class 'force-push'",
		"push push":        "class 'push' given twice",
		"push --for soon":  "--for must be a positive number with s, m, h, or d, not 'soon'",
		"push --for 0m":    "--for must be a positive number with s, m, h, or d, not '0m'",
		"push --for -5m":   "--for requires a value",
		"push --root":      "--root requires a value",
		"":                 "a class is required",
		"--revoke":         "--revoke needs a class",
		"--list push":      "--list takes no class",
		"push --json":      "--json goes with --list",
		"push --force":     "unknown option: --force",
		"force-push push2": "unknown class 'force-push'",
	} {
		if _, bad := parseGrant(strings.Fields(args)); bad != want {
			t.Errorf("parseGrant(%q) = %q, want %q", args, bad, want)
		}
	}
}

// T274a: `jhon grant` parses its options by grant.GrantOptions, the table
// the guard reads: each one of the table is known, and any other spelling
// (`--always=true`, `-always`, `--`, `--folder=/x`) is an unknown option,
// so the command accepts none the guard does not read.
func TestGrantParsesByItsOptionTable(t *testing.T) {
	// What each option does is keyed by the table's names, no more, no fewer.
	for _, c := range []struct {
		table []grant.Option
		keys  []string
	}{{grant.GrantOptions, keysOf(grantSet)}, {grant.ModeOptions, keysOf(modeSet)}} {
		var names []string
		for _, o := range c.table {
			names = append(names, o.Name)
		}
		slices.Sort(names)
		if !slices.Equal(names, c.keys) {
			t.Errorf("the parser's options %q are not its table's %q", c.keys, names)
		}
	}
	for _, o := range grant.GrantOptions {
		args := []string{o.Name}
		if o.Value {
			args = append(args, "v")
		}
		if _, bad := parseGrant(append(args, "push")); strings.HasPrefix(bad, "unknown option") {
			t.Errorf("parseGrant(%s): %s", o.Name, bad)
		}
	}
	for _, a := range []string{"--always=true", "-always", "--", "--folder=/x", "--help", "--force"} {
		if _, bad := parseGrant([]string{a, "push"}); bad != "unknown option: "+a {
			t.Errorf("parseGrant(%s) = %q, want unknown option", a, bad)
		}
	}
}

// keysOf is a map's keys, sorted.
func keysOf[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
