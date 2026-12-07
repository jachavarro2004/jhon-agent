package guard

import (
	"testing"

	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
)

// T274a: the owner's-act reader skips every option of `jhon grant` and
// `jhon mode` as their own tables give them, the ones the commands parse
// by, so an option the command gains is one the guard reads: before the
// class, after it, twice. A grant line with an option only a grant or a
// revocation takes is the owner's act with no class after it (xargs).
func TestOwnerActReadsTheCommandsOwnOptions(t *testing.T) {
	with := func(o grant.Option) []string {
		if o.Value {
			return []string{o.Name, "v"}
		}
		return []string{o.Name}
	}
	for _, o := range grant.GrantOptions {
		for _, words := range [][]string{
			append(append([]string{"grant"}, with(o)...), "push"),
			append(append(append([]string{"grant"}, with(o)...), with(o)...), "push"),
			append(append([]string{"grant", "--root", "/r"}, with(o)...), "outside-write"),
		} {
			if got := ownerAct(words); got != "grant" {
				t.Errorf("ownerAct(%q) = %q, want grant", words, got)
			}
		}
		if got := ownerAct(append([]string{"x", "grant"}, with(o)...)); o.Writes != (got == "grant") {
			t.Errorf("ownerAct(grant %s) = %q; writes %v", o.Name, got, o.Writes)
		}
	}
	for _, o := range grant.ModeOptions {
		if words := append(append([]string{"mode"}, with(o)...), "yolo"); ownerAct(words) != "mode" {
			t.Errorf("ownerAct(%q) = %q, want mode", words, ownerAct(words))
		}
	}
	// Words the commands refuse as options are no option: the reading
	// stops there, as the command does.
	for _, words := range [][]string{{"grep", "-rn", "grant", "src"}, {"echo", "mode"}, {"grant", "--always=true", "push"}, {"grant", "--", "push"}} {
		if got := ownerAct(words); got != "" {
			t.Errorf("ownerAct(%q) = %q, want none", words, got)
		}
	}
}
