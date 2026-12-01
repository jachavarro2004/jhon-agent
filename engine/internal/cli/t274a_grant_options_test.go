package cli

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/grant"
)

// T274a: `jhon grant` parses its options by grant.GrantOptions, the table
// the guard reads: each one of the table is known, and any other spelling
// (`--always=true`, `-always`, `--`, `--folder=/x`) is an unknown option,
// so the command accepts none the guard does not read.
func TestT274aGrantParsesByItsOptionTable(t *testing.T) {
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
