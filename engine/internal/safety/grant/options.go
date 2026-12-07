package grant

// The options of the owner's commands, one table each, read by the command
// that parses them (cli) and by the guard that refuses them to an agent
// under any program name (guard.ownerAct, T274a): the command accepts no
// option the table lacks, so the guard's reading cannot drift from it.

// Option is an option of an owner's command: its name, whether it takes the
// next word as its value, and whether it is given only to change the
// owner's state (create or revoke a grant): a line that gives one is the
// owner's act even when the class comes from elsewhere (xargs).
type Option struct {
	Name   string
	Value  bool
	Writes bool
}

// GrantOptions are `jhon grant`'s options, every one it accepts.
var GrantOptions = []Option{
	{Name: "--list"},
	{Name: "--json"},
	{Name: "--revoke", Writes: true},
	{Name: "--always", Writes: true},
	{Name: "--for", Value: true, Writes: true},
	{Name: "--root", Value: true},
	{Name: "--session", Value: true, Writes: true},
	{Name: "--folder", Value: true, Writes: true},
}

// ModeOptions are `jhon mode`'s options, every one it accepts; the mode
// itself is its one word.
var ModeOptions = []Option{
	{Name: "--help"},
	{Name: "-h"},
	{Name: "--json"},
	{Name: "--root", Value: true},
}

// OptionOf is the option of opts named a, and whether there is one; a
// spelling the table does not hold (`--always=true`, `-always`, `--`) is
// none.
func OptionOf(opts []Option, a string) (Option, bool) {
	for _, o := range opts {
		if o.Name == a {
			return o, true
		}
	}
	return Option{}, false
}
