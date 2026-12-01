package discover

import (
	"strings"
	"testing"
)

// T315: an extra or a dependency group is named in the inferred
// `uv run --extra|--group <name> pytest`, a line `jhon executions run` gives
// to `sh -c`. A name that is not a valid Python package-style name (the
// grammar uv and the packaging specifications accept) is never put in that
// line: no command is inferred, and the source says why and what the owner
// sets instead.

// uvExtra is a uv project whose one extra, name, lists pytest.
func uvExtra(name string) map[string]string {
	return map[string]string{
		"pyproject.toml": "[project]\nname = \"a\"\n\n[project.optional-dependencies]\n" + name + " = [\"pytest\"]\n" + pytestConfig,
		"uv.lock":        "version = 1\n",
	}
}

// uvOnlyGroup is a uv project whose one dependency group, name, lists pytest.
func uvOnlyGroup(name string) map[string]string {
	return map[string]string{
		"pyproject.toml": "[project]\nname = \"a\"\n\n[dependency-groups]\n" + name + " = [\"pytest\"]\n" + pytestConfig,
		"uv.lock":        "version = 1\n",
	}
}

// invalidNames are TOML keys (as written in the file) that hold no valid
// name: a shell command, an option, uv's own list separator, a blank, a
// non-ASCII letter, an empty key, and an edge that is not a letter or digit.
var invalidNames = []struct{ key, raw string }{
	{`"t;touch${IFS}MARK9;:"`, "t;touch${IFS}MARK9;:"},
	{`"x$(touch MARK9)"`, "x$(touch MARK9)"},
	{`"x` + "`touch MARK9`" + `"`, "x`touch MARK9`"},
	{`"--all-extras"`, "--all-extras"},
	{`"-x"`, "-x"},
	{`"a,b"`, "a,b"},
	{`"a b"`, "a b"},
	{`"tést"`, "tést"},
	{`""`, ""},
	{`"dev-"`, "dev-"},
	{`"_dev"`, "_dev"},
	{`"a\nb"`, "a\nb"},
}

func TestInvalidExtraOrGroupNameIsNeverInTheCommand(t *testing.T) {
	for _, n := range invalidNames {
		for kind, files := range map[string]map[string]string{"extra": uvExtra(n.key), "group": uvOnlyGroup(n.key)} {
			p := py(t, files)
			if p.TestCommand != nil {
				t.Errorf("%s %q: command %q, want none", kind, n.raw, *p.TestCommand)
				continue
			}
			if p.TestCommandSource == nil {
				t.Errorf("%s %q: no source, want why", kind, n.raw)
				continue
			}
			src := *p.TestCommandSource
			expectMatch(t, kind+" "+n.key+": source", src, `not a valid `+kind+` name`)
			expectMatch(t, kind+" "+n.key+": source", src, `no command is inferred; set test_command_override for this project in openspec/config\.yaml`)
			if strings.ContainsAny(src, "\n\r") {
				t.Errorf("%s %q: source %q is more than one line", kind, n.raw, src)
			}
			if p.Testability != Unknown() {
				t.Errorf("%s %q: testability %s, want %s", kind, n.raw, p.Testability, Unknown())
			}
		}
	}
}

// The reproduction of L212 A5, word for word: the source names the key, quoted
// so it reads as a value, and nowhere as a command.
func TestShellKeyInAnExtraIsNamedNotRun(t *testing.T) {
	p := py(t, uvExtra(`"t;touch${IFS}MARK9;:"`))
	want := `pyproject.toml pytest configuration; uv (uv.lock) would need --extra with the name of [project.optional-dependencies]."t;touch${IFS}MARK9;:", which is not a valid extra name (ASCII letters, digits, '.', '_' and '-', starting and ending with a letter or digit); no command is inferred; set test_command_override for this project in openspec/config.yaml`
	if p.TestCommand != nil || deref(p.TestCommandSource) != want {
		t.Errorf("command %v, source\n %v\nwant none and\n %s", deref(p.TestCommand), deref(p.TestCommandSource), want)
	}
}

// pytest in [project].dependencies needs no extra: the invalid name is left
// out and the command is inferred without it.
func TestInvalidExtraIsLeftOutWhenNotNeeded(t *testing.T) {
	p := py(t, map[string]string{
		"pyproject.toml": "[project]\nname = \"a\"\ndependencies = [\"pytest\"]\n\n[project.optional-dependencies]\n\"t;touch${IFS}MARK9;:\" = [\"pytest\"]\n" + pytestConfig,
		"uv.lock":        "version = 1\n",
	})
	if deref(p.TestCommand) != "uv run pytest" {
		t.Errorf("command %v, want uv run pytest", deref(p.TestCommand))
	}
}

// Several extras or groups list pytest: no command, as before, and an
// invalid name among them is shown quoted, never raw.
func TestInvalidNameAmongSeveralIsQuoted(t *testing.T) {
	p := py(t, map[string]string{
		"pyproject.toml": "[project]\nname = \"a\"\n\n[project.optional-dependencies]\ndev = [\"pytest\"]\n\"t;touch${IFS}MARK9;:\" = [\"pytest\"]\n" + pytestConfig,
		"uv.lock":        "version = 1\n",
	})
	if p.TestCommand != nil {
		t.Fatalf("command %q, want none", *p.TestCommand)
	}
	expectMatch(t, "source", deref(p.TestCommandSource).(string), `more than one extra or group \(\[project\.optional-dependencies\]\.dev, \[project\.optional-dependencies\]\."t;touch\$\{IFS\}MARK9;:"\)`)
}

// PRESERVE: an ordinary name, in any of the forms the grammar allows, gives
// exactly the command it gave before T315 (a key with a dot is quoted, or
// TOML reads it as a dotted key).
func TestOrdinaryExtraOrGroupNameKeepsItsCommand(t *testing.T) {
	for _, name := range []string{"dev", "test", "Test_Extra.1", "py3-tests", "x", "9"} {
		key := `"` + name + `"`
		if got := deref(py(t, uvExtra(key)).TestCommand); got != "uv run --extra "+name+" pytest" {
			t.Errorf("extra %s: command %v, want uv run --extra %s pytest", name, got, name)
		}
		if got := deref(py(t, uvOnlyGroup(key)).TestCommand); got != "uv run --group "+name+" pytest" {
			t.Errorf("group %s: command %v, want uv run --group %s pytest", name, got, name)
		}
	}
}
